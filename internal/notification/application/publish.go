package application

import (
	"context"
	"math/rand/v2"
	"time"
)

type Event struct {
	Version      int     `json:"version"`
	ID           string  `json:"event_id"`
	Notification string  `json:"notification_id"`
	Delivery     *string `json:"delivery_id"`
}
type Claim struct {
	Event
	Token   string
	Attempt int
	Expired bool
	Age     time.Duration
}
type Outbox interface {
	ClaimEvents(context.Context, int, time.Duration) ([]Claim, error)
	FinishPublish(context.Context, Claim, string, time.Duration) error
}
type Publisher interface {
	Publish(context.Context, Event) string
}

// Backoff adds up to 20% jitter without overflowing on long outages.
func Backoff(n int, base, limit time.Duration) time.Duration {
	d := min(limit, base<<min(max(n-1, 0), 16))
	return min(limit, d+rand.N(d/5+1))
}
