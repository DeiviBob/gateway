// internal/config/config.go
package config

import (
	"log"
	"os"
	"strconv"
	"strings"

	"github.com/joho/godotenv"
)

type Config struct {
	Port        string
	PostgresDSN string
	RedisAddr   string
	RedisPass   string
	JWTSecret   string
	CORSOrigins  []string
	AdminToken   string 
	MaxBodyBytes   int64
}

// Load reads .env first, then environment variables.
// Environment variables always win over .env — safe for production.
func Load() *Config {
	// Ignore error: .env is optional in production (real env vars are set there)
	_ = godotenv.Load()

	originsRaw := getEnv("CORS_ORIGINS", "*")
	var origins []string
	for _, o := range strings.Split(originsRaw, ",") {
		if trimmed := strings.TrimSpace(o); trimmed != "" {
			origins = append(origins, trimmed)
		}
	}

	maxBody := int64(10 << 20) // 10MB default
    if v := os.Getenv("MAX_BODY_BYTES"); v != "" {
        if n, err := strconv.ParseInt(v, 10, 64); err == nil {
            maxBody = n
        }
    }

	cfg := &Config{
		Port:        getEnv("PORT", "8080"),
		PostgresDSN: mustGetEnv("POSTGRES_DSN"),
		RedisAddr:   getEnv("REDIS_ADDR", "localhost:6379"),
		RedisPass:   getEnv("REDIS_PASS", ""),
		JWTSecret:   mustGetEnv("JWT_SECRET"),
		CORSOrigins: origins,
        AdminToken:  mustGetEnv("ADMIN_TOKEN"),
		MaxBodyBytes: maxBody,
	}

	return cfg
}

func getEnv(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

func mustGetEnv(key string) string {
	v := os.Getenv(key)
	if v == "" {
		log.Fatalf("required environment variable %q is not set", key)
	}
	return v
}
