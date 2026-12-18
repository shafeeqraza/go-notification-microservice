package health

import (
	"context"
	"net"
	"time"

	"github.com/jackc/pgx/v5"
	amqp "github.com/rabbitmq/amqp091-go"
)

type Checks struct {
	Postgres, RabbitMQ func(context.Context) bool
}

func New(databaseURL, brokerURL string) Checks {
	return Checks{
		Postgres: func(ctx context.Context) bool {
			if databaseURL == "" {
				return false
			}
			conn, err := pgx.Connect(ctx, databaseURL)
			if err != nil {
				return false
			}
			defer conn.Close(ctx)
			return conn.Ping(ctx) == nil
		},
		RabbitMQ: func(ctx context.Context) bool {
			if brokerURL == "" {
				return false
			}
			// Bound both TCP setup and the authenticated AMQP handshake.
			ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
			defer cancel()
			deadline, _ := ctx.Deadline()
			var stop func() bool
			defer func() {
				if stop != nil {
					stop()
				}
			}()
			conn, err := amqp.DialConfig(brokerURL, amqp.Config{Dial: func(network, addr string) (net.Conn, error) {
				socket, err := (&net.Dialer{}).DialContext(ctx, network, addr)
				if err != nil {
					return nil, err
				}
				if err := socket.SetDeadline(deadline); err != nil {
					socket.Close()
					return nil, err
				}
				stop = context.AfterFunc(ctx, func() { socket.Close() })
				return socket, nil
			}})
			if err != nil {
				return false
			}
			return conn.CloseDeadline(deadline) == nil
		},
	}
}
