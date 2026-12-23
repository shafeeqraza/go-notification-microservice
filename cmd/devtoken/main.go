package main

import (
	"fmt"
	"log"
	"notification-service/internal/devtools/devtoken"
	"os"
	"time"
)

func main() {
	if os.Getenv("APP_ENV") != "development" {
		log.Fatal("devtoken requires APP_ENV=development")
	}
	token, err := devtoken.Issue(os.Args[1:], time.Now())
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println(token)
}
