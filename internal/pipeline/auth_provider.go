// internal/pipeline/auth_provider.go
package pipeline

import (
    "net/http"
    "github.com/deivi/gateway/internal/store"
)

// Identity is the result of successful authentication.
// Every provider returns this — the rest of the pipeline
// doesn't care which provider produced it.
type Identity struct {
    UserID string
    Scopes []string
}

// AuthProvider validates a request and returns the caller's identity.
// Each auth type has exactly one provider implementation.
type AuthProvider interface {
    Validate(r *http.Request, route *store.Route) (*Identity, error)
}