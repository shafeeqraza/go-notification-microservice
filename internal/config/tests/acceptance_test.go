package config_test

import (
	"notification-service/internal/config"
	"notification-service/internal/testkit"
	"testing"
)

func TestAcceptanceConfig(t *testing.T) {
	testkit.Clean()
	t.Chdir(t.TempDir())
	t.Setenv("DATABASE_URL", "postgres://localhost/test")
	t.Setenv("NOTIFICATION_STORAGE_BYTES", "")
	if _, err := config.LoadAcceptance(false); err == nil {
		t.Fatal("production without storage budget")
	}
	cfg, err := config.LoadAcceptance(true)
	if err != nil || cfg.Budget != 1<<30 {
		t.Fatal("development budget", err)
	}
	t.Setenv("NOTIFICATION_STORAGE_BYTES", "-1")
	if _, err := config.LoadAcceptance(true); err == nil {
		t.Fatal("negative budget")
	}
	t.Setenv("NOTIFICATION_STORAGE_BYTES", "1234")
	t.Setenv("MAILBOX_KEYS_FILE", "/secret/keys")
	cfg, err = config.LoadAcceptance(false)
	if err != nil || cfg.Budget != 1234 || cfg.KeyFile != "/secret/keys" {
		t.Fatal("explicit settings", err)
	}
}
