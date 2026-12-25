package application

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"notification-service/internal/fault"
	"notification-service/internal/notification/domain"
	"regexp"
	"time"
)

type SendRequest struct {
	Channel, Key, Notification, Recipient, Email, Subject, Body string
}
type Sender interface {
	Send(context.Context, SendRequest) domain.Result
}
type Attempt struct {
	SendRequest
	ID, Token               string
	Number                  int
	Interrupted, Unreadable bool
}

var ErrInvalidJob = errors.New("job does not match outbox")
var ErrBusy = errors.New("delivery leased or scheduled")

type DeliveryStore interface {
	CanConsume(context.Context) bool
	Next(context.Context, Event, time.Duration) (*Attempt, error)
	Complete(context.Context, Attempt, domain.Result, string, time.Duration) error
	Quarantine(context.Context, string, string) error
}
type Deliverer struct {
	Store              DeliveryStore
	Sender             Sender
	Lease, Push, Email time.Duration
	Limit              int
}

var uuid = regexp.MustCompile("^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$")

func decode(body []byte, messageID string) (Event, bool) {
	var e Event
	if len(body) > 1024 || json.Unmarshal(body, &e) != nil {
		return e, false
	}
	dec := json.NewDecoder(bytes.NewReader(body))
	if token, _ := dec.Token(); token != json.Delim('{') {
		return e, false
	}
	required := map[string]bool{"version": true, "notification_id": true, "delivery_id": true, "event_id": true}
	for dec.More() {
		key, _ := dec.Token()
		name, _ := key.(string)
		if !required[name] {
			return e, false
		}
		delete(required, name)
		var raw json.RawMessage
		if dec.Decode(&raw) != nil {
			return e, false
		}
	}
	return e, len(required) == 0 && e.Version == 1 && e.ID == messageID && uuid.MatchString(e.ID) && uuid.MatchString(e.Notification) && (e.Delivery == nil || uuid.MatchString(*e.Delivery))
}

// Handle returns nil only after resolution or durable quarantine.
func (d Deliverer) Handle(ctx context.Context, body []byte, messageID string) error {
	e, valid := decode(body, messageID)
	bad := func(reason string) error {
		slog.Error("quarantining job", "reason", reason)
		return d.Store.Quarantine(ctx, fmt.Sprintf("%x", sha256.Sum256(body)), reason)
	}
	if !valid {
		return bad("invalid_envelope")
	}
	for ctx.Err() == nil {
		started := time.Now()
		a, err := d.Store.Next(ctx, e, d.Lease)
		if errors.Is(err, ErrInvalidJob) {
			return bad("unknown_or_mismatched_event")
		}
		if errors.Is(err, ErrBusy) {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(time.Second):
				continue
			}
		}
		if err != nil || a == nil {
			return err
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if time.Since(started) >= d.Lease-max(d.Push, d.Email) {
			return ErrBusy
		}
		fault.Point("delivery_claimed")
		r := d.submit(ctx, *a)
		status := r.Status(a.Number, d.Limit)
		var delay time.Duration
		if status == "retry_wait" {
			delay = max(r.RetryAfter, Backoff(a.Number, 5*time.Second, time.Minute))
		}
		if err = d.Store.Complete(ctx, *a, r, status, delay); err != nil {
			return err
		}
		if status == "retry_wait" {
			fault.Point("retry")
		}
		if a.Channel == "push" {
			fault.Point("between")
		}
		if status == "exhausted" || status == "held" {
			slog.Error("delivery needs review", "delivery", a.ID, "status", status)
		}
	}
	return ctx.Err()
}
func (d Deliverer) submit(ctx context.Context, a Attempt) domain.Result {
	if a.Interrupted {
		return domain.Result{Outcome: domain.Uncertain, Code: "interrupted"}
	}
	if a.Unreadable {
		return domain.Result{Outcome: domain.Rejected, Code: "mailbox_unavailable", Hold: true}
	}
	timeout := d.Push
	if a.Channel == "email" {
		timeout = d.Email
	}
	call, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	fault.Point("before_provider")
	r := d.Sender.Send(call, a.SendRequest)
	fault.Point("accepted")
	if call.Err() != nil {
		return domain.Result{Outcome: domain.Uncertain, Code: "timeout"}
	}
	return r
}
