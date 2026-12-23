package postgres

import (
	"context"
	"github.com/jackc/pgx/v5"
)

// Ping checks connectivity using the supplied deadline.
func Ping(ctx context.Context, databaseURL string) bool {
	if databaseURL == "" {
		return false
	}
	conn, err := pgx.Connect(ctx, databaseURL)
	if err != nil {
		return false
	}
	defer conn.Close(ctx)
	return conn.Ping(ctx) == nil
}
