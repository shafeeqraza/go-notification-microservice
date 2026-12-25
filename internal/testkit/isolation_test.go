package testkit

import (
	"os"
	"strings"
	"testing"
)

func TestNoInheritedDependencies(t *testing.T) {
	for _, key := range []string{"DATABASE_URL", "MIGRATION_DATABASE_URL", "PGSERVICE", "PGHOST", "PGHOSTADDR", "PGPORT", "PGPASSWORD", "DB_PASSWORD", "RABBITMQ_URL", "DOCKER_HOST", "COMPOSE_FILE"} {
		t.Setenv(key, "decoy")
	}
	if strings.Contains(strings.Join(Env(), " "), "decoy") {
		t.Fatal("leaked configuration")
	}
	Clean()
	if os.Getenv("PGHOST") != "" || os.Getenv("DATABASE_URL") != "" {
		t.Fatal("driver defaults retained")
	}
}
func TestRejectUnowned(t *testing.T) {
	lab := &Lab{RunID: "test"}
	if lab.VerifyDB(t.Context(), "postgres", "127.0.0.1:5432") == nil {
		t.Fatal("unchecked database")
	}
	t.Setenv("PATH", t.TempDir())
	if lab.VerifyDB(t.Context(), strings.Repeat("a", 64), "127.0.0.1:5432") == nil {
		t.Fatal("missing docker must fail closed")
	}
}
