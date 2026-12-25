package postgres

import (
	"context"
	"errors"
	"github.com/jackc/pgx/v5"
	"notification-service/internal/fault"
	app "notification-service/internal/notification/application"
	"notification-service/internal/notification/domain"
	"time"
)

func (a *Acceptance) Quarantine(ctx context.Context, key, reason string) error {
	ctx, cancel := context.WithTimeout(ctx, a.pool.timeout)
	defer cancel()
	fault.Point("quarantine")
	_, err := a.pool.pool.Exec(ctx, `INSERT INTO notification.quarantine(dedup_key,reason,evidence)
VALUES ($1,$2,jsonb_build_object('sha256',$1::text)) ON CONFLICT DO NOTHING`, key, reason)
	return err
}

// Next serializes decisions for a job. No database lock spans a provider call.
func (a *Acceptance) Next(ctx context.Context, e app.Event, lease time.Duration) (*app.Attempt, error) {
	ctx, cancel := context.WithTimeout(ctx, a.pool.timeout)
	defer cancel()
	var job *app.Attempt
	err := pgx.BeginFunc(ctx, a.pool.pool, func(tx pgx.Tx) error {
		var resolved bool
		err := tx.QueryRow(ctx, `SELECT resolved_at IS NOT NULL FROM notification.outbox_events
WHERE event_id=$1 AND version=$2 AND notification_id=$3 AND delivery_id IS NOT DISTINCT FROM $4::uuid FOR UPDATE`, e.ID, e.Version, e.Notification, e.Delivery).Scan(&resolved)
		if errors.Is(err, pgx.ErrNoRows) {
			return app.ErrInvalidJob
		}
		if err != nil || resolved {
			return err
		}
		var x app.Attempt
		var blocked bool
		var ciphertext []byte
		err = tx.QueryRow(ctx, `SELECT d.id::text,d.channel,d.provider_key::text,d.attempt_count,d.status='in_progress',
 coalesce(d.lease_until,d.next_attempt_at,'-infinity')>now(),
 n.recipient_id,n.subject,n.body,d.email_ciphertext
 FROM notification.deliveries d JOIN notification.notifications n ON n.id=d.notification_id
 WHERE d.current_event_id=$1 AND d.status IN ('pending','retry_wait','in_progress')
 ORDER BY d.channel DESC LIMIT 1 FOR UPDATE OF d`, e.ID).Scan(&x.ID, &x.Channel, &x.Key, &x.Number, &x.Interrupted, &blocked, &x.Recipient, &x.Subject, &x.Body, &ciphertext)
		if errors.Is(err, pgx.ErrNoRows) {
			_, err = tx.Exec(ctx, `UPDATE notification.outbox_events SET resolved_at=now() WHERE event_id=$1`, e.ID)
			return err
		}
		if err != nil {
			return err
		}
		if blocked {
			return app.ErrBusy
		}
		x.Notification = e.Notification
		// Recover expired claims by fencing the old owner and settling its existing attempt.
		err = tx.QueryRow(ctx, `UPDATE notification.deliveries SET status='in_progress',
 attempt_count=attempt_count+CASE WHEN status='in_progress' THEN 0 ELSE 1 END,
 next_attempt_at=NULL,lease_token=gen_random_uuid(),lease_until=now()+$2::bigint*interval '1 microsecond',
 updated_at=now() WHERE id=$1 RETURNING lease_token::text,attempt_count`, x.ID, lease.Microseconds()).Scan(&x.Token, &x.Number)
		if err != nil {
			return err
		}
		if !x.Interrupted {
			_, err = tx.Exec(ctx, `INSERT INTO notification.delivery_attempts(delivery_id,attempt_no,event_id) VALUES ($1,$2,$3)`, x.ID, x.Number, e.ID)
			if err != nil {
				return err
			}
			if x.Channel == "email" {
				x.Email, err = a.keys.Open(e.Notification, ciphertext)
				x.Unreadable = err != nil
			}
		}
		job = &x
		return nil
	})
	return job, err
}
func (a *Acceptance) Complete(ctx context.Context, x app.Attempt, r domain.Result, status string, delay time.Duration) error {
	ctx, cancel := context.WithTimeout(ctx, a.pool.timeout)
	defer cancel()
	return pgx.BeginFunc(ctx, a.pool.pool, func(tx pgx.Tx) error {
		var event string
		err := tx.QueryRow(ctx, `SELECT current_event_id::text FROM notification.deliveries
WHERE id=$1 AND lease_token=$2 AND lease_until>clock_timestamp() AND attempt_count=$3 FOR UPDATE`, x.ID, x.Token, x.Number).Scan(&event)
		if err != nil {
			return err
		}
		tag, err := tx.Exec(ctx, `UPDATE notification.delivery_attempts SET finished_at=clock_timestamp(),outcome=$3,
 provider_id=nullif($4,''),error_code=nullif($5,'') WHERE delivery_id=$1 AND attempt_no=$2 AND finished_at IS NULL`, x.ID, x.Number, string(r.Outcome), r.Reference, r.Code)
		if err != nil {
			return err
		}
		if tag.RowsAffected() != 1 {
			return errors.New("missing active attempt")
		}
		var due *time.Time
		if status == "retry_wait" {
			err = tx.QueryRow(ctx, `INSERT INTO notification.outbox_events(event_id,notification_id,delivery_id,origin_attempt_no,available_at)
 VALUES(gen_random_uuid(),$1,$2,$3,now()+$4::bigint*interval '1 microsecond') RETURNING event_id::text,available_at`, x.Notification, x.ID, x.Number, delay.Microseconds()).Scan(&event, &due)
			if err != nil {
				return err
			}
		}
		tag, err = tx.Exec(ctx, `UPDATE notification.deliveries SET status=$3,current_event_id=$4,next_attempt_at=$5,
 lease_token=NULL,lease_until=NULL,provider_id=nullif($6,''),last_error_code=nullif($7,''),updated_at=now()
 WHERE id=$1 AND lease_token=$2 AND lease_until>clock_timestamp()`, x.ID, x.Token, status, event, due, r.Reference, r.Code)
		if err != nil {
			return err
		}
		if tag.RowsAffected() != 1 {
			return errors.New("delivery lease expired")
		}
		return nil
	})
}

// Keep draining existing work even when the acceptance storage budget is full.
func (a *Acceptance) CanConsume(ctx context.Context) bool {
	ctx, cancel := context.WithTimeout(ctx, a.pool.timeout)
	defer cancel()
	var writable bool
	err := a.pool.pool.QueryRow(ctx, `SELECT NOT pg_is_in_recovery() AND NOT current_setting('transaction_read_only')::boolean
 AND NOT EXISTS(SELECT FROM notification.delivery_attempts, notification.quarantine WHERE false)`).Scan(&writable)
	return err == nil && writable
}
