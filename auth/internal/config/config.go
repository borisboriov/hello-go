// Package config читает настройки Auth из окружения.
package config

import (
	"errors"
	"fmt"
	"net"
	"net/url"
	"os"
	"time"
)

// MinSecretLength — минимальная длина ключа HS256 в байтах.
const MinSecretLength = 32

// Secret читает JWT_SECRET. Значение по умолчанию намеренно отсутствует.
func Secret() ([]byte, error) {
	secret := os.Getenv("JWT_SECRET")
	if len(secret) < MinSecretLength {
		return nil, fmt.Errorf("JWT_SECRET must be at least %d bytes", MinSecretLength)
	}
	return []byte(secret), nil
}

// Duration читает положительную длительность в формате time.ParseDuration.
func Duration(key string, fallback time.Duration) (time.Duration, error) {
	value := os.Getenv(key)
	if value == "" {
		return fallback, nil
	}
	d, err := time.ParseDuration(value)
	if err != nil || d <= 0 {
		return 0, errors.New("invalid " + key)
	}
	return d, nil
}

func env(key, fallback string) string {
	if value := os.Getenv(key); value != "" {
		return value
	}
	return fallback
}

// DSN возвращает DATABASE_URL или собирает строку из DB_*.
func DSN() string {
	if value := os.Getenv("DATABASE_URL"); value != "" {
		return value
	}
	u := url.URL{
		Scheme: "postgres",
		User:   url.UserPassword(env("DB_USER", "postgres"), env("DB_PASS", "postgres")),
		Host:   net.JoinHostPort(env("DB_HOST", "localhost"), env("DB_PORT", "5432")),
		Path:   "/" + env("DB_NAME", "cashapp"),
	}
	q := u.Query()
	q.Set("sslmode", "disable")
	u.RawQuery = q.Encode()
	return u.String()
}
