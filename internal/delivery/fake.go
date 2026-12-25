package delivery

import (
	"context"
	"notification-service/internal/fault"
	"notification-service/internal/notification/application"
	"notification-service/internal/notification/domain"
)

// Fake accepts by default. Tests can script each channel independently.
type Fake struct {
	Push, Email domain.Outcome
	Timeout     string
}

func (f Fake) Send(ctx context.Context, r application.SendRequest) domain.Result {
	if f.Timeout == r.Channel {
		<-ctx.Done()
		return domain.Result{Outcome: domain.Uncertain, Code: "timeout"}
	}
	outcome := f.Push
	if r.Channel == "email" {
		outcome = f.Email
	}
	if outcome == "" || outcome == domain.Accepted {
		if fault.Sent(r.Key) {
			return domain.Result{Outcome: domain.Temporary, Code: "simulated"}
		}
		return domain.Result{Outcome: domain.Accepted, Reference: "fake-" + r.Key}
	}
	return domain.Result{Outcome: outcome, Code: "fake_" + string(outcome)}
}
