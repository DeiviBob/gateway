// internal/pipeline/sizelimit_test.go
package pipeline_test

import (
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/deivi/gateway/internal/pipeline"
	"github.com/deivi/gateway/internal/pipeline/testutil"
)

func TestSizeLimit_AllowsSmallBody(t *testing.T) {
	mw := pipeline.SizeLimit(100)
	ctx, rec := testutil.NewContextWithBody("POST", "/test", []byte("small body"))
	ctx.Route = testutil.RouteWith()

	nextCalled := false
	mw(ctx, func() { nextCalled = true })

	assert.True(t, nextCalled)
	assert.Equal(t, http.StatusOK, rec.Code)
}

func TestSizeLimit_RejectsLargeContentLength(t *testing.T) {
	mw := pipeline.SizeLimit(100)
	ctx, rec := testutil.NewContext("POST", "/test")
	ctx.Request.ContentLength = 200 // larger than limit
	ctx.Route = testutil.RouteWith()

	mw(ctx, func() {})

	assert.Equal(t, http.StatusRequestEntityTooLarge, rec.Code)
	assert.True(t, ctx.Aborted)
}

func TestSizeLimit_AllowsWhenContentLengthUnknown(t *testing.T) {
	mw := pipeline.SizeLimit(1024)
	body := strings.Repeat("x", 100) // under limit
	ctx, rec := testutil.NewContextWithBody("POST", "/test", []byte(body))
	ctx.Request.ContentLength = -1 // unknown
	ctx.Route = testutil.RouteWith()

	nextCalled := false
	mw(ctx, func() { nextCalled = true })

	assert.True(t, nextCalled)
	assert.Equal(t, http.StatusOK, rec.Code)
}