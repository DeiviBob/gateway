// internal/pipeline/routematch.go
package pipeline

import (
	"net/http"

	"github.com/deivi/gateway/internal/store"
)

// RouteMatch looks up the in-memory table and populates ctx.Route.
// If no route matches, it returns 404 immediately.
// This runs first — nothing else executes unless a route is found.
func RouteMatch(table *store.RouteTable) Middleware {
	return func(ctx *RequestContext, next func()) {
		route, ok := table.Match(ctx.Request.URL.Path, ctx.Request.Method)
		if !ok {
			http.Error(ctx.Writer, "route not found", http.StatusNotFound)
			ctx.Aborted = true
			return
		}
		ctx.Route = route
		next()
	}
}
