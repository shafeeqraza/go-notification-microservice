// Command devtoken signs a short-lived test token using the local development key.
package main

import (
	"fmt"
	"log"
	"os"
	"time"

	"github.com/golang-jwt/jwt/v5"

	"notification-service/internal/auth"
	"notification-service/internal/config"
)

func main() {
	if len(os.Args) != 2 || (os.Args[1] != auth.User && os.Args[1] != auth.Service) {
		log.Fatal("usage: go run ./cmd/devtoken [service|user]")
	}
	cfg, err := config.Load()
	if err != nil {
		log.Fatal(err)
	}
	if !cfg.Development {
		log.Fatal("devtoken requires APP_ENV=development")
	}
	subject := "user-123"
	if os.Args[1] == auth.Service {
		subject = "okr-service"
	}
	claims := auth.Claims{
		TokenUse: os.Args[1],
		RegisteredClaims: jwt.RegisteredClaims{
			Issuer:    cfg.JWT.Issuer,
			Audience:  jwt.ClaimStrings{cfg.JWT.Audience},
			Subject:   subject,
			ExpiresAt: jwt.NewNumericDate(time.Now().Add(15 * time.Minute)),
		},
	}
	token, err := jwt.NewWithClaims(jwt.SigningMethodHS256, claims).SignedString(cfg.JWT.Secret)
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println(token)
}
