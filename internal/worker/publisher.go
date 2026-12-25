package worker

import (
	"context"
	"log/slog"
	"math/rand/v2"
	"notification-service/internal/config"
	"notification-service/internal/fault"
	app "notification-service/internal/notification/application"
	"notification-service/internal/rabbitmq"
	"time"
)

func wait(ctx context.Context, d time.Duration) bool {
	select {
	case <-ctx.Done():
		return false
	case <-time.After(d):
		return true
	}
}
func Publish(ctx context.Context, j config.Jobs, store app.Outbox, margin time.Duration) {
	wait(ctx, rand.N(j.Interval))
	for failures := 1; ctx.Err() == nil; failures++ {
		s, err := rabbitmq.Open(ctx, j, true)
		if err == nil {
			slog.Info("publisher connected")
			for ctx.Err() == nil {
				select {
				case <-s.Closed():
					err = context.Canceled
				default:
				}
				if err != nil || !publishBatch(ctx, j, store, s, margin) {
					break
				}
				failures = 0
				wait(ctx, j.Interval)
			}
			s.Close()
		}
		if ctx.Err() == nil {
			slog.Warn("publisher reconnecting")
			wait(ctx, app.Backoff(failures, time.Second, j.MaxBackoff))
		}
	}
}
func publishBatch(ctx context.Context, j config.Jobs, store app.Outbox, s app.Publisher, margin time.Duration) bool {
	deadline := time.Now().Add(j.Lease - margin)
	batch, err := store.ClaimEvents(ctx, j.Batch, j.Lease)
	if err != nil {
		slog.Warn("outbox claim failed")
		return true
	}
	if len(batch) > 0 {
		fault.Point("claimed")
	}
	healthy := true
	cleanup, cancelCleanup := context.WithCancel(context.Background())
	defer cancelCleanup()
	stop := context.AfterFunc(ctx, func() { time.AfterFunc(min(margin, 5*time.Second), cancelCleanup) })
	defer stop()
	for _, c := range batch {
		if c.Expired {
			slog.Warn("expired publication lease", "event", c.ID)
		}
		if c.Age >= j.Stale {
			slog.Warn("stale publication", "age", c.Age)
		}
		reason := "unstarted"
		var delay time.Duration
		if healthy && ctx.Err() == nil && time.Until(deadline) > j.Confirm {
			start := time.Now()
			send, cancel := context.WithTimeout(ctx, j.Confirm)
			fault.Point("before_send")
			reason = s.Publish(send, c.Event)
			if reason == "" {
				fault.Point("confirmed")
			}
			cancel()
			if reason != "" {
				healthy = false
				delay = app.Backoff(c.Attempt, time.Second, j.MaxBackoff)
				slog.Error("publication failed", "reason", reason, "event", c.ID)
			} else {
				slog.Debug("publication confirmed", "latency", time.Since(start))
			}
		}
		save, cancel := context.WithDeadline(cleanup, deadline.Add(margin))
		err = store.FinishPublish(save, c, reason, delay)
		if err == nil && reason == "" {
			fault.Point("published")
			if len(batch) > 1 {
				fault.Point("batch")
			}
		}
		cancel()
		if err != nil {
			slog.Warn("publication result unavailable")
			return false
		}
	}
	return healthy
}
