package bootstrap

import (
	"context"
	"log/slog"
	"notification-service/internal/config"
	"notification-service/internal/delivery"
	"notification-service/internal/health"
	"notification-service/internal/mailbox"
	"notification-service/internal/notification/application"
	"notification-service/internal/postgres"
	"notification-service/internal/rabbitmq"
	httpapi "notification-service/internal/transport/http"
	"notification-service/internal/worker"
	"sync"
	"time"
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
	jobs, err := config.LoadJobs(cfg, settings.Database.OperationTimeout)
	if err != nil {
		return err
	}
	run, cancel := context.WithCancel(ctx)
	var wg sync.WaitGroup
	defer func() { cancel(); wg.Wait() }()
	wg.Go(func() { worker.Publish(run, jobs, pool, settings.Database.OperationTimeout) })
	wg.Go(func() {
		for {
			select {
			case <-run.Done():
				return
			case <-time.After(min(jobs.Stale, time.Minute)):
				if stale, err := pool.Stale(run, jobs.Stale); err == nil && stale {
					slog.Warn("overdue outbox events", "threshold", jobs.Stale)
				}
			}
		}
	})
	if jobs.Fake {
		slog.Warn("development workers simulate provider acceptance", "workers", jobs.Workers)
		d := application.Deliverer{Store: store, Sender: delivery.Fake{}, Lease: jobs.Delivery, Push: jobs.Push, Email: jobs.Email, Limit: jobs.Attempts}
		for range jobs.Workers {
			wg.Go(func() { worker.Consume(run, jobs, d) })
		}
	}
	return httpapi.Run(run, cfg, httpapi.NewRouter(cfg, checks, application.Acceptor{Store: store}))
}
