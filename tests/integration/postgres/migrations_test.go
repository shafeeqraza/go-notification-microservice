//go:build integration

package postgres_test

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"net/url"
	"notification-service/internal/testkit"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

type cluster struct {
	lab                                  *testkit.Lab
	id, addr, admin, owner, runtime, bin string
}

func TestMain(m *testing.M) { testkit.Clean(); os.Exit(m.Run()) }

func start(t *testing.T) *cluster {
	t.Helper()
	c := &cluster{lab: testkit.New(t), admin: rand.Text(), owner: rand.Text(), runtime: rand.Text(), bin: filepath.Join(t.TempDir(), "migrate.exe")}
	testkit.Run(t, nil, nil, "go", "build", "-buildvcs=false", "-o", c.bin, "../../../cmd/migrate")
	c.id = c.lab.Start(t, []string{"POSTGRES_PASSWORD=" + c.admin}, "--network-alias", "postgres", "-e", "POSTGRES_PASSWORD", "-p", "127.0.0.1::5432", "postgres:17-alpine", "-c", "cluster_name="+c.lab.RunID)
	c.addr = c.lab.Port(t, c.id, "5432")
	ctx, cancel := context.WithTimeout(t.Context(), 60*time.Second)
	defer cancel()
	for ctx.Err() == nil {
		if c.lab.VerifyDB(ctx, c.id, c.addr) == nil {
			conn, err := pgx.Connect(ctx, c.url("postgres", "postgres"))
			if err == nil {
				var marker string
				err = conn.QueryRow(ctx, "show cluster_name").Scan(&marker)
				conn.Close(ctx)
				if err != nil || marker != c.lab.RunID {
					t.Fatal("wrong test cluster")
				}
				return c
			}
		}
		time.Sleep(500 * time.Millisecond)
	}
	t.Fatal("isolated database unavailable")
	return nil
}
func (c *cluster) url(role, db string) string {
	secret := map[string]string{"postgres": c.admin, "notification_migrator": c.owner, "notification_runtime": c.runtime}[role]
	return "postgres://" + url.UserPassword(role, secret).String() + "@" + c.addr + "/" + db + "?sslmode=disable"
}

func (c *cluster) connect(t *testing.T, role, db string) *pgx.Conn {
	t.Helper()
	conn, err := pgx.Connect(t.Context(), c.url(role, db))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close(context.Background()) })
	return conn
}

func (c *cluster) bootstrap(t *testing.T, db string) {
	t.Helper()
	if err := c.lab.VerifyDB(t.Context(), c.id, c.addr); err != nil {
		t.Fatal(err)
	}
	script, err := os.ReadFile("../../../migrations/bootstrap/roles.sql")
	if err != nil {
		t.Fatal(err)
	}
	testkit.Run(t, script, []string{"MIGRATION_PASSWORD=" + c.owner, "DB_PASSWORD=" + c.runtime}, "docker", "exec", "-i", "-e", "MIGRATION_PASSWORD", "-e", "DB_PASSWORD", c.id, "psql", "-X", "-U", "postgres", "-d", db)
}

func (c *cluster) cli(ctx context.Context, db string, args ...string) (string, error) {
	if err := c.lab.VerifyDB(ctx, c.id, c.addr); err != nil {
		return "", err
	}
	cmd := exec.CommandContext(ctx, c.bin, args...)
	// Never load a dotenv file from the checkout or the executable directory.
	dir, err := os.MkdirTemp(filepath.Dir(c.bin), "migration-")
	if err != nil {
		return "", err
	}
	defer os.Remove(dir)
	cmd.Dir = dir
	cmd.Env = testkit.Env("MIGRATION_DATABASE_URL=" + c.url("notification_migrator", db))
	out, err := cmd.CombinedOutput()
	return string(out), err
}

func (c *cluster) migrate(t *testing.T, expected string, args ...string) {
	t.Helper()
	out, err := c.cli(t.Context(), "postgres", args...)
	if err != nil || !strings.Contains(out, expected) {
		t.Fatalf("%v: %v %s", args, err, out)
	}
}

func sql(t *testing.T, conn *pgx.Conn, q string, args ...any) {
	t.Helper()
	if _, err := conn.Exec(t.Context(), q, args...); err != nil {
		t.Fatalf("%s: %v", q, err)
	}
}
func check(t *testing.T, conn *pgx.Conn, q string, args ...any) {
	t.Helper()
	var ok bool
	if err := conn.QueryRow(t.Context(), q, args...).Scan(&ok); err != nil || !ok {
		t.Fatalf("failed %s: %v", q, err)
	}
}
func reject(t *testing.T, conn *pgx.Conn, code, q string) {
	t.Helper()
	_, err := conn.Exec(t.Context(), q)
	var pg *pgconn.PgError
	if !errors.As(err, &pg) || pg.Code != code {
		t.Fatalf("wanted %s: %s: %v", code, q, err)
	}
}

func TestStage02(t *testing.T) {
	c := start(t)
	admin := c.connect(t, "postgres", "postgres")
	sql(t, admin, `CREATE SCHEMA gateway; CREATE TABLE gateway.schema_migrations(version int);
        INSERT INTO gateway.schema_migrations VALUES(42);
        CREATE TABLE gateway.outbox_events(id int PRIMARY KEY); INSERT INTO gateway.outbox_events VALUES(11)`)
	c.bootstrap(t, "postgres")
	c.bootstrap(t, "postgres")
	owner := c.connect(t, "notification_migrator", "postgres")
	app := c.connect(t, "notification_runtime", "postgres")
	c.migrate(t, "unversioned", "version")
	result := make(chan error, 2)
	for range 2 {
		go func() {
			out, err := c.cli(t.Context(), "postgres", "up")
			if err != nil {
				err = fmt.Errorf("%v %s", err, out)
			}
			result <- err
		}()
	}
	for range 2 {
		if err := <-result; err != nil {
			t.Fatal(err)
		}
	}
	c.migrate(t, "no changes", "up")
	if _, err := c.cli(t.Context(), "postgres", "down", "6"); err == nil {
		t.Fatal("oversized rollback accepted")
	}
	c.migrate(t, "version 5, dirty=false", "version")
	c.migrate(t, "version 4", "down")
	reject(t, app, "42501", "SELECT * FROM notification.receipts")
	reject(t, app, "42501", "UPDATE notification.notifications SET read_at=now()")
	c.migrate(t, "version 2", "down", "2")
	sql(t, owner, `INSERT INTO notification.receipts VALUES ('seed','key',gen_random_uuid(),1,decode(repeat('ff',32),'hex'));
        INSERT INTO notification.notifications(id,recipient_id,source_service,type,subject,body)
        SELECT notification_id,'seed',source_service,'test','subject','body' FROM notification.receipts`)
	c.migrate(t, "version 5", "up")
	check(t, app, "SELECT count(*)=1 FROM notification.notifications")
	c.migrate(t, "unversioned", "down", "5")
	check(t, admin, "SELECT count(*)=1 FROM pg_tables WHERE schemaname='notification'")
	c.migrate(t, "version 5", "up")

	sql(t, admin, "CREATE DATABASE broken")
	c.bootstrap(t, "broken")
	broken := c.connect(t, "notification_migrator", "broken")
	brokenAdmin := c.connect(t, "postgres", "broken")
	sql(t, brokenAdmin, "CREATE SCHEMA gateway; CREATE TABLE gateway.sentinel(id int); INSERT INTO gateway.sentinel VALUES(42)")
	sql(t, broken, "CREATE TABLE notification.notifications (id int)")
	for range 2 {
		out, err := c.cli(t.Context(), "broken", "up")
		if err == nil || !strings.Contains(out, "version 1, dirty=true") {
			t.Fatalf("dirty migration: %v %s", err, out)
		}
	}
	check(t, broken, "SELECT to_regclass('notification.receipts') IS NULL")
	check(t, brokenAdmin, "SELECT array_agg(id)=ARRAY[42] FROM gateway.sentinel")
	for _, conn := range []*pgx.Conn{app, owner} {
		reject(t, conn, "42501", "SELECT * FROM gateway.outbox_events")
		reject(t, conn, "42501", "UPDATE gateway.schema_migrations SET version=0")
	}
	for _, q := range []string{"CREATE TABLE notification.bad(id int)", "ALTER TABLE notification.receipts ADD x int",
		"SELECT * FROM notification.schema_migrations", "DELETE FROM notification.notifications", "UPDATE notification.outbox_events SET delivery_id=NULL",
		"UPDATE notification.deliveries SET provider_key=gen_random_uuid()"} {
		reject(t, app, "42501", q)
	}

	t.Run("constraints", func(t *testing.T) { constraints(t, owner, app) })
	t.Run("transactions", func(t *testing.T) { transactions(t, c, admin) })
	t.Run("plans", func(t *testing.T) { plans(t, owner, app) })
	check(t, admin, "SELECT (SELECT array_agg(version) FROM gateway.schema_migrations) = ARRAY[42] AND (SELECT array_agg(id) FROM gateway.outbox_events)=ARRAY[11]")

	sql(t, admin, "CREATE DATABASE restored")
	if err := c.lab.VerifyDB(t.Context(), c.id, c.addr); err != nil {
		t.Fatal(err)
	}
	dump := testkit.Run(t, nil, nil, "docker", "exec", c.id, "pg_dump", "-U", "postgres", "-Fc", "-n", "notification", "postgres")
	testkit.Run(t, dump, nil, "docker", "exec", "-i", c.id, "pg_restore", "-U", "postgres", "-e", "-d", "restored")
	restored := c.connect(t, "notification_runtime", "restored")
	check(t, restored, "SELECT count(*) >= 100000 FROM notification.notifications")
	check(t, restored, "SELECT EXISTS(SELECT FROM notification.replay_audit) AND EXISTS(SELECT FROM notification.delivery_attempts)")
	reject(t, restored, "42501", "SELECT * FROM notification.schema_migrations")
	out, err := c.cli(t.Context(), "restored", "up")
	if err != nil || !strings.Contains(out, "no changes") {
		t.Fatalf("restore: %s %v", out, err)
	}
	verifyCatalog(t, restored)
}
