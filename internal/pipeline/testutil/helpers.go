// internal/pipeline/testutil/helpers.go
package testutil

import (
	"bytes"
	"net/http/httptest"

	"github.com/deivi/gateway/internal/pipeline"
	"github.com/deivi/gateway/internal/store"
)

func NewContext(method, path string) (*pipeline.RequestContext, *httptest.ResponseRecorder) {
	req := httptest.NewRequest(method, path, nil)
	rec := httptest.NewRecorder()
	ctx := pipeline.NewTestContext(rec, req)
	return ctx, rec
}

func NewContextWithBody(method, path string, body []byte) (*pipeline.RequestContext, *httptest.ResponseRecorder) {
	req := httptest.NewRequest(method, path, bytes.NewReader(body))
	rec := httptest.NewRecorder()
	ctx := pipeline.NewTestContext(rec, req)
	return ctx, rec
}

func RouteWith(opts ...func(*store.Route)) *store.Route {
	r := &store.Route{
		ID:                "test-route-id",
		ServiceID:         "test-service-id",
		ServiceName:       "test-service",
		PathPattern:       "/api/v1/test",
		UpstreamURL:       "http://localhost:9999",
		AllowedMethods:    []string{},
		StripPrefix:       true,
		Auth:              store.AuthConfig{Type: store.AuthNone},
		RateLimitRPM:      0,
		TimeoutMs:         5000,
		RetryCount:        0,
		CBMaxFailures:     5,
		CBCooldownSeconds: 30,
		Weight:            100,
	}
	for _, opt := range opts {
		opt(r)
	}
	return r
}

func WithAuth(authType store.AuthType, scopes ...string) func(*store.Route) {
	return func(r *store.Route) {
		r.Auth = store.AuthConfig{Type: authType, Scopes: scopes}
	}
}

func WithRateLimit(rpm int) func(*store.Route) {
	return func(r *store.Route) { r.RateLimitRPM = rpm }
}

func WithPath(pattern string) func(*store.Route) {
	return func(r *store.Route) { r.PathPattern = pattern }
}

func WithMethods(methods ...string) func(*store.Route) {
	return func(r *store.Route) { r.AllowedMethods = methods }
}