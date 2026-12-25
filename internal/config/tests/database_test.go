package config_test

import (
	"notification-service/internal/testkit"
	"testing"
	"time"

	"notification-service/internal/config"
)

func TestDatabase(t *testing.T) {
	testkit.Clean()
	t.Chdir(t.TempDir())
	t.Setenv("DB_PASSWORD", "")
	t.Setenv("MIGRATION_PASSWORD", "")
	t.Setenv("DATABASE_URL", "postgres://runtime/db")
	t.Setenv("MIGRATION_DATABASE_URL", "postgres://owner/db")
	t.Setenv("DB_MAX_CONNS", "")
	t.Setenv("DB_MIN_CONNS", "")
	t.Setenv("DB_OPERATION_TIMEOUT", "")
	cfg, err := config.LoadDatabase()
	if err != nil || cfg.MaxConns != 4 || cfg.MinConns != 0 || cfg.OperationTimeout != 5*time.Second || cfg.URL != "postgres://runtime/db" {
		t.Fatal("unexpected defaults", err)
	}
	url, err := config.MigrationURL()
	if err != nil || url != "postgres://owner/db" {
		t.Fatal("unexpected migration URL")
	}
	t.Setenv("DB_MAX_CONNS", "8")
	t.Setenv("DB_MIN_CONNS", "1")
	t.Setenv("DB_OPERATION_TIMEOUT", "500ms")
	cfg, err = config.LoadDatabase()
	if err != nil || cfg.MaxConns != 8 || cfg.MinConns != 1 || cfg.OperationTimeout != 500*time.Millisecond {
		t.Fatal("unexpected overrides", err)
	}
	for key, value := range map[string]string{"DATABASE_URL": "", "DB_MAX_CONNS": "0", "DB_MIN_CONNS": "9", "DB_OPERATION_TIMEOUT": "-1s"} {
		t.Run(key, func(t *testing.T) {
			t.Setenv(key, value)
			if _, err := config.LoadDatabase(); err == nil {
				t.Fatal("accepted invalid setting")
			}
		})
	}
	t.Setenv("MIGRATION_DATABASE_URL", "")
	if _, err := config.MigrationURL(); err == nil {
		t.Fatal("used runtime credentials for migration")
	}
}
