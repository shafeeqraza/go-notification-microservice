package main

import (
	"log"
	"notification-service/internal/devtools/devkeys"
	"os"
)

func main() {
	if os.Getenv("APP_ENV") != "development" {
		log.Fatal("devkeys requires APP_ENV=development")
	}
	names := os.Args[1:]
	if len(names) == 1 && names[0] == "--mailbox-only" {
		if err := devkeys.Mailbox(".devkeys"); err != nil {
			log.Fatal(err)
		}
		return
	}
	if len(names) == 0 {
		names = []string{"notification-service"}
	}
	if err := devkeys.Generate(".devkeys", names); err != nil {
		log.Fatal(err)
	}
}
