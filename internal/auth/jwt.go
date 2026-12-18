package auth

import (
	"errors"
	"strings"

	"github.com/golang-jwt/jwt/v5"

	"notification-service/internal/config"
)

const (
	Service = "service"
	User    = "user"
)

type Claims struct {
	jwt.RegisteredClaims
	TokenUse string `json:"token_use"`
}

func (c Claims) Validate() error {
	if strings.TrimSpace(c.Subject) == "" {
		return errors.New("missing JWT subject")
	}
	if c.TokenUse != Service && c.TokenUse != User {
		return errors.New("invalid token_use")
	}
	return nil
}

func Verify(raw string, cfg config.JWT) (*Claims, error) {
	claims := &Claims{}
	_, err := jwt.ParseWithClaims(raw, claims, func(*jwt.Token) (any, error) {
		return cfg.Secret, nil
	}, jwt.WithValidMethods([]string{jwt.SigningMethodHS256.Alg()}),
		jwt.WithIssuer(cfg.Issuer), jwt.WithAudience(cfg.Audience), jwt.WithExpirationRequired())
	if err != nil {
		return nil, err
	}
	return claims, nil
}
