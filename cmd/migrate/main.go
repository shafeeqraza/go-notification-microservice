// Command migrate applies only the embedded notification migrations.
package main

import (
	"log"
	"os"

	"notification-service/internal/migrate"
)

func main() {
	log.SetFlags(0)
	if err := migrate.Run(os.Args[1:]); err != nil {
		log.Fatal(err)
	}
}
