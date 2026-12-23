package bootstrap

import (
	"context"
	"notification-service/internal/config"
	"notification-service/internal/health"
	"notification-service/internal/postgres"
	"notification-service/internal/rabbitmq"
	httpapi "notification-service/internal/transport/http"
)

// Run connects the HTTP adapter to dependency probes and starts the listener.
func Run(ctx context.Context, cfg config.Config) error {
	checks := health.Checks{Postgres: func(ctx context.Context) bool { return postgres.Ping(ctx, cfg.Readiness.PostgresURL) }, RabbitMQ: func(ctx context.Context) bool { return rabbitmq.Ping(ctx, cfg.Readiness.RabbitMQURL) }}
	return httpapi.Run(ctx, cfg, httpapi.NewRouterWithChecks(cfg, checks))
}
