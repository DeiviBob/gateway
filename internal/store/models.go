// internal/store/models.go
package store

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
	ID             string
	ServiceID      string
	ServiceName    string
	PathPattern    string
	UpstreamURL    string
	AllowedMethods []string
	StripPrefix    bool
	Auth           AuthConfig
	Filters        []FilterConfig
	RateLimitRPM   int
	TimeoutMs      int
	RetryCount     int
	CBMaxFailures     int
	CBCooldownSeconds int
	Weight            int
	APIVersion        string
	HealthFailThreshold int
}
