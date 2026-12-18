//go:build integration

package postgres_test

import (
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
)

func plans(t *testing.T, owner, app *pgx.Conn) {
	data, err := os.ReadFile("fixtures/load.sql")
	if err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	sql(t, owner, string(data))
	t.Logf("load and analyze: %v", time.Since(start))
	for _, tc := range []struct{ index, query string }{
		{"idx_notifications_recipient_created", `SELECT id,subject FROM notification.notifications
            WHERE recipient_id='hot' ORDER BY created_at DESC,id DESC LIMIT 21`},
		{"idx_notifications_recipient_unread", `SELECT count(*) FROM notification.notifications
            WHERE recipient_id='hot' AND read_at IS NULL`},
		{"idx_notifications_recipient_unread", `UPDATE notification.notifications SET read_at=now()
            WHERE recipient_id='hot' AND read_at IS NULL AND created_at <= now()`},
		{"idx_outbox_pending", `SELECT event_id FROM notification.outbox_events
            WHERE status='pending' AND resolved_at IS NULL AND available_at<=now()
            ORDER BY available_at,event_id LIMIT 25 FOR UPDATE SKIP LOCKED`},
		{"idx_outbox_expired_leases", `SELECT event_id FROM notification.outbox_events
            WHERE status='claimed' AND resolved_at IS NULL AND lease_until<=now()
            ORDER BY lease_until,event_id LIMIT 25 FOR UPDATE SKIP LOCKED`},
		{"idx_outbox_unresolved_published", `SELECT event_id FROM notification.outbox_events
            WHERE status='published' AND resolved_at IS NULL AND published_at < now()
            ORDER BY published_at,event_id LIMIT 25`},
		{"idx_deliveries_expired_leases", `SELECT id FROM notification.deliveries
            WHERE status='in_progress' AND lease_until<=now() ORDER BY lease_until,id LIMIT 25`},
		{"idx_deliveries_current_event", `SELECT id FROM notification.deliveries
            WHERE current_event_id=md5('job-1')::uuid`},
	} {
		rows, err := app.Query(t.Context(), "EXPLAIN (ANALYZE, BUFFERS) "+tc.query)
		if err != nil {
			t.Fatal(err)
		}
		lines, err := pgx.CollectRows(rows, pgx.RowTo[string])
		if err != nil {
			t.Fatal(err)
		}
		plan := strings.Join(lines, "\n")
		t.Log(plan)
		if !strings.Contains(plan, tc.index) {
			t.Errorf("expected %s", tc.index)
		}
	}
}
