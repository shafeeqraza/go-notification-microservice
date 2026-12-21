// Command checkdeps tests authenticated connections without sending notifications.
package main

import (
	"context"
	"log"

	"time"

	amqp "github.com/rabbitmq/amqp091-go"

	"notification-service/internal/config"
	"notification-service/internal/postgres"
)

func main() {
	cfg, broker, err := config.Dependencies()
	if err != nil {
		log.Fatal(err)
	}
	pool, err := postgres.Open(context.Background(), cfg)
	if err != nil {
		log.Fatal(err)
	}
	pool.Close()
	log.Print("PostgreSQL connected")

	conn, err := amqp.DialConfig(broker.URL, amqp.Config{Dial: amqp.DefaultDial(5 * time.Second)})
	if err != nil {
		log.Fatal("RabbitMQ connection failed, check the connection and credentials")
	}
	if err := conn.Close(); err != nil {
		log.Fatal("RabbitMQ close failed")
	}
	log.Print("RabbitMQ connected")
}
