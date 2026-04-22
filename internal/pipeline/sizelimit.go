// internal/pipeline/sizelimit.go
package pipeline

import (
	"net/http"
)

// SizeLimit rejects requests whose body exceeds maxBytes.
// Applied on the proxy server to prevent memory exhaustion from
// large upstream payloads.
//
// Common values:
//   1 << 20  =  1MB  — APIs with small JSON payloads
//   10 << 20 = 10MB  — APIs that accept file uploads
//   32 << 20 = 32MB  — APIs that accept larger files
func SizeLimit(maxBytes int64) Middleware {
	return func(ctx *RequestContext, next func()) {
		if ctx.Request.ContentLength > maxBytes {
			http.Error(ctx.Writer,
				"request body too large",
				http.StatusRequestEntityTooLarge)
			ctx.Aborted = true
			return
		}

		// Wrap the body — enforces the limit even if Content-Length is missing
		ctx.Request.Body = http.MaxBytesReader(
			ctx.Writer,
			ctx.Request.Body,
			maxBytes,
		)

		next()
	}
}