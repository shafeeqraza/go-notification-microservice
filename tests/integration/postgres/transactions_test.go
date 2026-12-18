//go:build integration

package postgres_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"notification-service/internal/config"
	"notification-service/internal/postgres"
)

func transactions(t *testing.T, c *cluster, admin *pgx.Conn) {
	cfg := config.Database{URL: c.url("notification_runtime", "postgres"), MaxConns: 4, OperationTimeout: 10 * time.Second}
	pool, err := postgres.Open(t.Context(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	start := make(chan struct{})
	results := make(chan error, 100)
	for range 100 {
		go func() {
			<-start
			results <- pool.WithTx(t.Context(), func(ctx context.Context, tx pgx.Tx) error {
				var id string
				err := tx.QueryRow(ctx, `INSERT INTO notification.receipts VALUES
                    ('race','key',gen_random_uuid(),1,decode(repeat('00',32),'hex'))
                    ON CONFLICT(source_service,idempotency_key) DO NOTHING RETURNING notification_id`).Scan(&id)
				if errors.Is(err, pgx.ErrNoRows) {
					return tx.QueryRow(ctx, `SELECT notification_id FROM notification.receipts
                        WHERE source_service='race' AND idempotency_key='key'`).Scan(&id)
				}
				if err != nil {
					return err
				}
				if _, err := tx.Exec(ctx, `INSERT INTO notification.notifications VALUES ($1,'u','race','t','s','b')`, id); err != nil {
					return err
				}
				_, err = tx.Exec(ctx, `WITH job AS (
                    INSERT INTO notification.outbox_events(event_id,notification_id)
                    VALUES (gen_random_uuid(),$1) RETURNING notification_id,event_id)
                    INSERT INTO notification.deliveries(id,notification_id,channel,email_ciphertext,current_event_id,provider_key)
                    SELECT gen_random_uuid(),notification_id,channel,CASE WHEN channel='email' THEN 'protected'::bytea END,event_id,gen_random_uuid()
                    FROM job CROSS JOIN (VALUES ('push'),('email')) AS channels(channel)`, id)
				return err
			})
		}()
	}
	close(start)
	for range 100 {
		if err := <-results; err != nil {
			t.Error(err)
		}
	}
	check(t, admin, `SELECT count(DISTINCT n.id)=1 AND count(DISTINCT e.event_id)=1 AND count(*)=2
        FROM notification.notifications n JOIN notification.outbox_events e ON e.notification_id=n.id
        JOIN notification.deliveries d ON d.current_event_id=e.event_id WHERE n.source_service='race'`)

	cfg.MaxConns = 1
	cfg.OperationTimeout = 2 * time.Second
	single, err := postgres.Open(t.Context(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer single.Close()
	noop := func(context.Context, pgx.Tx) error { return nil }
	sentinel := errors.New("rollback")
	err = single.WithTx(t.Context(), func(ctx context.Context, tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `INSERT INTO notification.quarantine(dedup_key,reason,evidence) VALUES('rollback','test','{}')`); err != nil {
			return err
		}
		wait, cancel := context.WithTimeout(ctx, 75*time.Millisecond)
		defer cancel()
		if err := single.WithTx(wait, noop); !errors.Is(err, context.DeadlineExceeded) {
			t.Errorf("pool wait: %v", err)
		}
		return sentinel
	})
	if !errors.Is(err, sentinel) {
		t.Fatal(err)
	}
	func() {
		defer func() {
			if recover() != sentinel {
				t.Fatal("expected panic")
			}
		}()
		_ = single.WithTx(t.Context(), func(context.Context, pgx.Tx) error { panic(sentinel) })
	}()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	err = single.WithTx(ctx, func(ctx context.Context, tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `INSERT INTO notification.quarantine(dedup_key,reason,evidence) VALUES('cancel','test','{}')`)
		cancel()
		return err
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("cancel: %v", err)
	}
	if err = single.WithTx(t.Context(), noop); err != nil {
		t.Fatal(err)
	}
	check(t, admin, "SELECT count(*)=0 FROM notification.quarantine WHERE dedup_key IN ('rollback','cancel')")
}
