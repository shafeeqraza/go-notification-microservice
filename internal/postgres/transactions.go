package postgres

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"
)

// WithTx bounds acquisition, database work and commit under one deadline.
// Use the supplied context for every query. Callers must resolve ambiguous
// commits using the original idempotency key. Never retry a callback here.
func (p *Pool) WithTx(ctx context.Context, work func(context.Context, pgx.Tx) error) error {
	ctx, cancel := context.WithTimeout(ctx, p.timeout)
	defer cancel()
	tx, err := p.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.ReadCommitted})
	if err != nil {
		return err
	}
	defer func() {
		// Cancellation of the original request must not skip cleanup.
		cleanup, done := context.WithTimeout(context.WithoutCancel(ctx), min(time.Second, p.timeout))
		defer done()
		_ = tx.Rollback(cleanup) // safe after commit, pgx discards failed connections
	}()
	if err = work(ctx, tx); err != nil {
		return err
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	return tx.Commit(ctx)
}
