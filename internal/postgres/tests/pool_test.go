package postgres_test

import (
	"context"
	"notification-service/internal/testkit"
	"strings"
	"testing"
	"time"

	"notification-service/internal/config"
	"notification-service/internal/postgres"
)

func TestInvalidPool(t *testing.T) {
	testkit.Clean()
	t.Chdir(t.TempDir())
	cfg := config.Database{URL: "postgres://admin:secret@bad%host", MaxConns: 1, OperationTimeout: time.Second}
	if _, err := postgres.Open(context.Background(), cfg); err == nil || strings.Contains(err.Error(), "secret") {
		t.Fatal("expected sanitized configuration error")
	}
	cfg.MinConns = 2
	if _, err := postgres.Open(context.Background(), cfg); err == nil {
		t.Fatal("invalid pool limits")
	}
}
