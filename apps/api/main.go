package main

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/redis/go-redis/v9"

	"github.com/pulseops/pulseops/internal/config"
	"github.com/pulseops/pulseops/internal/db"
	"github.com/pulseops/pulseops/internal/hosts"
	"github.com/pulseops/pulseops/internal/logger"
	"github.com/pulseops/pulseops/internal/server"
)

func main() {
	cfg, err := config.Load()
	if err != nil {
		slog.Error("failed to load configuration", "error", err)
		os.Exit(1)
	}

	log := logger.New(cfg.AppEnv)

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	pool, err := db.Connect(ctx, cfg.DatabaseURL)
	if err != nil {
		log.Error("failed to connect to PostgreSQL", "error", err)
		os.Exit(1)
	}
	defer pool.Close()

	if err := db.Migrate(pool); err != nil {
		log.Error("failed to run database migrations", "error", err)
		os.Exit(1)
	}
	log.Info("database connected and migrations applied")

	redisClient := redis.NewClient(&redis.Options{
		Addr:     cfg.RedisAddr,
		Password: cfg.RedisPassword,
	})
	defer redisClient.Close()

	if err := redisClient.Ping(ctx).Err(); err != nil {
		log.Warn("redis ping failed at startup; rate limiting will fail open until redis is reachable", "error", err)
	} else {
		log.Info("redis connected")
	}

	router, err := server.NewRouter(cfg, pool, redisClient, log)
	if err != nil {
		log.Error("failed to initialize router", "error", err)
		os.Exit(1)
	}

	srv := &http.Server{
		Addr:              ":" + cfg.AppPort,
		Handler:           router,
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       15 * time.Second,
		WriteTimeout:      15 * time.Second,
		IdleTimeout:       60 * time.Second,
	}

	go func() {
		log.Info("starting PulseOps API server", "port", cfg.AppPort, "url", cfg.AppURL)
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Error("server error", "error", err)
			os.Exit(1)
		}
	}()

	// Periodic telemetry retention cleanup
	retentionStop := make(chan struct{})
	go func() {
		ticker := time.NewTicker(6 * time.Hour)
		defer ticker.Stop()
		for {
			select {
			case <-retentionStop:
				return
			case <-ticker.C:
				cleanCtx, cleanCancel := context.WithTimeout(context.Background(), 30*time.Second)
				deleted, err := hosts.CleanupExpiredTelemetry(cleanCtx, pool, cfg.TelemetryRetentionDays)
				cleanCancel()
				if err != nil {
					log.Error("telemetry retention cleanup failed", "error", err)
				} else if deleted > 0 {
					log.Info("telemetry retention cleanup completed", "deleted_samples", deleted)
				}
			}
		}
	}()

	quit := make(chan os.Signal, 1)
	signal.Notify(quit, syscall.SIGINT, syscall.SIGTERM)
	<-quit
	close(retentionStop)

	log.Info("shutting down PulseOps API server")
	shutdownCtx, shutdownCancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer shutdownCancel()
	if err := srv.Shutdown(shutdownCtx); err != nil {
		log.Error("forced shutdown", "error", err)
	}
}
