package config_test

import (
	"net/url"
	"notification-service/internal/testkit"
	"os"
	"strings"
	"testing"
	"time"

	"notification-service/internal/config"
)

func TestHTTPConfiguration(t *testing.T) {
	testkit.Clean()
	t.Chdir(t.TempDir())
	for _, k := range []string{"APP_ENV", "HTTP_ADDR", "NOTIFICATION_ALLOWED_SENDERS", "HTTP_REQUEST_TIMEOUT"} {
		t.Setenv(k, "")
	}
	cfg, err := config.Load()
	if err != nil || cfg.Development || cfg.HTTP != config.DefaultHTTP() {
		t.Fatal("defaults", err)
	}
	t.Setenv("APP_ENV", "development")
	if cfg, err := config.Load(); err != nil || len(cfg.AllowedSenders) != 0 {
		t.Fatal("empty sender list must deny all")
	}
	t.Setenv("NOTIFICATION_ALLOWED_SENDERS", "okr-service, other-service")
	os.Unsetenv("HTTP_REQUEST_TIMEOUT")
	if err := os.WriteFile(".env", []byte("HTTP_ADDR=:8181\nHTTP_REQUEST_TIMEOUT=2s\n"), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HTTP_ADDR", ":8282")
	cfg, err = config.Load()
	if err != nil || !cfg.Development || len(cfg.AllowedSenders) != 2 || cfg.AllowedSenders[1] != "other-service" || cfg.HTTP.Addr != ":8282" || cfg.HTTP.RequestTimeout != 2*time.Second {
		t.Fatal("precedence", err)
	}
	for key, val := range map[string]string{"APP_ENV": "secret", "HTTP_ADDR": ":70000", "HTTP_REQUEST_TIMEOUT": "50s", "HTTP_READ_TIMEOUT": "secret", "HTTP_IDLE_TIMEOUT": "0s", "HTTP_MAX_BODY_BYTES": "0", "HTTP_MAX_IN_FLIGHT": "-1", "HTTP_WRITE_TIMEOUT": "58s", "NOTIFICATION_ALLOWED_SENDERS": "secret service"} {
		t.Run(key, func(t *testing.T) {
			t.Setenv(key, val)
			if _, err := config.Load(); err == nil || strings.Contains(err.Error(), "secret") {
				t.Fatal("expected sanitized error", err)
			}
		})
	}
}

func TestClientPorts(t *testing.T) {
	testkit.Clean()
	t.Chdir(t.TempDir())
	for _, key := range []string{"DATABASE_URL", "MIGRATION_DATABASE_URL", "RABBITMQ_URL", "POSTGRES_PORT", "RABBITMQ_PORT", "RABBITMQ_MANAGEMENT_PORT"} {
		t.Setenv(key, "")
	}
	t.Setenv("DB_PASSWORD", "a@b:/#")
	t.Setenv("MIGRATION_PASSWORD", "owner")
	t.Setenv("RABBITMQ_PASSWORD", "broker")
	for _, ports := range [][2]string{{"5433", "5673"}, {"5455", "5699"}} {
		db, broker, err := config.Dependencies()
		if err != nil {
			t.Fatal(err)
		}
		u, err := url.Parse(db.URL)
		if err != nil {
			t.Fatal("bad URL")
		}
		pw, _ := u.User.Password()
		migration, err := config.MigrationURL()
		if err != nil || pw != "a@b:/#" || u.Port() != ports[0] || !strings.Contains(migration, "notification_migrator:owner@127.0.0.1:"+ports[0]) || !strings.HasSuffix(broker.URL, ":"+ports[1]+"/") {
			t.Fatal("local URLs")
		}
		t.Setenv("POSTGRES_PORT", "5455")
		t.Setenv("RABBITMQ_PORT", "5699")
	}
	for _, key := range []string{"POSTGRES_PORT", "RABBITMQ_PORT", "RABBITMQ_MANAGEMENT_PORT"} {
		t.Run(key, func(t *testing.T) {
			t.Setenv(key, "65536")
			if _, _, err := config.Dependencies(); err == nil {
				t.Fatal("invalid port accepted")
			}
		})
	}
	t.Setenv("DATABASE_URL", "postgres://remote/db")
	t.Setenv("RABBITMQ_URL", "amqp://remote/")
	db, b, err := config.Dependencies()
	if err != nil || db.URL != "postgres://remote/db" || b.URL != "amqp://remote/" {
		t.Fatal("overrides")
	}
}

func TestReadinessConfig(t *testing.T) {
	testkit.Clean()
	t.Chdir(t.TempDir())
	t.Setenv("APP_ENV", "production")
	for _, key := range []string{"DATABASE_URL", "DB_PASSWORD", "RABBITMQ_URL", "RABBITMQ_PASSWORD"} {
		t.Setenv(key, "")
	}
	check := func(pg, mq string) {
		t.Helper()
		cfg, err := config.Load()
		if err != nil || cfg.Readiness.PostgresURL != pg || cfg.Readiness.RabbitMQURL != mq {
			t.Fatal("incorrect readiness configuration", err)
		}
	}
	check("", "")
	t.Setenv("POSTGRES_PORT", "5555")
	t.Setenv("DB_PASSWORD", "test")
	check("postgres://notification_runtime:test@127.0.0.1:5555/pmf_master_db?sslmode=disable", "")
	t.Setenv("DB_PASSWORD", "")
	t.Setenv("RABBITMQ_PORT", "5777")
	t.Setenv("RABBITMQ_PASSWORD", "test")
	check("", "amqp://pmf:test@127.0.0.1:5777/")
	t.Setenv("DATABASE_URL", "postgres://db/test")
	t.Setenv("RABBITMQ_URL", "amqp://broker/")
	check("postgres://db/test", "amqp://broker/")
}
