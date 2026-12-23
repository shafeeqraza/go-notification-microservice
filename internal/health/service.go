package health

import (
	"context"
	"time"
)

// Probe runs both checks under a shared deadline.
func (checks Checks) Probe(parent context.Context) (bool, bool) {
	ctx, cancel := context.WithTimeout(parent, 3*time.Second)
	defer cancel()
	pg := make(chan bool, 1)
	go func() { pg <- checks.Postgres(ctx) }()
	mqUp := checks.RabbitMQ(ctx)
	pgUp := <-pg

	return pgUp, mqUp
}
