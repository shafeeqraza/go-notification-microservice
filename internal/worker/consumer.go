package worker

import (
	"context"
	"log/slog"
	"notification-service/internal/config"
	"notification-service/internal/fault"
	app "notification-service/internal/notification/application"
	"notification-service/internal/rabbitmq"
	"time"
)

func Consume(ctx context.Context, j config.Jobs, d app.Deliverer) {
	for failures := 1; ctx.Err() == nil; failures++ {
		if !d.Store.CanConsume(ctx) {
			slog.Warn("consumer waiting for writable storage")
			wait(ctx, app.Backoff(failures, time.Second, j.MaxBackoff))
			continue
		}
		session, err := rabbitmq.Open(ctx, j, false)
		if err == nil {
			stop := session.InterruptOnCancel(ctx)
			messages, err := session.Consume(ctx)
			if err == nil {
			loop:
				for ctx.Err() == nil {
					select {
					case <-ctx.Done():
						break loop
					case m, ok := <-messages:
						if !ok || ctx.Err() != nil {
							break loop
						}
						fault.Point("received")
						if err = d.Handle(ctx, m.Body, m.MessageId); err != nil {
							break loop
						}
						fault.Point("resolved")
						if err = m.Ack(false); err != nil {
							break loop
						}
						failures = 0
					}
				}
			}
			stop()
			session.Close()
		}
		if ctx.Err() == nil {
			slog.Warn("consumer reconnecting")
			wait(ctx, app.Backoff(failures, time.Second, j.MaxBackoff))
		}
	}
}
