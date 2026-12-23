package devtoken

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
		t.Run(tc.sub, func(t *testing.T) {
			raw, err := Issue(tc.args, now)
			if err != nil {
				t.Fatal(err)
			}
			claims := jwt.MapClaims{}
			token, err := jwt.ParseWithClaims(raw, claims, func(*jwt.Token) (any, error) { return &k.PublicKey, nil }, jwt.WithValidMethods([]string{"RS256"}), jwt.WithIssuer("pmf-auth-dev"), jwt.WithAudience(tc.aud))
			if err != nil || token.Header["kid"] != "test" || claims["sub"] != tc.sub || claims["scope"] != tc.scope || claims["iat"] != float64(now.Unix()) || claims["exp"] != float64(now.Unix()+900) {
				t.Fatal("invalid token")
			}
		})
	}
	if _, err := Issue([]string{"service", "user:123"}, now); err == nil {
		t.Fatal("malformed caller")
	}
}

func TestIssuerErrors(t *testing.T) {
	t.Chdir(t.TempDir())
	for _, tc := range []struct {
		name   string
		args   []string
		issuer string
	}{
		{"missing_arguments", nil, "pmf-auth-dev"}, {"unknown_kind", []string{"admin"}, "pmf-auth-dev"}, {"too_many_arguments", []string{"user", "a", "b", "c"}, "pmf-auth-dev"}, {"unexpected_issuer", []string{"user"}, "other"}, {"missing_key", []string{"user"}, "pmf-auth-dev"}} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("JWT_ISSUER", tc.issuer)
			t.Setenv("JWT_KEY_ID", "dev")
			t.Setenv("JWT_AUDIENCE", "api")
			if _, err := Issue(tc.args, time.Now()); err == nil {
				t.Fatal("expected issuance error")
			}
		})
	}
}
