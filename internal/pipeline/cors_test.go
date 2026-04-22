// internal/pipeline/cors_test.go
package pipeline_test

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/deivi/gateway/internal/pipeline"
	"github.com/deivi/gateway/internal/pipeline/testutil"
)

func corsMiddleware(origins ...string) pipeline.Middleware {
	return pipeline.CORS(pipeline.CORSConfig{
		AllowedOrigins: origins,
	})
}

func TestCORS_AllowsValidOrigin(t *testing.T) {
	mw := corsMiddleware("https://app.company.com")
	ctx, rec := testutil.NewContext("GET", "/api/v1/users")
	ctx.Request.Header.Set("Origin", "https://app.company.com")

	nextCalled := false
	mw(ctx, func() { nextCalled = true })

	assert.True(t, nextCalled)
	assert.Equal(t, "https://app.company.com",
		rec.Header().Get("Access-Control-Allow-Origin"))
}

func TestCORS_RejectsInvalidOrigin(t *testing.T) {
	mw := corsMiddleware("https://app.company.com")
	ctx, rec := testutil.NewContext("GET", "/api/v1/users")
	ctx.Request.Header.Set("Origin", "https://malicious.com")

	mw(ctx, func() {})

	assert.Equal(t, http.StatusForbidden, rec.Code)
	assert.True(t, ctx.Aborted)
}

func TestCORS_HandlesPreflightWithout404(t *testing.T) {
	mw := corsMiddleware("https://app.company.com")
	ctx, rec := testutil.NewContext("OPTIONS", "/api/v1/users")
	ctx.Request.Header.Set("Origin", "https://app.company.com")
	ctx.Request.Header.Set("Access-Control-Request-Method", "POST")

	nextCalled := false
	mw(ctx, func() { nextCalled = true })

	assert.False(t, nextCalled, "preflight should not continue pipeline")
	assert.Equal(t, http.StatusNoContent, rec.Code)
}

func TestCORS_PassesThroughWhenNoOrigin(t *testing.T) {
	mw := corsMiddleware("https://app.company.com")
	ctx, _ := testutil.NewContext("GET", "/api/v1/users")
	// No Origin header — not a CORS request

	nextCalled := false
	mw(ctx, func() { nextCalled = true })

	assert.True(t, nextCalled, "non-CORS request should pass through")
}

func TestCORS_WildcardAllowsAnyOrigin(t *testing.T) {
	mw := corsMiddleware("*")
	ctx, _ := testutil.NewContext("GET", "/api/v1/users")
	ctx.Request.Header.Set("Origin", "https://any-origin.com")

	nextCalled := false
	mw(ctx, func() { nextCalled = true })

	assert.True(t, nextCalled)
}