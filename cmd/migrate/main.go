// Command migrate applies only the embedded notification migrations.
package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"strconv"
	"time"

	"github.com/golang-migrate/migrate/v4"
	driver "github.com/golang-migrate/migrate/v4/database/pgx/v5"
	"github.com/golang-migrate/migrate/v4/source/iofs"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/stdlib"

	"notification-service/internal/config"
	"notification-service/migrations"
)

func main() {
	log.SetFlags(0)
	if err := run(os.Args[1:]); err != nil {
		log.Fatal(err)
	}
}

var usage = errors.New("usage: migrate up | down [positive count] | version")

func parse(args []string) (int, error) {
	if len(args) == 1 {
		switch args[0] {
		case "up", "version":
			return 0, nil
		case "down":
			return 1, nil
		}
	}
	if len(args) == 2 && args[0] == "down" {
		n, err := strconv.Atoi(args[1])
		if err == nil && n > 0 {
			return n, nil
		}
	}
	return 0, usage
}

func run(args []string) error {
	steps, err := parse(args)
	if err != nil {
		return err
	}
	url, err := config.MigrationURL()
	if err != nil {
		return err
	}
	cfg, err := pgx.ParseConfig(url)
	if err != nil {
		return errors.New("invalid MIGRATION_DATABASE_URL")
	}
	cfg.ConnectTimeout = 5 * time.Second
	cfg.RuntimeParams["search_path"] = "pg_catalog"
	cfg.RuntimeParams["lock_timeout"] = "10s"
	db := stdlib.OpenDB(*cfg)
	defer db.Close()
	db.SetMaxOpenConns(1)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	var owner bool
	err = db.QueryRowContext(ctx, `SELECT current_user = 'notification_migrator'
        AND nspowner = current_user::regrole FROM pg_namespace WHERE nspname = 'notification'`).Scan(&owner)
	if err != nil || !owner {
		return errors.New("check MIGRATION_DATABASE_URL and bootstrap the notification schema as documented")
	}
	src, err := iofs.New(migrations.Files, ".")
	if err != nil {
		return err
	}
	d, err := driver.WithInstance(db, &driver.Config{SchemaName: "notification", MigrationsTable: "schema_migrations"})
	if err != nil {
		return errors.New("cannot initialize notification migration history or acquire its lock")
	}
	m, err := migrate.NewWithInstance("iofs", src, "pgx5", d)
	if err != nil {
		_ = d.Close()
		return errors.New("cannot initialize migrations")
	}
	defer m.Close()
	switch args[0] {
	case "up":
		err = m.Up()
	case "down":
		// Steps can apply a partial rollback before discovering that the
		// requested count is too large. Check the embedded chain first.
		version, dirty, readErr := m.Version()
		if readErr != nil {
			return errors.New("no readable notification version to roll back")
		}
		if !dirty {
			for i := 1; i < steps; i++ {
				version, readErr = src.Prev(version)
				if readErr != nil {
					return errors.New("rollback exceeds the available notification migration history")
				}
			}
		}
		err = m.Steps(-steps)
	}
	version, dirty, versionErr := m.Version()
	if errors.Is(versionErr, migrate.ErrNilVersion) {
		fmt.Println("notification: unversioned")
	} else if versionErr != nil {
		return errors.New("cannot read notification migration history")
	} else {
		fmt.Printf("notification: version %d, dirty=%t\n", version, dirty)
	}
	if args[0] == "version" {
		return nil
	}
	if dirty {
		return errors.New("dirty notification migration, inspect the failed SQL and repair the database before retrying")
	}
	if errors.Is(err, migrate.ErrNoChange) {
		fmt.Println("no changes")
		return nil
	}
	if err != nil {
		return errors.New("notification migration failed, check version, step count and lock availability")
	}
	return nil
}
