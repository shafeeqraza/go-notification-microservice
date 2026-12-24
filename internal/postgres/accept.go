package postgres

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"notification-service/internal/mailbox"
	"notification-service/internal/notification/application"
)

type Acceptance struct {
	pool    *Pool
	keys    *mailbox.Keys
	limit   int64
	mu      sync.Mutex
	checked time.Time
	full    bool
}

func NewAcceptance(p *Pool, keys *mailbox.Keys, budget int64) *Acceptance {
	return &Acceptance{pool: p, keys: keys, limit: budget - budget/10}
}

// Admit against the notification schema's allocated bytes including indexes
// and TOAST. This is a soft budget, independent of host disk alarms.
func (a *Acceptance) space(ctx context.Context) (bool, error) {
	a.mu.Lock()
	if time.Since(a.checked) < 5*time.Second {
		full := a.full
		a.mu.Unlock()
		return !full, nil
	}
	a.mu.Unlock()
	var used int64
	err := a.pool.pool.QueryRow(ctx, `SELECT coalesce(sum(pg_total_relation_size(oid)),0)::bigint
 FROM pg_class WHERE relnamespace='notification'::regnamespace AND relkind='r'`).Scan(&used)
	if err != nil {
		return false, err
	}
	a.mu.Lock()
	a.full = used >= a.limit
	a.checked = time.Now()
	a.mu.Unlock()
	return used < a.limit, nil
}

func (a *Acceptance) Ready(ctx context.Context) bool {
	ok, err := a.space(ctx)
	if err != nil || !ok {
		return false
	}
	var ready bool
	err = a.pool.pool.QueryRow(ctx, `SELECT current_setting('transaction_read_only')='off'
 AND NOT pg_is_in_recovery()
 AND (SELECT count(*)=4 AND bool_and(has_table_privilege(oid,'INSERT') AND has_table_privilege(oid,'SELECT'))
 FROM pg_class WHERE relnamespace='notification'::regnamespace AND relname IN ('receipts','notifications','deliveries','outbox_events'))
 AND NOT EXISTS (SELECT r.fingerprint_version,n.metadata,d.email_ciphertext,e.origin_attempt_no
 FROM notification.receipts r, notification.notifications n, notification.deliveries d, notification.outbox_events e WHERE false)`).Scan(&ready)
	return err == nil && ready
}

func loadReceipt(ctx context.Context, db interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}, r application.Request) (application.Receipt, error) {
	var receipt application.Receipt
	var digest []byte
	err := db.QueryRow(ctx, `SELECT notification_id::text,fingerprint_version,fingerprint
 FROM notification.receipts WHERE source_service=$1 AND idempotency_key=$2`, r.Source, r.Key).Scan(&receipt.ID, &receipt.Version, &digest)
	if err != nil {
		return receipt, err
	}
	if len(digest) != len(receipt.Fingerprint) {
		return receipt, application.ErrUnavailable
	}
	copy(receipt.Fingerprint[:], digest)
	return receipt, nil
}

func (a *Acceptance) ReserveOrLoad(ctx context.Context, r application.Request, candidate application.Receipt) (application.Receipt, error) {
	ctx, cancel := context.WithTimeout(ctx, a.pool.timeout)
	defer cancel()
	ok, err := a.space(ctx)
	if err != nil {
		return application.Receipt{}, err
	}
	if !ok {
		stored, err := loadReceipt(ctx, a.pool.pool, r)
		if errors.Is(err, pgx.ErrNoRows) {
			return application.Receipt{}, application.ErrUnavailable
		}
		return stored, err
	}
	var result application.Receipt
	err = a.pool.WithTx(ctx, func(ctx context.Context, tx pgx.Tx) error {
		for {
			if err := ctx.Err(); err != nil {
				return err
			}
			err := tx.QueryRow(ctx, `INSERT INTO notification.receipts
 (source_service,idempotency_key,notification_id,fingerprint_version,fingerprint)
 VALUES ($1,$2,gen_random_uuid(),$3,$4)
 ON CONFLICT (source_service,idempotency_key) DO NOTHING RETURNING notification_id::text`,
				r.Source, r.Key, candidate.Version, candidate.Fingerprint[:]).Scan(&candidate.ID)
			if err == nil {
				result = candidate
				return a.insert(ctx, tx, r, candidate.ID)
			}
			if !errors.Is(err, pgx.ErrNoRows) {
				return err
			}
			// Read Committed gives this statement a fresh snapshot of the winner.
			stored, err := loadReceipt(ctx, tx, r)
			if errors.Is(err, pgx.ErrNoRows) {
				continue
			}
			result = stored
			return err
		}
	})
	if err != nil {
		return application.Receipt{}, err
	}
	return result, nil
}

func (a *Acceptance) insert(ctx context.Context, tx pgx.Tx, r application.Request, id string) error {
	n := r.Notification
	_, err := tx.Exec(ctx, `INSERT INTO notification.notifications
 (id,recipient_id,source_service,type,subject,body,metadata) VALUES ($1,$2,$3,$4,$5,$6,$7)`,
		id, n.RecipientID, r.Source, n.Type, n.Subject, n.Body, n.Metadata)
	if err != nil || len(n.Channels) == 0 {
		return err
	}
	var event string
	err = tx.QueryRow(ctx, `INSERT INTO notification.outbox_events (event_id,notification_id)
 VALUES (gen_random_uuid(),$1) RETURNING event_id::text`, id).Scan(&event)
	if err != nil {
		return err
	}
	for _, channel := range n.Channels {
		var destination []byte
		if channel == "email" {
			destination = a.keys.Seal(id, *n.Email)
		}
		_, err = tx.Exec(ctx, `INSERT INTO notification.deliveries
 (id,notification_id,channel,email_ciphertext,current_event_id,provider_key)
 VALUES (gen_random_uuid(),$1,$2,$3,$4,gen_random_uuid())`, id, channel, destination, event)
		if err != nil {
			return err
		}
	}
	return nil
}
