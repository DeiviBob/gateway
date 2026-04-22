// internal/pipeline/logging.go
package pipeline

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"log/slog"
	"strconv"
	"time"

	"github.com/deivi/gateway/internal/metrics"
)

func Logging(log *slog.Logger, m *metrics.Metrics) Middleware {
	return func(ctx *RequestContext, next func()) {
		start := time.Now()
		ctx.RequestID = generateRequestID()
		ctx.Request.Header.Set("X-Request-ID", ctx.RequestID)

		next()

		status := 200
		if rw, ok := ctx.Writer.(*responseWriter); ok {
			status = rw.status
		}
		ctx.StatusCode = status
		ctx.LatencyMs = time.Since(start).Milliseconds()

		// ── Logging ───────────────────────────────────────────────
		attrs := []any{
			slog.String("request_id", ctx.RequestID),
			slog.String("method", ctx.Request.Method),
			slog.String("path", ctx.Request.URL.Path),
			slog.Int64("latency_ms", ctx.LatencyMs),
			slog.Int("status", ctx.StatusCode),
		}
		if ctx.Route != nil {
			attrs = append(attrs,
				slog.String("service", ctx.Route.ServiceName),
				slog.String("upstream", ctx.Route.UpstreamURL),
			)
		}
		if ctx.UserID != "" {
			attrs = append(attrs, slog.String("user_id", ctx.UserID))
		}
		switch {
		case ctx.StatusCode >= 500:
			log.Error("request", attrs...)
		case ctx.StatusCode >= 400:
			log.Warn("request", attrs...)
		default:
			log.Info("request", attrs...)
		}

		// ── Metrics ───────────────────────────────────────────────
		serviceName := "unknown"
		if ctx.Route != nil {
			serviceName = ctx.Route.ServiceName
		}

		statusStr := strconv.Itoa(ctx.StatusCode)

		m.RequestsTotal.WithLabelValues(
			serviceName,
			ctx.Request.Method,
			statusStr,
		).Inc()

		m.RequestDuration.WithLabelValues(
			serviceName,
			ctx.Request.Method,
		).Observe(float64(ctx.LatencyMs))

		// Count upstream errors separately for alerting
		if ctx.StatusCode >= 500 {
			reason := "5xx"
			if ctx.StatusCode == 502 {
				reason = "bad_gateway"
			} else if ctx.StatusCode == 503 {
				reason = "circuit_open"
			} else if ctx.StatusCode == 504 {
				reason = "timeout"
			}
			m.UpstreamErrors.WithLabelValues(serviceName, reason).Inc()
		}
	}
}

func generateRequestID() string {
	b := make([]byte, 4)
	rand.Read(b)
	return hex.EncodeToString(b)
}

// keep this unexported helper here to avoid a separate file
var _ = fmt.Sprintf // suppress unused import if needed