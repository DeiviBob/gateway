// internal/pipeline/auth.go
package pipeline

import (
    "fmt"
    "net/http"

    "github.com/deivi/gateway/internal/store"
)

// Auth dispatches to the correct AuthProvider based on the route's auth type.
// Unknown auth types are rejected with 401 — not 500, because it's a
// configuration issue, not a server error.
func Auth(providers map[store.AuthType]AuthProvider) Middleware {
    return func(ctx *RequestContext, next func()) {
        if ctx.Route.Auth.Type == store.AuthNone {
            next()
            return
        }

        provider, ok := providers[ctx.Route.Auth.Type]
        if !ok {
            // auth_type is set to something we don't support
            // Fail closed — unknown auth = denied
            http.Error(ctx.Writer,
                fmt.Sprintf("unsupported auth type: %q", ctx.Route.Auth.Type),
                http.StatusUnauthorized)
            ctx.Aborted = true
            return
        }

        identity, err := provider.Validate(ctx.Request, ctx.Route)
        if err != nil {
            status := http.StatusUnauthorized
            // Scope failure is 403, not 401
            if err.Error() == "insufficient scopes" {
                status = http.StatusForbidden
            }
            http.Error(ctx.Writer, "unauthorized: "+err.Error(), status)
            ctx.Aborted = true
            return
        }

        ctx.UserID = identity.UserID
        ctx.Scopes = identity.Scopes
        next()
    }
}