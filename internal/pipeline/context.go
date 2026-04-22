// internal/pipeline/context.go
package pipeline

import (
	"net/http"

	"github.com/deivi/gateway/internal/store"
)

// RequestContext is the envelope that travels through the entire pipeline.
// Middlewares read from it, write to it, and can abort it.
//
// Rule: only proxyMiddleware writes to the HTTP response under normal flow.
// Every other middleware that writes a response MUST set Aborted = true.
type RequestContext struct {
	// Originals — never mutate
	Request *http.Request
	Writer  http.ResponseWriter

	// Set by routeMatchMiddleware
	Route *store.Route

	// Set by authMiddleware
	UserID string
	Scopes []string

	// UpstreamHeaders is a mutable clone of the request headers.
	// filterMiddleware adds/removes headers here before the proxy sends them.
	UpstreamHeaders http.Header

	// Aborted signals the chain to stop. Set this before writing an error response.
	Aborted bool

	// Logging fields — populated as the pipeline progresses
	RequestID  string
	StatusCode int        // set by proxy after upstream responds
	LatencyMs  int64      // set by the logging middleware
}

func newContext(w http.ResponseWriter, r *http.Request) *RequestContext {
	wrapped := wrapResponseWriter(w)
	return &RequestContext{
		Request:         r,
		Writer:          wrapped,
		UpstreamHeaders: r.Header.Clone(),
	}
}

// internal/pipeline/context.go
func NewTestContext(w http.ResponseWriter, r *http.Request) *RequestContext {
    return newContext(w, r)
}