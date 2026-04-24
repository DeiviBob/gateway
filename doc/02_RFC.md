# RFC-001: API Gateway Architecture
**Version:** 4.0.0 | **Date:** April 2026 | **Status:** Final

---

## 1. Abstract

This RFC documents the complete design of the API gateway. The gateway is built in Go using a middleware pipeline, PostgreSQL route registry with goose migrations, Redis for rate limiting and API key caching, per-service circuit breaking, CORS, a background health poller with consecutive-failure threshold, weighted canary routing, round-robin load balancing across multiple upstream instances, WebSocket proxying, an extensible AuthProvider interface (JWT + API Key), static token admin authentication, request body size limiting, and air hot reload.

---

## 2. Motivation

The platform transition to microservices introduces cross-cutting concerns that each service would handle independently without a gateway:

- Authentication per route (JWT for users, API Keys for M2M)
- Admin API security — unauthenticated endpoints are a critical attack surface
- Schema versioning — `CREATE TABLE IF NOT EXISTS` cannot handle production changes
- Memory protection — unbounded request bodies exhaust gateway memory
- Load balancing across multiple service instances
- WebSocket proxying for real-time services
- Rate limiting coordinated across gateway instances via Redis
- CORS headers for browser SPA clients
- Proactive health monitoring with false-positive protection
- Zero-risk deployments via weighted canary routing
- End-to-end request tracing via X-Request-Id

---

## 3. Detailed Design

### 3.1 Complete Middleware Pipeline

```go
chain := pipeline.NewChain(
    pipeline.CORS(corsConfig),          // preflight + origin check
    pipeline.SizeLimit(maxBodyBytes),   // reject oversized bodies early
    pipeline.Logging(log, m),           // request_id + timer
    pipeline.RouteMatch(table),         // weighted in-memory lookup
    pipeline.RateLimit(rdb),            // Redis sliding window
    pipeline.Auth(providers),           // dispatch by auth_type
    pipeline.Filters(),                 // header transforms
    pipeline.Proxy(cbRegistry, m),      // upstream + retry + circuit break
)
```

### 3.2 Admin API Authentication

```go
adminRouter.Use(admin.TokenAuth(cfg.AdminToken))

// TokenAuth middleware
func TokenAuth(token string) func(http.Handler) http.Handler {
    return func(next http.Handler) http.Handler {
        return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
            if r.URL.Path == "/healthz" { next.ServeHTTP(w, r); return }
            parts := strings.SplitN(r.Header.Get("Authorization"), " ", 2)
            if len(parts) != 2 || parts[1] != token {
                http.Error(w, "unauthorized", 401); return
            }
            next.ServeHTTP(w, r)
        })
    }
}
```

### 3.3 Auth Provider System

```go
type AuthProvider interface {
    Validate(r *http.Request, route *store.Route) (*Identity, error)
}

providers := map[store.AuthType]AuthProvider{
    "jwt":    &JWTProvider{Secret: []byte(cfg.JWTSecret)},
    "apikey": &APIKeyProvider{DB: pool, Redis: rdb},
    // Future: JWKSProvider, OAuth2Provider, MTLSProvider
}
```

### 3.4 API Key Redis Cache

```
Validation flow:
  hash := SHA256(rawKey)
  cached := redis.Get("apikey:" + hash)   → hit: ~0.3ms
  if miss:
    identity := postgres.Query(hash)       → ~2ms
    redis.Set(key, identity, 60s)

On revocation:
  postgres.Exec("UPDATE ... SET is_active=false")
  redis.Del("apikey:" + hash)              → immediate effect
```

### 3.5 Multiple Upstream Instances

```go
// Round-robin using nanoseconds — stateless, lock-free
func (r *Route) NextUpstream() string {
    if len(r.UpstreamURLs) <= 1 {
        return r.UpstreamURL
    }
    idx := int(time.Now().UnixNano()) % len(r.UpstreamURLs)
    if idx < 0 { idx = -idx }
    return r.UpstreamURLs[idx]
}
```

### 3.6 WebSocket Proxying

WebSocket requests are detected via the `Upgrade: websocket` header. Instead of the normal HTTP proxy flow, the gateway hijacks both the client TCP connection and dials the upstream directly, then creates a bidirectional copy tunnel:

```
Client → [TCP hijack] ← Gateway → [TCP dial] → Upstream
                       ← bidirectional io.Copy →
```

### 3.7 Consecutive-Failure Health Poller

```go
type HealthPoller struct {
    mu         sync.Mutex
    failCounts map[string]int  // service_id → consecutive failures
}

// On failure:
p.failCounts[id]++
if p.failCounts[id] >= threshold {
    deactivate(id)
    p.failCounts[id] = 0
}

// On success:
p.failCounts[id] = 0  // immediate reset
```

### 3.8 Weighted Canary Routing

```go
func weightedSelect(candidates []*Route) *Route {
    total := sum(r.Weight for r in candidates)
    n := int(time.Now().UnixNano()) % total
    for _, r := range candidates {
        n -= r.Weight
        if n < 0 { return r }
    }
    return candidates[last]
}
// Weight=0 → never selected (safe rollback without deregistration)
```

### 3.9 Database Schema

```sql
-- Migration 001: initial schema
services  (id, name, upstream_url, is_active, cb_*, health_path, api_version)
routes    (id, service_id FK, path_pattern, auth_type, weight, timeout_ms, upstream_url, ...)
api_keys  (id, key_hash SHA256, service_id FK, scopes, is_active, last_used_at)

-- Migration 002: health poller threshold
services.health_fail_threshold INTEGER DEFAULT 3

-- Migration 003: multiple upstreams
routes.upstream_urls TEXT[] DEFAULT '{}'
```

---

## 4. Alternatives Considered

| Decision | Chosen | Rejected | Reason |
|----------|--------|----------|--------|
| Language | Go | Java/Spring, TypeScript | Performance, single binary, goroutines |
| Architecture | Pipeline | Hexagonal | Gateway has no rich domain model |
| Registry | PostgreSQL | etcd, Consul | Already in platform stack, ACID |
| Auth admin | Static token | mTLS | 30min vs 2-3h; sufficient when port is network-restricted |
| Migrations | goose | golang-migrate | Embed support, idempotent |
| API key hash | SHA-256 | bcrypt | 256-bit entropy keys don't need slow hashing |
| Size limit | Two-layer | Server-only | Content-Length check for fast path, MaxBytesReader for correctness |
| Health deactivation | Consecutive threshold | Immediate | Prevents false-positives from transient blips |
| Round-robin | Stateless (UnixNano) | Atomic counter | Lock-free, no shared state |
| WebSocket | TCP hijack | httputil.ReverseProxy | Direct tunnel, no buffering |
| Gateway framework | Build own | Kong, Nginx, Envoy | Full control, OpenAPI auto-discovery requirement |

---

## 5. Drawbacks

- Static admin token is shared — all operators use the same credential. No per-user audit trail.
- Consecutive-failure threshold means a dead service takes up to `threshold × interval` seconds to deactivate (default 90s).
- Round-robin via `time.Now().UnixNano()` is not perfectly uniform at very low request rates.
- WebSocket load balancing not supported — a WebSocket connection goes to one upstream for its lifetime.
- In-memory route table lost on restart — must reload from PostgreSQL at startup.
- Redis cache for API keys has a 60-second TTL — immediate DEL on revocation mitigates this.

---

## 6. Unresolved Questions

1. Should the admin token use `crypto/subtle.ConstantTimeCompare` to prevent timing attacks?
2. Should the health poller use exponential backoff between checks during failure?
3. Should `MAX_BODY_BYTES` be configurable per route via `x-gateway-max-body`?
4. Should mTLS for the admin port be implemented in the Kubernetes phase?
5. Should WebSocket connections use the same upstream for their full lifetime or support mid-connection failover?

---

## 7. Implementation Phases

| Phase | Scope |
|-------|-------|
| 1-5 | Core pipeline, auth, rate limiting, circuit breaker, OpenAPI, observability |
| 6-7 | API Key auth + Redis cache, multi-auth extensibility |
| 8-9 | CORS, health poller, X-Request-Id, canary routing |
| 10-11 | Goose migrations, admin auth, size limit, hot reload |
| 12 | Multiple upstreams, WebSocket, rate limit + weight PATCH endpoints |
| 13 | Tests, alert rules, Git, documentation |
