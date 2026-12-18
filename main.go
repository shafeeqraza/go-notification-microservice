package main

import (
	"log"
	"net/http"
	"os"
	"time"

	"notification-service/internal/config"
	"notification-service/internal/health"
	httpapi "notification-service/internal/transport/http"
)

func main() {
	cfg, err := config.Load()
	if err != nil {
		log.Fatal(err)
	}

	server := http.Server{
		Addr:              cfg.HTTPAddr,
		Handler:           httpapi.NewRouter(cfg.JWT, health.New(os.Getenv("DATABASE_URL"), os.Getenv("RABBITMQ_URL"))),
		ReadHeaderTimeout: 5 * time.Second,
		IdleTimeout:       60 * time.Second,
	}
	log.Printf("Notification API listening on %s", server.Addr)
	log.Fatal(server.ListenAndServe())
}
