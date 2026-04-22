// internal/pipeline/ratelimit.go
package pipeline

import (
	"context"
	"fmt"
	"net/http"
	"time"

	"github.com/redis/go-redis/v9"
)

// RateLimit uses a Redis counter with a 1-minute sliding window.
// Key format: "rl:{routeID}:{clientKey}"
// 
// Fail-open design: if Redis is unreachable, requests pass through.
// The gateway should not go down because Redis is slow.
func RateLimit(rdb *redis.Client) Middleware {
	return func(ctx *RequestContext, next func()) {
		// Route has no rate limit configured — skip entirely
		if ctx.Route.RateLimitRPM == 0 {
			next()
			return
		}

		key := fmt.Sprintf("rl:%s:%s", ctx.Route.ID, clientKey(ctx))
		bg := context.Background()

		count, err := rdb.Incr(bg, key).Result()
		if err != nil {
			// Redis failure: let the request through, log the error
			// (add your logger here)
			next()
			return
		}

		// Set TTL only on the first hit — avoids a race condition
		if count == 1 {
			rdb.Expire(bg, key, time.Minute)
		}

		if count > int64(ctx.Route.RateLimitRPM) {
			ctx.Writer.Header().Set("Retry-After", "60")
			http.Error(ctx.Writer, "rate limit exceeded", http.StatusTooManyRequests)
			ctx.Aborted = true
			return
		}

		next()
	}
}

// clientKey identifies who is making the request.
// Authenticated users are bucketed by user ID (fair per-user limits).
// Anonymous requests are bucketed by IP.
func clientKey(ctx *RequestContext) string {
	if ctx.UserID != "" {
		return "user:" + ctx.UserID
	}
	// RemoteAddr includes port — strip it for cleaner keys
	addr := ctx.Request.RemoteAddr
	if i := len(addr) - 1; i >= 0 {
		for i >= 0 && addr[i] != ':' {
			i--
		}
		if i > 0 {
			addr = addr[:i]
		}
	}
	return "ip:" + addr
}