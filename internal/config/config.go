package config

import (
	"errors"
	"os"
	"strings"

	"github.com/joho/godotenv"
)

type Config struct {
	HTTPAddr string
	JWT      JWT
}

type JWT struct {
	Secret   []byte
	Issuer   string
	Audience string
}

func loadEnv() error {
	if err := godotenv.Load(); err != nil && !errors.Is(err, os.ErrNotExist) {
		return errors.New("could not load .env, check its syntax and permissions")
	}
	return nil
}

func Load() (Config, error) {
	if err := loadEnv(); err != nil {
		return Config{}, err
	}

	cfg := Config{
		HTTPAddr: os.Getenv("HTTP_ADDR"),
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
