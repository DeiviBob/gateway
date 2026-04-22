// internal/logger/logger.go
package logger

import (
	"log/slog"
	"os"
)

// New creates a JSON logger writing to stdout.
// JSON format is what log aggregators (Datadog, ELK, CloudWatch) expect.
// In development you can switch to slog.NewTextHandler for readable output.
func New() *slog.Logger {
	return slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{
		Level: slog.LevelInfo,
	}))
}