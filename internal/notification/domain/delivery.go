package domain

import "time"

type Outcome string

const (
	Accepted  Outcome = "accepted"
	Temporary Outcome = "temporary_failure"
	Rejected  Outcome = "rejected"
	Uncertain Outcome = "uncertain"
)

type Result struct {
	Outcome         Outcome
	Reference, Code string
	RetryAfter      time.Duration
	Hold            bool
}

func (r Result) Status(attempt, limit int) string {
	if r.Hold {
		return "held"
	}
	switch r.Outcome {
	case Accepted, Rejected:
		return string(r.Outcome)
	case Temporary, Uncertain:
		if attempt >= limit {
			return "exhausted"
		}
		return "retry_wait"
	default:
		return "held"
	}
}
