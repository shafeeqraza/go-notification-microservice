package health

import (
	"context"
)

type Checks struct {
	Postgres, RabbitMQ func(context.Context) bool
}
