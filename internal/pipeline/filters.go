// internal/pipeline/filters.go
package pipeline

import "fmt"

// Filters runs the route's filter pipeline before the proxy sends the request.
// Filters transform headers, add metadata, strip prefixes, etc.
// New filter types are registered in the filterRegistry map below.
func Filters() Middleware {
	return func(ctx *RequestContext, next func()) {
		for _, f := range ctx.Route.Filters {
			fn, ok := filterRegistry[f.Name]
			if !ok {
				// Unknown filter — skip it, don't crash
				continue
			}
			fn(ctx, f.Args)
		}
		next()
	}
}

// filterFn is the signature for all filter implementations.
type filterFn func(ctx *RequestContext, args map[string]string)

// filterRegistry maps filter names to their implementations.
// Add new filters here — they're automatically available to all routes.
var filterRegistry = map[string]filterFn{
	"AddRequestHeader":    addRequestHeader,
	"RemoveRequestHeader": removeRequestHeader,
	"InjectUserHeaders":   injectUserHeaders,
}

// AddRequestHeader adds a static header to the upstream request.
// Args: { "name": "X-Tenant-ID", "value": "acme" }
func addRequestHeader(ctx *RequestContext, args map[string]string) {
	name, value := args["name"], args["value"]
	if name != "" {
		ctx.UpstreamHeaders.Set(name, value)
	}
}

// RemoveRequestHeader strips a header before forwarding upstream.
// Useful for stripping internal headers that clients shouldn't send.
// Args: { "name": "X-Internal-Secret" }
func removeRequestHeader(ctx *RequestContext, args map[string]string) {
	if name := args["name"]; name != "" {
		ctx.UpstreamHeaders.Del(name)
	}
}

// InjectUserHeaders adds X-User-ID and X-User-Scopes from the validated token.
// Downstream services trust these headers instead of re-validating JWT.
func injectUserHeaders(ctx *RequestContext, _ map[string]string) {
	if ctx.UserID != "" {
		ctx.UpstreamHeaders.Set("X-User-ID", ctx.UserID)
		ctx.UpstreamHeaders.Set("X-User-Scopes", fmt.Sprintf("%v", ctx.Scopes))
	}
}
