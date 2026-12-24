// Package postgres owns notification storage and its connection budget.
package postgres

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"notification-service/internal/config"
)

type Pool struct {
	pool    *pgxpool.Pool
	timeout time.Duration
}

func Open(ctx context.Context, cfg config.Database) (*Pool, error) {
	p, err := NewPool(cfg)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, cfg.OperationTimeout)
	defer cancel()
	if err := p.pool.Ping(ctx); err != nil {
		p.Close()
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, errors.New("PostgreSQL ping failed, check the connection and credentials")
	}
	return p, nil
}

// NewPool allows the API to serve liveness during database outages.
func NewPool(cfg config.Database) (*Pool, error) {
	if cfg.URL == "" || cfg.MaxConns <= 0 || cfg.MinConns < 0 || cfg.MinConns > cfg.MaxConns || cfg.OperationTimeout <= 0 {
		return nil, errors.New("invalid database configuration")
	}
	settings, err := pgxpool.ParseConfig(cfg.URL)
	if err != nil {
		return nil, errors.New("invalid DATABASE_URL")
	}
	settings.MaxConns, settings.MinConns = cfg.MaxConns, cfg.MinConns
	settings.ConnConfig.ConnectTimeout = cfg.OperationTimeout
	pool, err := pgxpool.NewWithConfig(context.Background(), settings)
	if err != nil {
		return nil, errors.New("cannot initialize PostgreSQL pool")
	}
	return &Pool{pool: pool, timeout: cfg.OperationTimeout}, nil
}

func (p *Pool) Close()              { p.pool.Close() }
func (p *Pool) Stat() *pgxpool.Stat { return p.pool.Stat() }
