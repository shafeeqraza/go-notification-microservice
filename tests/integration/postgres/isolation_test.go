//go:build integration

package postgres_test

import (
	"net"
	"notification-service/internal/testkit"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestDatabaseIsolation(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	addr := ln.Addr().String()
	for _, key := range []string{"DATABASE_URL", "MIGRATION_DATABASE_URL", "RABBITMQ_URL"} {
		t.Setenv(key, "postgres://decoy@"+addr+"/real")
	}
	t.Setenv("PGHOST", "127.0.0.1")
	t.Setenv("PGPORT", addr[len("127.0.0.1:"):])
	testkit.Clean()
	c := start(t)
	t.Run("concurrent fixture must reject foreign ownership", func(t *testing.T) {
		other := testkit.New(t)
		if other.VerifyDB(t.Context(), c.id, c.addr) == nil {
			t.Fatal("accepted unrelated container")
		}
	})
	if c.lab.VerifyDB(t.Context(), c.id, addr) == nil {
		t.Fatal("mismatched address accepted")
	}
	if err = os.WriteFile(filepath.Join(filepath.Dir(c.bin), ".env"), []byte("DATABASE_URL=postgres://decoy@"+addr+"\nMIGRATION_DATABASE_URL=postgres://decoy@"+addr+"\nPGSERVICE=decoy"), 0600); err != nil {
		t.Fatal(err)
	}
	c.bootstrap(t, "postgres")
	c.migrate(t, "version 5", "up")
	ln.(*net.TCPListener).SetDeadline(time.Now().Add(100 * time.Millisecond))
	if conn, err := ln.Accept(); err == nil {
		conn.Close()
		t.Fatal("reached decoy")
	}
}
