//go:build integration && resilience

package postgres_test

import (
	"fmt"
	"notification-service/internal/rabbitmq"

	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestCrashBoundaries(t *testing.T) {
	r := newRig(t, 1, "crash")
	r.send(t, 0, "warmup")
	r.done(t, 1)
	parent := t
	n, extra := 1, 0
	arm := filepath.Join(r.probes[0], "arm")
	hit := filepath.Join(r.probes[0], "hit")
	for _, point := range []string{"claimed", "before_send", "sent", "confirmed", "published", "batch", "received", "delivery_claimed", "before_provider", "accepted", "between", "retry", "resolved", "quarantine", "publisher_database", "consumer_database"} {
		if !t.Run(point, func(t *testing.T) {
			stage := point
			switch point {
			case "publisher_database":
				stage = "confirmed"
			case "consumer_database":
				stage = "accepted"
			}
			write(t, hit, "")
			write(t, arm, stage)
			if point == "quarantine" {
				r.lab.Malformed(t, r.broker, r.pass, rabbitmq.Queue)
			} else {
				if point == "batch" {
					r.action(t, r.broker, "stop")
					for range 3 {
						r.send(t, 0, fmt.Sprint(n))
						n++
					}
					r.action(t, r.broker, "start")
				} else {
					r.send(t, 0, fmt.Sprint(n))
					n++
				}
			}
			eventually(t, time.Minute, "checkpoint "+stage, func() bool { b, _ := os.ReadFile(hit); return string(b) == stage })
			dbDown := stage != point
			if dbDown {
				r.action(t, r.id, "stop")
			}
			r.action(t, r.apps[0], "kill")
			write(t, arm, "")
			if dbDown {
				r.db.Close(t.Context())
				r.action(t, r.id, "start")
				r.addr = r.lab.Port(t, r.id, "5432")
				eventually(t, time.Minute, "verified database restart", func() bool { return r.lab.VerifyDB(t.Context(), r.id, r.addr) == nil })
				r.db = r.connect(parent, "postgres", "postgres")
			}
			r.action(t, r.apps[0], "start")
			r.live(t, 0)
			if point == "quarantine" {
				eventually(t, time.Minute, "quarantine", func() bool {
					var count int
					return r.db.QueryRow(t.Context(), "select count(*) from notification.quarantine").Scan(&count) == nil && count == 1
				})
			}
			r.done(t, n)
			if stage == "accepted" || stage == "retry" {
				extra++
			}
			r.calls(t, extra)
			check(t, r.db, `select not exists(select from notification.outbox_events where delivery_id is not null group by delivery_id,origin_attempt_no having count(*)>1)`)
		}) {
			break
		}
	}
}
func TestQueueCapacity(t *testing.T) {
	r := newRig(t, 1, "capacity")
	for i := range 15 {
		r.send(t, 0, fmt.Sprint(i))
	}
	eventually(t, 60*time.Second, "queue overflow", func() bool {
		var ok bool
		return r.db.QueryRow(t.Context(), `select exists(select from notification.outbox_events where status='pending' and last_error_code='nack')`).Scan(&ok) == nil && ok
	})
	check(t, r.db, "select count(*)=15 and bool_and(resolved_at is null) from notification.outbox_events")
}
func TestStorageCapacity(t *testing.T) {
	r := newRig(t, 1, "storage")
	if status, _ := r.post(0, "over"); status != 503 {
		t.Fatal(status)
	}
	check(t, r.db, "select count(*)=0 from notification.receipts")
}
