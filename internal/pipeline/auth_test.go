// internal/pipeline/auth_test.go
package pipeline_test

import (
	"net/http"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/stretchr/testify/assert"
	"github.com/deivi/gateway/internal/pipeline"
	"github.com/deivi/gateway/internal/pipeline/testutil"
	"github.com/deivi/gateway/internal/store"
)

var testSecret = []byte("test-secret-key-for-unit-tests")

func makeToken(subject string, scopes []string, exp time.Duration) string {
	claims := jwt.MapClaims{
		"sub":    subject,
		"scopes": scopes,
		"exp":    time.Now().Add(exp).Unix(),
	}
	token, _ := jwt.NewWithClaims(jwt.SigningMethodHS256, claims).
		SignedString(testSecret)
	return token
}

func buildAuthMiddleware() pipeline.Middleware {
	providers := map[store.AuthType]pipeline.AuthProvider{
		store.AuthJWT: &pipeline.JWTProvider{Secret: testSecret},
	}
	return pipeline.Auth(providers)
}

func TestAuth_PassesThroughWhenAuthNone(t *testing.T) {
	mw := buildAuthMiddleware()
	ctx, rec := testutil.NewContext("GET", "/public")
	ctx.Route = testutil.RouteWith(testutil.WithAuth(store.AuthNone))

	nextCalled := false
	mw(ctx, func() { nextCalled = true })

	assert.True(t, nextCalled)
	assert.Equal(t, http.StatusOK, rec.Code)
	assert.False(t, ctx.Aborted)
}

func TestAuth_ValidJWT_SetsUserID(t *testing.T) {
	mw := buildAuthMiddleware()
	ctx, _ := testutil.NewContext("GET", "/protected")
	ctx.Route = testutil.RouteWith(testutil.WithAuth(store.AuthJWT))
	ctx.Request.Header.Set("Authorization",
		"Bearer "+makeToken("user-42", []string{"read:orders"}, time.Hour))

	mw(ctx, func() {})

	assert.Equal(t, "user-42", ctx.UserID)
	assert.False(t, ctx.Aborted)
}

func TestAuth_MissingToken_Returns401(t *testing.T) {
	mw := buildAuthMiddleware()
	ctx, rec := testutil.NewContext("GET", "/protected")
	ctx.Route = testutil.RouteWith(testutil.WithAuth(store.AuthJWT))

	mw(ctx, func() {})

	assert.Equal(t, http.StatusUnauthorized, rec.Code)
	assert.True(t, ctx.Aborted)
}

func TestAuth_ExpiredToken_Returns401(t *testing.T) {
	mw := buildAuthMiddleware()
	ctx, rec := testutil.NewContext("GET", "/protected")
	ctx.Route = testutil.RouteWith(testutil.WithAuth(store.AuthJWT))
	ctx.Request.Header.Set("Authorization",
		"Bearer "+makeToken("user-42", []string{"read:orders"}, -time.Hour))

	mw(ctx, func() {})

	assert.Equal(t, http.StatusUnauthorized, rec.Code)
	assert.True(t, ctx.Aborted)
}

func TestAuth_InsufficientScopes_Returns403(t *testing.T) {
	mw := buildAuthMiddleware()
	ctx, rec := testutil.NewContext("GET", "/protected")
	ctx.Route = testutil.RouteWith(
		testutil.WithAuth(store.AuthJWT, "write:orders"), // requires write
	)
	ctx.Request.Header.Set("Authorization",
		"Bearer "+makeToken("user-42", []string{"read:orders"}, time.Hour)) // has read only

	mw(ctx, func() {})

	assert.Equal(t, http.StatusForbidden, rec.Code)
	assert.True(t, ctx.Aborted)
}

func TestAuth_UnknownAuthType_Returns401(t *testing.T) {
	providers := map[store.AuthType]pipeline.AuthProvider{
		store.AuthJWT: &pipeline.JWTProvider{Secret: testSecret},
	}
	mw := pipeline.Auth(providers)
	ctx, rec := testutil.NewContext("GET", "/protected")
	ctx.Route = testutil.RouteWith(
		testutil.WithAuth(store.AuthType("oauth2")), // not registered
	)

	mw(ctx, func() {})

	assert.Equal(t, http.StatusUnauthorized, rec.Code)
	assert.True(t, ctx.Aborted)
}