// Command checkdeps tests authenticated connections without sending notifications.
package main

import (
	"context"
	"log"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	amqp "github.com/rabbitmq/amqp091-go"

	"notification-service/internal/config"
)

func main() {
	cfg, err := config.Load()
	if err != nil {
		log.Fatal(err)
	}
	if cfg.DatabaseURL == "" || cfg.RabbitMQURL == "" {
		log.Fatal("set DATABASE_URL and RABBITMQ_URL")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	pool, err := pgxpool.New(ctx, cfg.DatabaseURL)
	if err != nil {
		log.Fatal("invalid DATABASE_URL")
	}
	err = pool.Ping(ctx)
	pool.Close()
	if err != nil {
		log.Fatal("PostgreSQL ping failed, check the connection and credentials")
	}
	log.Print("PostgreSQL connected")

	conn, err := amqp.DialConfig(cfg.RabbitMQURL, amqp.Config{Dial: amqp.DefaultDial(5 * time.Second)})
	if err != nil {
		log.Fatal("RabbitMQ connection failed, check the connection and credentials")
	}
	if err := conn.Close(); err != nil {
		log.Fatal("RabbitMQ close failed")
	}
	log.Print("RabbitMQ connected")
}
