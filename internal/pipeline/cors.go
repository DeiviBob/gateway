// internal/pipeline/cors.go
package pipeline

import (
	"fmt"
	"net/http"
	"strings"
)

// CORSConfig holds the CORS policy for the gateway.
// In production, AllowedOrigins should be an explicit list — never "*" for
// authenticated endpoints.
type CORSConfig struct {
	AllowedOrigins []string // ["https://app.company.com", "https://admin.company.com"]
	AllowedHeaders []string // added to the default set
	MaxAge         int      // preflight cache in seconds (default 3600)
}

var defaultAllowedHeaders = []string{
	"Authorization", "Content-Type", "X-API-Key",
	"X-Request-Id", "Accept", "Origin",
}

// CORS handles preflight OPTIONS requests and injects CORS headers on all responses.
// Must run before RouteMatch so OPTIONS requests don't get 404'd.
func CORS(cfg CORSConfig) Middleware {
	if cfg.MaxAge == 0 {
		cfg.MaxAge = 3600
	}
	allHeaders := append(defaultAllowedHeaders, cfg.AllowedHeaders...)
	headersValue := strings.Join(allHeaders, ", ")

	return func(ctx *RequestContext, next func()) {
		origin := ctx.Request.Header.Get("Origin")
		if origin == "" {
			// Not a CORS request — pass through
			next()
			return
		}

		// Check if origin is allowed
		if !isAllowedOrigin(origin, cfg.AllowedOrigins) {
			http.Error(ctx.Writer, "origin not allowed", http.StatusForbidden)
			ctx.Aborted = true
			return
		}

		// Set CORS headers on every response
		ctx.Writer.Header().Set("Access-Control-Allow-Origin", origin)
		ctx.Writer.Header().Set("Access-Control-Allow-Credentials", "true")
		ctx.Writer.Header().Set("Access-Control-Allow-Headers", headersValue)
		ctx.Writer.Header().Set("Access-Control-Allow-Methods",
			"GET, POST, PUT, PATCH, DELETE, OPTIONS")
		ctx.Writer.Header().Set("Vary", "Origin")

		// Preflight — respond immediately without hitting the upstream
		if ctx.Request.Method == http.MethodOptions {
			ctx.Writer.Header().Set("Access-Control-Max-Age",
				fmt.Sprintf("%d", cfg.MaxAge))
			ctx.Writer.WriteHeader(http.StatusNoContent)
			ctx.Aborted = true
			return
		}

		next()
	}
}

func isAllowedOrigin(origin string, allowed []string) bool {
	for _, a := range allowed {
		if a == "*" || a == origin {
			return true
		}
	}
	return false
}