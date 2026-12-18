package main

import (
	"log"
	"net/http"
	"time"

	"notification-service/internal/config"
	httpapi "notification-service/internal/transport/http"
)

func main() {
	cfg, err := config.Load()
	if err != nil {
		log.Fatal(err)
	}

	server := http.Server{
		Addr:              cfg.HTTPAddr,
		Handler:           httpapi.NewRouter(cfg.JWT),
		ReadHeaderTimeout: 5 * time.Second,
		IdleTimeout:       60 * time.Second,
	}
	log.Printf("Notification API listening on %s", server.Addr)
	log.Fatal(server.ListenAndServe())
}
