package bootstrap

import (
	"context"
	"notification-service/internal/config"
	"notification-service/internal/health"
	"notification-service/internal/mailbox"
	"notification-service/internal/notification/application"
	"notification-service/internal/postgres"
	"notification-service/internal/rabbitmq"
	httpapi "notification-service/internal/transport/http"
)

// Run connects the HTTP adapter to dependency probes and starts the listener.
func Run(ctx context.Context, cfg config.Config) error {
	settings, err := config.LoadAcceptance(cfg.Development)
	if err != nil {
		return err
	}
	keys, err := mailbox.Load(settings.KeyFile)
	if err != nil {
		return err
	}
	pool, err := postgres.NewPool(settings.Database)
	if err != nil {
		return err
	}
	defer pool.Close()
	store := postgres.NewAcceptance(pool, keys, settings.Budget)
	checks := health.Checks{Postgres: store.Ready, RabbitMQ: func(ctx context.Context) bool { return rabbitmq.Ping(ctx, cfg.Readiness.RabbitMQURL) }}
	return httpapi.Run(ctx, cfg, httpapi.NewRouter(cfg, checks, application.Acceptor{Store: store}))
}
