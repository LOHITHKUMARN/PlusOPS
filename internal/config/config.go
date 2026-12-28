package config

import (
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/joho/godotenv"
)

const (
	defaultDevAccessSecret  = "pulseops_dev_access_secret_key_change_in_production_32chars"
	defaultDevRefreshSecret = "pulseops_dev_refresh_secret_key_change_in_production_32chars"
)

// Config holds all application configuration loaded from environment variables.
type Config struct {
	AppEnv              string
	AppPort             string
	AppURL              string
	WebURL              string
	DatabaseURL         string
	RedisAddr           string
	RedisPassword       string
	PrometheusURL       string
	JWTAccessSecret     string
	JWTRefreshSecret    string
	JWTAccessTTL        time.Duration
	JWTRefreshTTL       time.Duration
	CORSAllowedOrigins  []string
	TrustedProxies      []string
	MaxRequestBodyBytes int64
	CookieSecure        bool
	CookieDomain        string
	AuthRateLimitMax       int
	AuthRateLimitWindow    time.Duration
	AgentRateLimitMax      int
	MetricsScrapeToken     string
	TelemetryRetentionDays int
	HostStaleAfterSec      int
	HostOfflineAfterSec    int
}

// Load reads environment variables (and optional .env file) into a validated Config.
func Load() (*Config, error) {
	_ = godotenv.Load()

	env := getEnv("APP_ENV", "development")
	accessTTLMin := getEnvInt("JWT_ACCESS_TTL_MINUTES", 15)
	refreshTTLHours := getEnvInt("JWT_REFRESH_TTL_HOURS", 168)
	rateMax := getEnvInt("AUTH_RATE_LIMIT_MAX", 15)
	rateWindowSec := getEnvInt("AUTH_RATE_LIMIT_WINDOW_SECONDS", 60)
	maxBody := getEnvInt64("MAX_REQUEST_BODY_BYTES", 1048576) // 1 MiB

	cookieSecure := env == "production"
	if raw := strings.TrimSpace(os.Getenv("COOKIE_SECURE")); raw != "" {
		if parsed, err := strconv.ParseBool(raw); err == nil {
			cookieSecure = parsed
		}
	}

	cfg := &Config{
		AppEnv:              env,
		AppPort:             getEnv("APP_PORT", "8080"),
		AppURL:              getEnv("APP_URL", "http://localhost:8080"),
		WebURL:              getEnv("WEB_URL", "http://localhost:5173"),
		DatabaseURL:         getEnv("DATABASE_URL", "postgres://pulseops:pulseops_dev_password@localhost:5433/pulseops?sslmode=disable"),
		RedisAddr:           getEnv("REDIS_ADDR", "localhost:6379"),
		RedisPassword:       getEnv("REDIS_PASSWORD", ""),
		PrometheusURL:       getEnv("PROMETHEUS_URL", "http://localhost:9090"),
		JWTAccessSecret:     getEnv("JWT_ACCESS_SECRET", defaultDevAccessSecret),
		JWTRefreshSecret:    getEnv("JWT_REFRESH_SECRET", defaultDevRefreshSecret),
		JWTAccessTTL:        time.Duration(accessTTLMin) * time.Minute,
		JWTRefreshTTL:       time.Duration(refreshTTLHours) * time.Hour,
		CORSAllowedOrigins:  splitCSV(getEnv("CORS_ALLOWED_ORIGINS", "http://localhost:5173,http://localhost:3000")),
		TrustedProxies:      splitCSV(getEnv("TRUSTED_PROXIES", "127.0.0.1,::1")),
		MaxRequestBodyBytes: maxBody,
		CookieSecure:        cookieSecure,
		CookieDomain:        strings.TrimSpace(os.Getenv("COOKIE_DOMAIN")),
		AuthRateLimitMax:       rateMax,
		AuthRateLimitWindow:    time.Duration(rateWindowSec) * time.Second,
		AgentRateLimitMax:      getEnvInt("AGENT_RATE_LIMIT_MAX", 120),
		MetricsScrapeToken:     strings.TrimSpace(os.Getenv("METRICS_SCRAPE_TOKEN")),
		TelemetryRetentionDays: getEnvInt("TELEMETRY_RETENTION_DAYS", 30),
		HostStaleAfterSec:      getEnvInt("HOST_STALE_AFTER_SEC", 45),
		HostOfflineAfterSec:    getEnvInt("HOST_OFFLINE_AFTER_SEC", 120),
	}

	if len(cfg.JWTAccessSecret) < 32 {
		return nil, fmt.Errorf("JWT_ACCESS_SECRET must be at least 32 characters")
	}
	if len(cfg.JWTRefreshSecret) < 32 {
		return nil, fmt.Errorf("JWT_REFRESH_SECRET must be at least 32 characters")
	}
	if cfg.JWTAccessSecret == cfg.JWTRefreshSecret {
		return nil, fmt.Errorf("JWT_ACCESS_SECRET and JWT_REFRESH_SECRET must be distinct")
	}
	if cfg.AppEnv == "production" {
		if cfg.JWTAccessSecret == defaultDevAccessSecret || cfg.JWTRefreshSecret == defaultDevRefreshSecret {
			return nil, fmt.Errorf("default development JWT secrets cannot be used in production")
		}
	}

	return cfg, nil
}

func getEnv(key, fallback string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return fallback
}

func getEnvInt(key string, fallback int) int {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		if parsed, err := strconv.Atoi(v); err == nil && parsed > 0 {
			return parsed
		}
	}
	return fallback
}

func getEnvInt64(key string, fallback int64) int64 {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		if parsed, err := strconv.ParseInt(v, 10, 64); err == nil && parsed > 0 {
			return parsed
		}
	}
	return fallback
}

func splitCSV(raw string) []string {
	parts := strings.Split(raw, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if trimmed := strings.TrimSpace(p); trimmed != "" {
			out = append(out, trimmed)
		}
	}
	return out
}
