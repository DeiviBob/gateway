// internal/pipeline/chain.go
package pipeline

import "net/http"

// Middleware is a single step in the pipeline.
// Call next() to continue. Don't call next() to abort.
type Middleware func(ctx *RequestContext, next func())

// Chain is an ordered list of middlewares that implements http.Handler.
// This makes it plug directly into any Go HTTP server.
type Chain struct {
	mws []Middleware
}

func NewChain(mws ...Middleware) *Chain {
	return &Chain{mws: mws}
}

// ServeHTTP is called by the HTTP server for every incoming request.
func (c *Chain) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	ctx := newContext(w, r)
	c.run(ctx, 0)
}

func (c *Chain) run(ctx *RequestContext, i int) {
	if i >= len(c.mws) || ctx.Aborted {
		return
	}
	c.mws[i](ctx, func() {
		c.run(ctx, i+1)
	})
}