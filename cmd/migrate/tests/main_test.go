package migrate_test

import (
	"notification-service/internal/testkit"
	"strings"
	"testing"

	"notification-service/internal/migrate"
)

func TestArguments(t *testing.T) {
	testkit.Clean()
	t.Chdir(t.TempDir())
	for cmd, n := range map[string]int{"up": 0, "version": 0, "down": 1, "down 2": 2} {
		if got, err := migrate.Parse(strings.Fields(cmd)); err != nil || got != n {
			t.Fatalf("%s: %v %v", cmd, got, err)
		}
	}
	for _, cmd := range []string{"", "force 1", "drop", "down 0", "down -2", "down all", "up 2", "down 1 2", "version x"} {
		if _, err := migrate.Parse(strings.Fields(cmd)); err == nil {
			t.Errorf("accepted %q", cmd)
		}
	}
}

func TestCredentialErrors(t *testing.T) {
	testkit.Clean()
	t.Chdir(t.TempDir())
	t.Setenv("MIGRATION_DATABASE_URL", "postgres://admin:secret@bad%url")
	if err := migrate.Run([]string{"up"}); err == nil || strings.Contains(err.Error(), "secret") {
		t.Fatal("expected sanitized error")
	}
}
