// internal/pipeline/chain_test.go
package pipeline_test

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/deivi/gateway/internal/pipeline"
	"github.com/deivi/gateway/internal/pipeline/testutil"
)

func TestChain_RunsMiddlewaresInOrder(t *testing.T) {
	order := []string{}

	first := func(ctx *pipeline.RequestContext, next func()) {
		order = append(order, "first")
		next()
		order = append(order, "first-after")
	}
	second := func(ctx *pipeline.RequestContext, next func()) {
		order = append(order, "second")
		next()
	}

	chain := pipeline.NewChain(first, second)
	ctx, _ := testutil.NewContext("GET", "/test")
	chain.ServeHTTP(ctx.Writer, ctx.Request)

	assert.Equal(t, []string{"first", "second", "first-after"}, order)
}

func TestChain_StopsWhenAborted(t *testing.T) {
	called := false

	aborter := func(ctx *pipeline.RequestContext, next func()) {
		ctx.Aborted = true
		http.Error(ctx.Writer, "aborted", http.StatusForbidden)
		// Does NOT call next()
	}
	shouldNotRun := func(ctx *pipeline.RequestContext, next func()) {
		called = true
		next()
	}

	chain := pipeline.NewChain(aborter, shouldNotRun)
	ctx, rec := testutil.NewContext("GET", "/test")
	chain.ServeHTTP(rec, ctx.Request)

	assert.False(t, called, "second middleware should not have run")
	assert.Equal(t, http.StatusForbidden, rec.Code)
}