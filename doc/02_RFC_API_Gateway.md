REQUEST FOR COMMENTS
RFC-001: API Gateway
Architecture
Pipeline Pattern, Multi-Auth, Redis Caching, CORS, Health Polling, and Canary
Routing
| Version | 2.0.0          | Author | Platform Engineering |
| ------- | -------------- | ------ | -------------------- |
| Date    | April 21, 2026 | Status | Final                |
API Gateway v2.0.0 — Confidential Page 1

Table of Contents
1. Abstract
2. Motivation
3. Detailed Design
4. Alternative Approaches Considered
5. Drawbacks
6. Rationale & Trade-offs
7. Unresolved Questions
8. Implementation Plan
API Gateway v2.0.0 — Confidential Page 2

1. Abstract
This RFC proposes the design and implementation of a dynamic API gateway for the platform's microservices
infrastructure. The gateway is built in Go using a middleware pipeline pattern, a PostgreSQL-backed route
registry, Redis-based rate limiting and API key caching, a per-service circuit breaker, CORS support, a
background health poller, weighted canary routing, and an extensible AuthProvider interface supporting JWT
and API Key authentication. Routes are discovered automatically from OpenAPI 3.x specifications at service
registration time.
2. Motivation
The platform transition to microservices introduces cross-cutting concerns:
(cid:127) Authentication and authorization enforcement (JWT for users, API Keys for M2M)
(cid:127) Rate limiting and abuse prevention coordinated across gateway instances
(cid:127) Request routing with support for canary deployments and weighted traffic shifting
(cid:127) CORS headers for browser-based SPA clients
(cid:127) Proactive health monitoring — detecting dead services before requests fail
(cid:127) End-to-end request tracing via X-Request-Id correlation
(cid:127) Observability — structured logging and Prometheus metrics for every request
(cid:127) Resilience — circuit breaking and retry logic per service
3. Detailed Design
3.1 Middleware Pipeline
Every request on port 8080 flows through an ordered chain of middlewares. The chain is defined once in
main.go and never changes at runtime:
chain := pipeline.NewChain(
pipeline.CORS(corsConfig), // preflight + origin check
pipeline.Logging(log, m), // request_id + timer
pipeline.RouteMatch(table), // weighted in-memory lookup
pipeline.RateLimit(rdb), // Redis sliding window
pipeline.Auth(providers), // dispatch by auth_type
pipeline.Filters(), // header transforms
pipeline.Proxy(cbRegistry, m), // upstream + retry + circuit break
API Gateway v2.0.0 — Confidential Page 3

)
3.2 Auth Provider System
The Auth middleware dispatches to a registered AuthProvider based on the route's auth_type. Unknown types
fail closed with 401. New providers require only a new struct and one line in main.go:
type AuthProvider interface {
Validate(r *http.Request, route *store.Route) (*Identity, error)
}
providers := map[store.AuthType]AuthProvider{
"jwt": &JWTProvider{Secret: []byte(cfg.JWTSecret)},
"apikey": &APIKeyProvider{DB: pool, Redis: rdb},
// Future: JWKSProvider, OAuth2Provider, MTLSProvider
}
3.3 API Key Redis Cache
API key validation involves a PostgreSQL lookup — expensive at scale. The APIKeyProvider caches the
resolved identity in Redis with a 60-second TTL. Cache invalidation on revocation is immediate via Redis DEL:
// Validation flow
hash := SHA256(rawKey)
cacheKey := 'apikey:' + hash
cached := redis.Get(cacheKey)
if cached != nil {
return cached.Identity // ~0.3ms
}
// Cache miss
identity := postgres.Query('SELECT ... WHERE key_hash = ?', hash) // ~2ms
redis.Set(cacheKey, identity, 60s)
return identity
// On revocation
postgres.Exec('UPDATE api_keys SET is_active=false WHERE id=?', id)
redis.Del(cacheKey) // immediate invalidation
API Gateway v2.0.0 — Confidential Page 4

3.4 CORS Middleware
The CORS middleware runs first — before route matching — so OPTIONS preflight requests are handled
without needing a matching route. Origins are validated against the CORS_ORIGINS allowlist. Preflights return
204 immediately; other requests get CORS headers injected and proceed through the pipeline:
// Preflight (OPTIONS)
if origin not in allowedOrigins -> 403
Set Access-Control-Allow-Origin, Methods, Headers, Max-Age
Return 204 No Content // chain stops here
// Normal request with Origin header
if origin not in allowedOrigins -> 403
Set Access-Control-Allow-Origin, Credentials, Vary
next() // continue pipeline normally
3.5 Health Poller
A background goroutine queries all active services every 30 seconds and makes a GET request to each
service's health_path. On failure, the service is deactivated and the route table is rebuilt. The poller stops
cleanly when the gateway's context is cancelled:
func (p *HealthPoller) loop(ctx context.Context) {
ticker := time.NewTicker(p.interval) // default 30s
for {
select {
case <-ctx.Done(): return // graceful stop on SIGTERM
case <-ticker.C:
for each active service:
GET {upstream_url}/health
if fail: SET is_active=false, rebuild route table
}
}
}
3.6 Weighted Canary Routing
When multiple routes match the same path (e.g. v1 and v2 of the same service), weighted random selection
chooses the upstream. The weight column in the routes table is the control plane — changing it triggers a route
table rebuild:
API Gateway v2.0.0 — Confidential Page 5

func weightedSelect(candidates []*Route) *Route {
total := sum(r.Weight for r in candidates)
n := random(0, total)
for each candidate:
n -= candidate.Weight
if n < 0: return candidate
return candidates[last]
}
// Canary example: 90% v1, 10% v2
// UPDATE routes SET weight=90 WHERE upstream_url='http://svc-v1:3001';
// UPDATE routes SET weight=10 WHERE upstream_url='http://svc-v2:3002';
3.7 Database Schema
TABLE services -- name, upstream_url, is_active, cb_*, api_version
TABLE routes -- path_pattern, auth_type, rate_limit_rpm, timeout_ms, weight
TABLE api_keys -- key_hash (SHA-256), name, scopes, is_active, last_used_at
API Gateway v2.0.0 — Confidential Page 6

4. Alternative Approaches Considered
4.1 Global timeout vs per-route timeout
The initial implementation used a single global http.Client with a 30s timeout. This was replaced with a shared
Transport (connection pool) and per-request Client using the route's timeout_ms value. This allows critical
routes (payments) to have strict timeouts while bulk export routes can have longer ones.
4.2 In-process health check vs external probe
Health checking could be delegated to an external system (Kubernetes liveness probes, Consul health checks).
The in-process poller was chosen because it directly controls the gateway's route table — an external system
would need a callback or API to deactivate services, adding complexity.
4.3 bcrypt vs SHA-256 for API keys
bcrypt was considered for API key hashing. It was rejected because API keys have 256 bits of entropy —
orders of magnitude more than a human password. bcrypt's slow hashing (designed to resist brute force on
low-entropy secrets) would add ~100ms of latency to every cache-miss API key request. SHA-256 is
instantaneous and appropriate for high-entropy secrets.
4.4 Spring Cloud Gateway / Envoy
Spring Cloud Gateway was rejected for JVM overhead (512MB+ RAM, 3-5s cold start) and team expertise
mismatch. Envoy was rejected for operational complexity (xDS control plane) and lack of native OpenAPI
auto-discovery. Both lack the canary routing and CORS features needed without significant custom plugin
development.
5. Drawbacks
(cid:127) The gateway is a new codebase the team owns. Bugs in auth or CORS middleware have platform-wide
impact.
(cid:127) The health poller deactivates services on the first failure — a transient network blip causes a deactivation. A
consecutive-failure threshold would reduce false positives.
(cid:127) Canary weight changes require a PostgreSQL update + route table reload. A dedicated admin endpoint for
weight adjustment would be more ergonomic.
(cid:127) Redis cache for API keys has a 60-second propagation delay for revocations (we mitigate this with
immediate DEL on revoke, but a restart without Redis would re-cache from DB).
(cid:127) Route matching is O(n) over the route slice — needs a radix tree for very large route tables (10,000+ routes).
API Gateway v2.0.0 — Confidential Page 7

6. Rationale & Trade-offs
The CORS middleware runs first in the pipeline — before route matching — deliberately. If it ran after route
matching, OPTIONS preflight requests would get 404 for routes that exist (since OPTIONS is not in the
AllowedMethods list). Preflights must be intercepted before route resolution.
The health poller runs at 30-second intervals rather than shorter intervals to avoid generating excessive load on
upstream services. Each poll is a single GET request per service. At 100 services, that is 100 requests per 30
seconds — negligible.
Canary routing uses weighted random selection rather than round-robin because round-robin requires shared
state across goroutines (an atomic counter). Weighted random using time.Now().UnixNano() is stateless and
lock-free — each goroutine makes an independent selection.
7. Unresolved Questions
Q1. Should the health poller use consecutive-failure counting before deactivating (e.g. 3 failures in a row)?
Q2. Should canary weight changes trigger an automatic route table reload, or require a manual
re-registration?
Q3. Should the Redis API key cache TTL be configurable per key or globally?
Q4. Should CORS origins be configurable per route (from the OpenAPI spec) or only globally (env var)?
Q5. Should the gateway support multiple upstream instances per service for load balancing?
8. Implementation Plan
Phase Name Scope
Phase Core PostgreSQL, Redis, in-memory route table, pipeline chain
1
Phase Auth & Rate Limiting JWT, Redis rate limiter, scope enforcement
2
Phase Resilience Circuit breaker, retry with backoff
3
Phase OpenAPI Registration API, spec fetcher, route derivation
4
Phase Observability Structured logging, Prometheus metrics
5
API Gateway v2.0.0 — Confidential Page 8

Phase Operations Dockerfile, docker-compose, graceful shutdown
6
Phase Multi-Auth AuthProvider interface, API Key provider, key management
7
Phase Production Level 1 X-Request-Id, per-route timeout, health poller
8
Phase Production Level 2 Redis API key cache, CORS, canary routing
9
Phase Hardening Load testing, documentation, ADRs
10
API Gateway v2.0.0 — Confidential Page 9
