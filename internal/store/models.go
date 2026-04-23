// internal/store/models.go
package store

import "time"

// AuthType tells the auth middleware which strategy to use for a route.
type AuthType string

const (
	AuthNone   AuthType = "none"
	AuthJWT    AuthType = "jwt"
	AuthAPIKey AuthType = "apikey"
)

type AuthConfig struct {
	Type   AuthType
	Scopes []string // e.g. ["read:users", "write:orders"]
}

func (a AuthType) IsValid() bool {
    switch a {
    case AuthNone, AuthJWT, AuthAPIKey:
        return true
    }
    return false
}

// FilterConfig is a named transformation to apply to a request or response.
// Modeled after Spring Cloud Gateway's filter design.
type FilterConfig struct {
	Name string            // "AddRequestHeader", "StripPrefix", "CircuitBreaker"
	Args map[string]string // filter-specific arguments
}

// Route is the central type. One row in the routes table,
// loaded into memory at startup and on every registration.
type Route struct {
	ID                  string
	ServiceID           string
	ServiceName         string
	PathPattern         string
	UpstreamURL         string   // kept for backwards compat — first upstream
	UpstreamURLs        []string // all upstream instances
	AllowedMethods      []string
	StripPrefix         bool
	Auth                AuthConfig
	Filters             []FilterConfig
	RateLimitRPM        int
	TimeoutMs           int
	RetryCount          int
	CBMaxFailures       int
	CBCooldownSeconds   int
	Weight              int
	HealthFailThreshold int
	APIVersion        string
}

func (r *Route) NextUpstream() string {
	if len(r.UpstreamURLs) == 0 {
		return r.UpstreamURL
	}
	if len(r.UpstreamURLs) == 1 {
		return r.UpstreamURLs[0]
	}
	// Stateless round-robin using nanoseconds
	idx := int(time.Now().UnixNano()) % len(r.UpstreamURLs)
	if idx < 0 {
		idx = -idx
	}
	return r.UpstreamURLs[idx]
}