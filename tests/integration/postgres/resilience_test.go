//go:build integration && resilience

package postgres_test

import (
	"crypto/rand"
	"encoding/json"
	"fmt"

	"github.com/jackc/pgx/v5"
	"net/http"
	"notification-service/internal/devtools/devkeys"
	"notification-service/internal/devtools/devtoken"
	"notification-service/internal/testkit"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

type rig struct {
	*cluster
	db                              *pgx.Conn
	root, keys, broker, pass, token string
	nodes                           []string
	apps, envoys, addresses, probes []string
}

var client = &http.Client{Timeout: 6 * time.Second, Transport: &http.Transport{}}

func eventually(t *testing.T, limit time.Duration, what string, f func() bool) {
	t.Helper()
	for end := time.Now().Add(limit); time.Now().Before(end); time.Sleep(250 * time.Millisecond) {
		if f() {
			return
		}
	}
	t.Fatalf("timeout waiting for %s", what)
}
func write(t *testing.T, file, value string) {
	t.Helper()
	if err := os.WriteFile(file, []byte(value), 0600); err != nil {
		t.Fatal(err)
	}
}
func newRig(t *testing.T, n int, profile string) *rig {
	t.Helper()
	var cpus int
	var memory int64
	info := testkit.Run(t, nil, nil, "docker", "info", "--format", "{{.NCPU}} {{.MemTotal}}")
	if _, err := fmt.Sscan(string(info), &cpus, &memory); err != nil || cpus < 2 || memory < 2<<30 || profile == "quorum" && memory < 4<<30 {
		t.Fatal("insufficient Docker resources")
	}
	c := start(t)
	c.bootstrap(t, "postgres")
	c.migrate(t, "version 5", "up")
	r := &rig{cluster: c, db: c.connect(t, "postgres", "postgres"), pass: rand.Text(), root: t.TempDir()}
	routes, err := filepath.Abs("../../../deploy/routes.json")
	if err != nil {
		t.Fatal(err)
	}
	testkit.Run(t, nil, []string{"GOOS=linux", "GOARCH=amd64", "CGO_ENABLED=0"}, "go", "build", "-tags=resilience", "-buildvcs=false", "-o", filepath.Join(r.root, "api"), "../../..")
	if profile == "quorum" {
		r.quorum(t)
	} else {
		r.broker, _ = c.lab.Broker(t, r.pass)
	}
	names := []string{"api-one", "api-two", "api-three"}[:n]
	r.keys = filepath.Join(r.root, ".devkeys")
	t.Setenv("JWT_ISSUER", "pmf-auth-dev")
	t.Setenv("JWT_AUDIENCE", "notification-service")
	t.Setenv("JWT_KEY_ID", "pmf-auth-dev-01")
	if err = devkeys.Generate(r.keys, names); err != nil {
		t.Fatal(err)
	}
	t.Chdir(r.root)
	r.token, err = devtoken.Issue([]string{"service"}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	for i, name := range names {
		probe := t.TempDir()
		r.probes = append(r.probes, probe)
		lease := []string{"-e", "DB_OPERATION_TIMEOUT=2s",
			"-e", "PUBLISH_INTERVAL=200ms",
			"-e", "PUBLISH_TIMEOUT=2s",
			"-e", "PUBLISH_LEASE=7s",
			"-e", "DELIVERY_LEASE=7s",
			"-e", "PUSH_TIMEOUT=2s",
			"-e", "EMAIL_TIMEOUT=2s",
			"-e", "PUBLISH_BACKOFF_MAX=2s"}
		if profile == "outage" {
			lease = append(lease,
				"-e", "DB_OPERATION_TIMEOUT=5s",
				"-e", "DELIVERY_LEASE=12s",
				"-e", "PUBLISH_LEASE=12s")
		}
		if profile == "load" {
			lease = nil
		}
		if profile == "capacity" {
			lease = append(lease,
				"-e", "QUEUE_CAPACITY=3",
				"-e", "FAKE_PROVIDERS=false")
		}
		if profile == "storage" {
			lease = append(lease,
				"-e", "NOTIFICATION_STORAGE_BYTES=1024")
		}
		if profile == "quorum" {
			lease = append(lease,
				"-e", "QUEUE_REPLICAS=3")
		}
		mount := func(src, dst string) string { return filepath.Join(r.keys, src) + ":/etc/pmf/" + dst + ":ro" }
		args := []string{"--network-alias", name,
			"--user", "0",
			"-v", filepath.Join(r.root, "api") + ":/bin/test-api:ro",
			"-v", probe + ":/probe",
			"-v", mount("mailbox.json", "mailbox.json"),
			"-v", mount("ca/ca.crt", "ca.crt"),
			"-v", mount(name+"/server.crt", "server.crt"),
			"-v", mount(name+"/server.key", "server.key"),
			"-e", "EXPECTED_SIDECAR_URI=spiffe://pmf.dev/" + name + "/envoy",
			"-e", "MAILBOX_KEYS_FILE=/etc/pmf/mailbox.json",
			"-e", "APP_ENV=development",

			"-e", "DATABASE_URL",
			"-e", "RABBITMQ_URL",
			"-e", "NOTIFICATION_ALLOWED_SENDERS=okr-service"}
		args = append(args, lease...)
		args = append(args, "alpine:latest", "/bin/test-api")
		app := c.lab.Start(t, []string{"DATABASE_URL=postgres://notification_runtime:" + c.runtime + "@postgres:5432/postgres?sslmode=disable", "RABBITMQ_URL=amqp://test:" + r.pass + "@rabbitmq:5672/"}, args...)
		r.apps = append(r.apps, app)
		envoy := c.lab.Start(t, nil,
			"--network-alias", fmt.Sprintf("edge%d", i),
			"-p", "127.0.0.1::8001",
			"--user", "0",
			"-v", routes+":/etc/pmf/routes.json:ro",
			"-v", mount("jwt/jwks.json", "jwks.json"),
			"-v", mount("ca/ca.crt", "ca.crt"),
			"-v", mount(name+"/client.crt", "client.crt"),
			"-v", mount(name+"/client.key", "client.key"),
			"-e", "APP_ENV=development",
			"-e", "JWT_ISSUER=pmf-auth-dev",
			"-e", "JWT_AUDIENCE=notification-service",
			"-e", "JWT_KEY_ID=pmf-auth-dev-01",
			"-e", "JWT_MAX_LIFETIME=15m",
			"-e", "JWT_CLOCK_SKEW=30s",
			"-e", "JWT_MAX_HEADER_BYTES=4096",
			"-e", "UPSTREAM_URL=https://"+name+":8101", "pmf-auth-sidecar:1.1.0")
		r.envoys = append(r.envoys, envoy)
		r.addresses = append(r.addresses, "http://"+c.lab.Port(t, envoy, "8001"))
		r.live(t, i)
	}
	return r
}
func (r *rig) live(t *testing.T, i int) {
	eventually(t, 45*time.Second, "live API", func() bool {
		res, err := client.Get(r.addresses[i] + "/health/live")
		if err != nil {
			return false
		}
		res.Body.Close()
		return res.StatusCode == 200
	})
}
func (r *rig) action(t *testing.T, id, action string) {
	r.lab.Check(t, id)
	testkit.Run(t, nil, nil, "docker", action, id)
}

const payload = `{"recipient_id":"test","type":"test.job","subject":"test","body":"hello","email":"test@example.org","channels":["push","email"]}`

func (r *rig) post(i int, key string) (int, string) {
	req, _ := http.NewRequest("POST", r.addresses[i]+"/api/v1/notifications", strings.NewReader(payload))
	req.Header.Set("Authorization", "Bearer "+r.token)
	req.Header.Set("Idempotency-Key", key)
	req.Header.Set("Content-Type", "application/json")
	res, err := client.Do(req)
	if err != nil {
		return 0, ""
	}
	defer res.Body.Close()
	var result struct {
		ID string `json:"notification_id"`
	}
	json.NewDecoder(res.Body).Decode(&result)
	return res.StatusCode, result.ID
}
func (r *rig) send(t *testing.T, i int, key string) {
	t.Helper()
	if status, id := r.post(i, key); status != 202 || id == "" {
		t.Fatalf("POST %s: %d", key, status)
	}
}
func (r *rig) done(t *testing.T, n int) {
	t.Helper()
	eventually(t, 90*time.Second, "delivery and resolution", func() bool {
		var ok bool
		err := r.db.QueryRow(t.Context(), `select
(select count(*) from notification.receipts)=$1 and
(select count(*) from notification.notifications)=$1 and
(select count(*) from notification.deliveries where status='accepted')=2*$1::bigint and
not exists(select from notification.outbox_events where resolved_at is null) and
not exists(select from notification.delivery_attempts where finished_at is null)`, int64(n)).Scan(&ok)
		return err == nil && ok
	})
}
func (r *rig) calls(t *testing.T, extra int) {
	seen := map[string]int{}
	for _, p := range r.probes {
		data, _ := os.ReadFile(filepath.Join(p, "calls"))
		for _, k := range strings.Fields(string(data)) {
			seen[k]++
		}
	}
	rows, err := r.db.Query(t.Context(), `select provider_key::text,attempt_count from notification.deliveries`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	duplicates := 0
	for rows.Next() {
		var k string
		var attempts int
		if err = rows.Scan(&k, &attempts); err != nil || seen[k] < 1 || seen[k] > attempts {
			t.Fatal("provider ledger mismatch", err, seen[k], attempts)
		}
		duplicates += seen[k] - 1
		delete(seen, k)
	}
	if rows.Err() != nil || duplicates != extra || len(seen) != 0 {
		t.Fatal("unexpected provider submissions", duplicates, extra)
	}
}

// Round-robin across independent Envoy listeners. Replay only transient
// failures, preserving the idempotency key across targets.
func (r *rig) balanced(t *testing.T, key string) {
	t.Helper()
	for i := range r.addresses {
		status, id := r.post(i, key)
		if status == 202 && id != "" {
			return
		}
		if status != 0 && status != 502 && status != 503 && status != 504 {
			t.Fatal("unexpected failover status", status)
		}
	}
	t.Fatal("no healthy replica")
}

func TestReplicaFailover(t *testing.T) {
	r := newRig(t, 3, "replicas")
	var wg sync.WaitGroup
	ids := make(chan string, 12)
	for i := range 12 {
		wg.Go(func() {
			status, id := r.post(i%3, "duplicate")
			if status != 202 {
				t.Errorf("duplicate: %d", status)
			}
			ids <- id
		})
	}
	wg.Wait()
	close(ids)
	first := ""
	for id := range ids {
		if id == "" || first != "" && first != id {
			t.Fatal("inconsistent receipt")
		}
		first = id
	}
	n := 1
	for i := range 2 {
		for j := range 8 {
			r.send(t, (i + j%(3-i)), fmt.Sprint(n))
			n++
		}
		r.action(t, r.apps[i], "kill")
		r.balanced(t, fmt.Sprint(n))
		n++
		r.done(t, n)
	}
	for i := range 2 {
		r.action(t, r.apps[i], "start")
		r.live(t, i)
	}
	for i := range 3 {
		r.action(t, r.apps[i], "restart")
		r.live(t, i)
		r.send(t, i, fmt.Sprint(n))
		n++
	}
	r.done(t, n)
	check(t, r.db, "select count(*)=1 from notification.receipts where idempotency_key='duplicate'")
}

func TestBrokerOutage(t *testing.T) {
	r := newRig(t, 1, "outage")
	r.send(t, 0, "first")
	r.done(t, 1)
	n := 1
	for _, duration := range []time.Duration{60 * time.Second, 5 * time.Second} {
		r.action(t, r.broker, "stop")
		for end := time.Now().Add(duration); time.Now().Before(end); time.Sleep(200 * time.Millisecond) {
			key := fmt.Sprint(n)
			status, id := r.post(0, key)
			if status == 503 {
				t.Logf("transient HTTP 503 at request %d, retrying same key", n)
				time.Sleep(250 * time.Millisecond)
				status, id = r.post(0, key)
			}
			if status != 202 || id == "" {
				t.Fatalf("outage POST %d returned %d", n, status)
			}
			n++
		}
		check(t, r.db, "select exists(select from notification.outbox_events where resolved_at is null)")
		start := time.Now()
		r.action(t, r.broker, "start")
		r.done(t, n)
		t.Logf("recovered %d receipts in %v", n, time.Since(start))
	}
	r.calls(t, 0)
}

func TestResilienceSmoke(t *testing.T) {
	r := newRig(t, 1, "smoke")
	for i := range 10 {
		r.send(t, 0, fmt.Sprint(i))
	}
	r.done(t, 10)
	r.calls(t, 0)
}
