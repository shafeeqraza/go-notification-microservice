package postgres

import (
	"context"
	"github.com/jackc/pgx/v5"
	app "notification-service/internal/notification/application"
	"time"
)

func (p *Pool) ClaimEvents(ctx context.Context, n int, lease time.Duration) ([]app.Claim, error) {
	ctx, cancel := context.WithTimeout(ctx, p.timeout)
	defer cancel()
	rows, err := p.pool.Query(ctx, `WITH due AS (
 SELECT event_id,status,CASE WHEN status='pending' THEN available_at ELSE lease_until END AS due_at
 FROM notification.outbox_events WHERE resolved_at IS NULL AND
 ((status='pending' AND available_at<=now()) OR (status='claimed' AND lease_until<=now()))
 ORDER BY due_at,event_id LIMIT $1 FOR UPDATE SKIP LOCKED
), claimed AS (
 UPDATE notification.outbox_events e SET status='claimed',lease_token=gen_random_uuid(),
 lease_until=now()+$2::bigint*interval '1 microsecond',attempt_count=attempt_count+1
 FROM due WHERE e.event_id=due.event_id
 RETURNING e.version,e.event_id::text,e.notification_id::text,e.delivery_id::text,e.lease_token::text,e.attempt_count,due.status='claimed' AS expired,due.due_at
) SELECT version,event_id,notification_id,delivery_id,lease_token,attempt_count,expired,
 (extract(epoch from now()-due_at)*1000000)::bigint FROM claimed ORDER BY due_at,event_id`, n, lease.Microseconds())
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (app.Claim, error) {
		var c app.Claim
		var us int64
		err := r.Scan(&c.Version, &c.ID, &c.Notification, &c.Delivery, &c.Token, &c.Attempt, &c.Expired, &us)
		c.Age = time.Duration(us) * time.Microsecond
		return c, err
	})
}

func (p *Pool) FinishPublish(ctx context.Context, c app.Claim, reason string, delay time.Duration) error {
	ctx, cancel := context.WithTimeout(ctx, p.timeout)
	defer cancel()
	_, err := p.pool.Exec(ctx, `UPDATE notification.outbox_events SET
 status=CASE WHEN $3='' THEN 'published' ELSE 'pending' END,
 published_at=CASE WHEN $3='' THEN now() ELSE published_at END,
 available_at=CASE WHEN $3='' THEN available_at ELSE now()+$4::bigint*interval '1 microsecond' END,
 last_error_code=nullif($3,''),lease_token=NULL,lease_until=NULL
 WHERE event_id=$1 AND lease_token=$2 AND lease_until>clock_timestamp() AND status='claimed'`, c.ID, c.Token, reason, delay.Microseconds())
	return err
}

func (p *Pool) Stale(ctx context.Context, age time.Duration) (bool, error) {
	ctx, cancel := context.WithTimeout(ctx, p.timeout)
	defer cancel()
	var stale bool
	err := p.pool.QueryRow(ctx, `SELECT EXISTS(SELECT FROM notification.outbox_events WHERE resolved_at IS NULL AND
 ((status='pending' AND available_at<now()-$1::bigint*interval '1 microsecond') OR
 (status='claimed' AND lease_until<now()-$1::bigint*interval '1 microsecond')))`, age.Microseconds()).Scan(&stale)
	return stale, err
}
