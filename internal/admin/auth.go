// internal/admin/auth.go
package admin

import (
	"net/http"
	"strings"
)

// TokenAuth protects the admin router with a static bearer token.
// Every request to the admin port must include:
//   Authorization: Bearer <ADMIN_TOKEN>
//
// Requests without a valid token are rejected with 401 before
// reaching any handler — the token check runs at the HTTP layer,
// before any business logic executes.
func TokenAuth(token string) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			// /healthz is exempt — monitoring systems check it without auth
			if r.URL.Path == "/healthz" {
				next.ServeHTTP(w, r)
				return
			}

			raw := r.Header.Get("Authorization")
			if raw == "" {
				http.Error(w, "unauthorized: missing Authorization header",
					http.StatusUnauthorized)
				return
			}

			parts := strings.SplitN(raw, " ", 2)
			if len(parts) != 2 || !strings.EqualFold(parts[0], "bearer") {
				http.Error(w, "unauthorized: expected 'Bearer <token>'",
					http.StatusUnauthorized)
				return
			}

			if parts[1] != token {
				http.Error(w, "unauthorized: invalid token",
					http.StatusUnauthorized)
				return
			}

			next.ServeHTTP(w, r)
		})
	}
}