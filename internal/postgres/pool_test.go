package postgres

import (
	"context"
	"strings"
	"testing"
	"time"

	"notification-service/internal/config"
)

func TestInvalidPool(t *testing.T) {
	cfg := config.Database{URL: "postgres://admin:secret@bad%host", MaxConns: 1, OperationTimeout: time.Second}
	if _, err := Open(context.Background(), cfg); err == nil || strings.Contains(err.Error(), "secret") {
		t.Fatal("expected sanitized configuration error")
	}
	cfg.MinConns = 2
	if _, err := Open(context.Background(), cfg); err == nil {
		t.Fatal("invalid pool limits")
	}
}
