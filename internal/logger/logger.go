package logger

import (
	"log/slog"
	"os"
)

// New creates a structured JSON slog.Logger for the given environment.
func New(env string) *slog.Logger {
	level := slog.LevelInfo
	if env == "development" {
		level = slog.LevelDebug
	}

	handler := slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{
		Level: level,
	})
	return slog.New(handler).With("service", "pulseops-api", "env", env)
}
