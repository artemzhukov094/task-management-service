package config

import (
	"errors"
	"os"
	"time"
)

type Config struct {
	HTTPAddr        string
	MySQLDSN        string
	RedisAddr       string
	RedisPassword   string
	JWTSecret       string
	JWTTTL          time.Duration
	ShutdownTimeout time.Duration
	MockEmailURL    string
	BreakerTimeout  time.Duration
}

func Load() (Config, error) {
	jwtTTL, err := duration("JWT_TTL", 24*time.Hour)
	if err != nil {
		return Config{}, err
	}
	shutdownTimeout, err := duration("SHUTDOWN_TIMEOUT", 10*time.Second)
	if err != nil {
		return Config{}, err
	}
	breakerTimeout, err := duration("BREAKER_TIMEOUT", 30*time.Second)
	if err != nil {
		return Config{}, err
	}
	c := Config{
		HTTPAddr:        env("HTTP_ADDR", ":8080"),
		MySQLDSN:        env("MYSQL_DSN", "task:task@tcp(localhost:3306)/taskdb?parseTime=true&multiStatements=true"),
		RedisAddr:       env("REDIS_ADDR", "localhost:6379"),
		RedisPassword:   os.Getenv("REDIS_PASSWORD"),
		JWTSecret:       os.Getenv("JWT_SECRET"),
		JWTTTL:          jwtTTL,
		ShutdownTimeout: shutdownTimeout,
		MockEmailURL:    env("MOCK_EMAIL_URL", "http://localhost:8081/send"),
		BreakerTimeout:  breakerTimeout,
	}
	if len(c.JWTSecret) < 16 {
		return Config{}, errors.New("JWT_SECRET must contain at least 16 characters")
	}
	return c, nil
}

func env(key, fallback string) string {
	if value := os.Getenv(key); value != "" {
		return value
	}
	return fallback
}

func duration(key string, fallback time.Duration) (time.Duration, error) {
	value := os.Getenv(key)
	if value == "" {
		return fallback, nil
	}
	parsed, err := time.ParseDuration(value)
	if err != nil || parsed <= 0 {
		return 0, errors.New(key + " must be a positive duration")
	}
	return parsed, nil
}
