package main

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/pem"
	"github.com/golang-jwt/jwt/v5"
	"os"
	"testing"
	"time"
)

func TestIssuer(t *testing.T) {
	t.Chdir(t.TempDir())
	t.Setenv("JWT_ISSUER", "pmf-auth-dev")
	t.Setenv("JWT_AUDIENCE", "notification-service")
	t.Setenv("JWT_KEY_ID", "test")
	if err := os.MkdirAll(".devkeys/jwt", 0700); err != nil {
		t.Fatal(err)
	}
	k, err := rsa.GenerateKey(rand.Reader, 3072)
	if err != nil {
		t.Fatal(err)
	}
	der, err := x509.MarshalPKCS8PrivateKey(k)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(".devkeys/jwt/auth-private.pem", pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}), 0600); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	for _, tc := range []struct {
		args            []string
		sub, aud, scope string
	}{
		{[]string{"service"}, "service:okr-service", "notification-service", "notifications:send"},
		{[]string{"user", "u-42", "okr-service"}, "user:u-42", "okr-service", "notifications:read notifications:update"},
	} {
		raw, err := issue(tc.args, now)
		if err != nil {
			t.Fatal(err)
		}
		claims := jwt.MapClaims{}
		token, err := jwt.ParseWithClaims(raw, claims, func(*jwt.Token) (any, error) { return &k.PublicKey, nil }, jwt.WithValidMethods([]string{"RS256"}), jwt.WithIssuer("pmf-auth-dev"), jwt.WithAudience(tc.aud))
		if err != nil || token.Header["kid"] != "test" || claims["sub"] != tc.sub || claims["scope"] != tc.scope || claims["iat"] != float64(now.Unix()) || claims["exp"] != float64(now.Unix()+900) {
			t.Fatal("invalid token")
		}
	}
	if _, err := issue([]string{"service", "user:123"}, now); err == nil {
		t.Fatal("malformed caller")
	}
}
