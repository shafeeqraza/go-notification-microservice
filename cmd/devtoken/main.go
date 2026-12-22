// Command devtoken emulates the development issuer. It never serves HTTP.
package main

import (
	"errors"
	"fmt"
	"log"
	"os"
	"regexp"
	"time"

	"github.com/golang-jwt/jwt/v5"
)

func main() {
	if os.Getenv("APP_ENV") != "development" {
		log.Fatal("devtoken requires APP_ENV=development")
	}
	token, err := issue(os.Args[1:], time.Now())
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println(token)
}

func issue(args []string, now time.Time) (string, error) {
	if len(args) < 1 || len(args) > 3 || (args[0] != "service" && args[0] != "user") {
		return "", errors.New("usage: devtoken service|user [id [audience]]")
	}
	id, scope := "user-123", "notifications:read notifications:update"
	if args[0] == "service" {
		id, scope = "okr-service", "notifications:send"
	}
	if len(args) > 1 {
		id = args[1]
	}
	if !regexp.MustCompile(`^[A-Za-z0-9._@-]+$`).MatchString(id) {
		return "", errors.New("invalid caller ID")
	}
	aud := os.Getenv("JWT_AUDIENCE")
	if len(args) > 2 {
		aud = args[2]
	}
	issuer, kid := os.Getenv("JWT_ISSUER"), os.Getenv("JWT_KEY_ID")
	if issuer != "pmf-auth-dev" || kid == "" || aud == "" {
		return "", errors.New("check development issuer, key ID and audience")
	}
	keyBytes, err := os.ReadFile(".devkeys/jwt/auth-private.pem")
	if err != nil {
		return "", errors.New("missing development key, run devkeys")
	}
	key, err := jwt.ParseRSAPrivateKeyFromPEM(keyBytes)
	if err != nil || key.N.BitLen() != 3072 {
		return "", errors.New("invalid development key")
	}
	t := jwt.NewWithClaims(jwt.SigningMethodRS256, jwt.MapClaims{
		"iss": issuer, "aud": aud, "sub": args[0] + ":" + id, "scope": scope,
		"iat": now.Unix(), "exp": now.Add(15 * time.Minute).Unix(),
	})
	t.Header["kid"] = kid
	return t.SignedString(key)
}
