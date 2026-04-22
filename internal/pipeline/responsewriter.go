// internal/pipeline/responsewriter.go
package pipeline

import "net/http"

// responseWriter wraps http.ResponseWriter to capture the status code.
// Go's standard ResponseWriter doesn't let you read the status back
// after WriteHeader is called — this wrapper solves that.
type responseWriter struct {
	http.ResponseWriter
	status int
}

func wrapResponseWriter(w http.ResponseWriter) *responseWriter {
	return &responseWriter{ResponseWriter: w, status: http.StatusOK}
}

func (rw *responseWriter) WriteHeader(code int) {
	rw.status = code
	rw.ResponseWriter.WriteHeader(code)
}