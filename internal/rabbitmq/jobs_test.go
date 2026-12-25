package rabbitmq

import (
	"context"
	amqp "github.com/rabbitmq/amqp091-go"
	"testing"
)

func TestConfirm(t *testing.T) {
	for _, tc := range []struct {
		name          string
		tag           uint64
		ack, returned bool
		want          string
	}{
		{"routed", 1, true, false, ""}, {"returned before ack", 1, true, true, "unroutable"}, {"negative", 1, false, false, "nack"}, {"stale sequence", 2, true, false, "unexpected_confirm"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := Session{returns: make(chan amqp.Return, 1), confirms: make(chan amqp.Confirmation, 1)}
			if tc.returned {
				s.returns <- amqp.Return{MessageId: "event"}
			}
			s.confirms <- amqp.Confirmation{DeliveryTag: tc.tag, Ack: tc.ack}
			if got := s.confirm(t.Context(), 1, "event"); got != tc.want {
				t.Fatal(got)
			}
		})
	}
	t.Run("timeout", func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		if (&Session{}).confirm(ctx, 1, "event") != "timeout" {
			t.Fatal("missing timeout")
		}
	})
}
