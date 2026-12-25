//go:build integration

package testkit

import (
	amqp "github.com/rabbitmq/amqp091-go"

	"testing"
)

func (l *Lab) BrokerChannel(t *testing.T, id, password string) *amqp.Channel {
	addr := "amqp://test:" + password + "@" + l.Port(t, id, "5672") + "/"

	conn, err := amqp.Dial(addr)
	if err != nil {
		t.Fatal("test broker unavailable")
	}
	t.Cleanup(func() { conn.Close() })
	ch, err := conn.Channel()
	if err != nil {
		t.Fatal(err)
	}
	return ch
}
func (l *Lab) Malformed(t *testing.T, id, password, queue string) {
	ch := l.BrokerChannel(t, id, password)
	if err := ch.PublishWithContext(t.Context(), "", queue, true, false, amqp.Publishing{Body: []byte("bad")}); err != nil {
		t.Fatal(err)
	}
}
