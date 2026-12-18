package config

import (
	"errors"
	"os"
	"strings"

	"github.com/joho/godotenv"
)

type Config struct {
	HTTPAddr    string
	JWT         JWT
	DatabaseURL string
	RabbitMQURL string
}

type JWT struct {
	Secret   []byte
	Issuer   string
	Audience string
}

func Load() (Config, error) {
	if err := godotenv.Load(); err != nil && !errors.Is(err, os.ErrNotExist) {
		return Config{}, errors.New("could not load .env, check its syntax and permissions")
	}

	cfg := Config{
		HTTPAddr:    os.Getenv("HTTP_ADDR"),
		DatabaseURL: os.Getenv("DATABASE_URL"),
		RabbitMQURL: os.Getenv("RABBITMQ_URL"),
		JWT: JWT{
			Secret:   []byte(os.Getenv("JWT_SECRET")),
			Issuer:   strings.TrimSpace(os.Getenv("JWT_ISSUER")),
			Audience: strings.TrimSpace(os.Getenv("JWT_AUDIENCE")),
		},
	}
	if cfg.HTTPAddr == "" {
		cfg.HTTPAddr = ":8001"
	}
	if len(strings.TrimSpace(string(cfg.JWT.Secret))) < 32 {
		return Config{}, errors.New("set JWT_SECRET to at least 32 random bytes")
	}
	if cfg.JWT.Issuer == "" || cfg.JWT.Audience == "" {
		return Config{}, errors.New("set JWT_ISSUER and JWT_AUDIENCE")
	}
	return cfg, nil
}
