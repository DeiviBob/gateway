ARCHITECTURE DECISION RECORD
ADR Collection: API Gateway
All Key Architectural Decisions Through v2.0
| Version | 2.0.0          | Author | Platform Engineering |
| ------- | -------------- | ------ | -------------------- |
| Date    | April 21, 2026 | Status | Final                |
API Gateway v2.0.0 — Confidential Page 1

Table of Contents
ADR-001: Go as the implementation language
ADR-002: Middleware pipeline over hexagonal architecture
ADR-003: PostgreSQL as the route registry backing store
ADR-004: In-memory route table with Redis for rate limits
ADR-005: Per-service circuit breaker with configurable thresholds
ADR-006: OpenAPI auto-discovery for route registration
ADR-007: Separate proxy and admin server ports
ADR-008: Multi-stage Docker build with scratch base image
ADR-009: Structured logging with slog over third-party libraries
ADR-010: Prometheus metrics over push-based telemetry
ADR-011: AuthProvider interface for multi-auth support
ADR-012: SHA-256 hashing for API key storage
ADR-013: Redis caching for API key validation
ADR-014: CORS middleware position — first in pipeline
ADR-015: In-process health poller over external probe
ADR-016: Weighted random selection for canary routing
ADR-017: Shared Transport with per-request Client for timeouts
ADR-018: X-Request-Id propagation in response headers
API Gateway v2.0.0 — Confidential Page 2

ADR-001: Go as the implementation language
STATUS: ACCEPTED
Context
The gateway is performance-critical infrastructure handling every client request. Language choice affects
throughput, memory, cold start, and middleware ergonomics.
Decision
Go is selected. Standard library provides net/http, sync, and log/slog without external dependencies.
Goroutines make concurrent proxying trivial. Single binary enables scratch Docker image.
Positive Consequences
+ Zero runtime dependencies. Single binary deployment.
+ Goroutines handle C10K+ connections. sync.RWMutex for lock-free reads.
+ Cross-compilation to linux/amd64 from macOS/arm64 is trivial.
Negative Consequences / Trade-offs
- Less expressive type system than TypeScript for complex domain modeling.
- No built-in DI — manual wiring in main.go.
ADR-002: Middleware pipeline over hexagonal
architecture
STATUS: ACCEPTED
Context
The team considered hexagonal architecture for the gateway. Hexagonal protects rich domain models.
Decision
A middleware pipeline is used instead. The gateway has no rich domain model — its core logic is a sequence of
HTTP request transformations. Pipeline expresses this naturally. Hexagonal architecture is reserved for the
microservices the gateway routes to.
Positive Consequences
+ Code mirrors the request processing mental model directly.
+ Adding, removing, or reordering steps requires minimal changes.
API Gateway v2.0.0 — Confidential Page 3

+ Each middleware is a pure function — trivially testable.
Negative Consequences / Trade-offs
- Less formal separation of concerns — discipline required.
- No enforced interface boundaries on the hot path.
API Gateway v2.0.0 — Confidential Page 4

ADR-003: PostgreSQL as the route registry backing store
STATUS: ACCEPTED
Context
The route registry needs durability, consistency, and queryability.
Decision
PostgreSQL with two tables (services, routes) + ON DELETE CASCADE. A third table (api_keys) was added in
v1.1 for M2M authentication.
Positive Consequences
+ ACID transactions guarantee consistency during registration.
+ ON DELETE CASCADE simplifies deregistration.
+ Already operated by the platform team.
Negative Consequences / Trade-offs
- External dependency — gateway cannot start without PostgreSQL.
- Not suitable for millions of routes without further optimization.
ADR-004: In-memory route table with Redis for rate limits
STATUS: ACCEPTED
Context
Route resolution must be fast (every request). Rate limiting needs coordination across instances.
Decision
In-memory slice protected by sync.RWMutex. Rebuilt from PostgreSQL on registration. Rate limit counters in
Redis INCR with 1-minute TTL. Fail-open on Redis unavailability.
Positive Consequences
+ Route resolution ~0.01ms vs ~0.5ms PostgreSQL query.
+ Redis INCR atomic — correct coordination across multiple gateway instances.
+ Rebuild is atomic — no partial state visible during updates.
Negative Consequences / Trade-offs
- In-memory state lost on restart — must reload from PostgreSQL.
API Gateway v2.0.0 — Confidential Page 5

- Redis on hot path for rate-limited routes.
ADR-005: Per-service circuit breaker with configurable
thresholds
STATUS: ACCEPTED
Context
Without circuit breaking, a slow upstream degrades the entire gateway via timeout accumulation.
Decision
One CircuitBreaker per service in a CircuitBreakerRegistry. Thresholds from cb_max_failures and
cb_cooldown_seconds stored per service in PostgreSQL.
Positive Consequences
+ Service failures isolated — one dead service does not affect others.
+ Configurable thresholds: payments can be stricter than notifications.
+ Circuit state exposed as Prometheus gauge for alerting.
Negative Consequences / Trade-offs
- State is in-memory only — not shared across gateway instances.
- Threshold changes require re-registration.
ADR-006: OpenAPI auto-discovery for route registration
STATUS: ACCEPTED
Context
Routes could be registered manually or derived from OpenAPI specs. Manual registration duplicates
information.
Decision
Gateway fetches /openapi.json at registration and derives route config from x-gateway-* extension fields.
Manual registration via auto_discover: false remains available.
Positive Consequences
API Gateway v2.0.0 — Confidential Page 6

+ Zero manual route maintenance — routes sync with the service's actual API.
+ x-gateway-* keeps auth and rate limit config co-located with API definition.
+ OpenAPI is the single source of truth.
Negative Consequences / Trade-offs
- Service must expose /openapi.json.
- Spec errors block registration.
- Parsing is synchronous at registration time.
API Gateway v2.0.0 — Confidential Page 7

ADR-007: Separate proxy and admin server ports
STATUS: ACCEPTED
Context
Management operations could share the proxy port. Single port simplifies deployment but conflates public and
internal traffic.
Decision
Two http.Server instances: port 8080 (public) and port 9090 (internal admin). Admin port restricted at network
level.
Positive Consequences
+ Clear security boundary — admin API never accidentally exposed via CDN.
+ Different timeout configs — proxy needs long write timeouts; admin does not.
+ Admin firewalled independently.
Negative Consequences / Trade-offs
- Two ports to configure.
- Services need to know two addresses.
ADR-008: Multi-stage Docker build with scratch base
image
STATUS: ACCEPTED
Context
Image size affects pull time, registry storage, and attack surface.
Decision
Two-stage Dockerfile: builder (golang:1.26-alpine) compiles with CGO_ENABLED=0. Final stage copies binary
+ SSL certs into scratch.
Positive Consequences
+ ~15MB final image. No shell, no package manager, minimal attack surface.
+ Build dependencies never appear in the production image.
+ Statically linked binary — scratch base is sufficient.
API Gateway v2.0.0 — Confidential Page 8

Negative Consequences / Trade-offs
- No shell in scratch — cannot exec into container for debugging.
- Alpine builder needs git install step.
ADR-009: Structured logging with slog over third-party
libraries
STATUS: ACCEPTED
Context
Structured logging is essential for production observability. Options: zap, zerolog, logrus, slog.
Decision
log/slog from Go 1.21+ standard library. JSON output, structured fields, level-based filtering.
Positive Consequences
+ Zero external dependencies.
+ JSON output integrates with all major log aggregators.
+ request_id propagation correlates gateway and service logs.
Negative Consequences / Trade-offs
- No built-in log sampling.
- No built-in log rotation.
ADR-010: Prometheus metrics over push-based telemetry
STATUS: ACCEPTED
Context
The gateway needs operational metrics. Pull (Prometheus scrapes) vs push (gateway pushes).
Decision
prometheus/client_golang exposes metrics at GET /metrics on admin port. Custom registry
(prometheus.NewRegistry) for explicit control.
Positive Consequences
API Gateway v2.0.0 — Confidential Page 9

+ Pull model — gateway never needs to know where its metrics collector is.
+ Custom registry prevents accidental metric exposure.
+ Prometheus ecosystem (Grafana, Alertmanager) is mature.
Negative Consequences / Trade-offs
- Prometheus must reach the admin port.
- Short-lived jobs missed between scrapes (not applicable here).
API Gateway v2.0.0 — Confidential Page 10

ADR-011: AuthProvider interface for multi-auth support
STATUS: ACCEPTED
Context
The initial JWT-only implementation blocked support for API Keys and future providers. A switch statement was
considered but would require pipeline changes for every new type.
Decision
An AuthProvider interface with Validate(r, route) method. Auth middleware dispatches to the registered provider
for the route's auth_type. Unknown types fail closed with 401. JWT and API Key providers are fully
implemented.
Positive Consequences
+ Adding new auth types is purely additive — zero pipeline changes.
+ Fail-closed behavior prevents misconfiguration from bypassing auth.
+ Each provider independently testable.
+ providers map in main.go is the explicit, discoverable registry.
Negative Consequences / Trade-offs
- One PostgreSQL lookup per API key request on cache miss.
- All provider errors surface as 401 — fine-grained codes require more work.
ADR-012: SHA-256 hashing for API key storage
STATUS: ACCEPTED
Context
API keys must be stored securely. Options: raw (insecure), bcrypt, SHA-256.
Decision
SHA-256 used to hash API keys before storage. Raw keys never persisted. Shown once at creation time.
Positive Consequences
+ Database breach does not expose raw keys.
+ SHA-256 is fast — appropriate for high-entropy (256-bit) secrets.
+ O(1) lookup — hash the incoming key, single indexed query.
API Gateway v2.0.0 — Confidential Page 11

+ Consistent with Stripe, GitHub, and other industry practice.
Negative Consequences / Trade-offs
- Not appropriate for low-entropy secrets like passwords (use bcrypt for those).
- Lost keys cannot be recovered — create new, revoke old.
ADR-013: Redis caching for API key validation
STATUS: ACCEPTED
Context
Every API key request hit PostgreSQL. At scale (1000+ req/s with 10% API key traffic) this becomes 100 DB
queries/second for identical key lookups.
Decision
APIKeyProvider caches the resolved identity in Redis with 60-second TTL. Revocation immediately DELs the
cache key rather than waiting for TTL expiry.
Positive Consequences
+ 3.7x speedup measured: 5.6ms (DB) -> 1.5ms (Redis cache hit).
+ Revocation propagation is immediate (DEL on revoke, not TTL expiry).
+ Revoked keys are also cached (is_active=false) to prevent DB hammering.
Negative Consequences / Trade-offs
- 60-second window where a revoked key could still work IF the gateway restarts and the Redis DEL was not
received. Mitigated by immediate DEL on revocation.
- Redis is now on the hot path for API key routes.
ADR-014: CORS middleware position — first in pipeline
STATUS: ACCEPTED
Context
CORS middleware could run after route matching. But OPTIONS preflight requests do not match routes
(OPTIONS is not in AllowedMethods) and would get 404.
Decision
API Gateway v2.0.0 — Confidential Page 12

CORS middleware runs first — before route matching. Preflight OPTIONS requests return 204 immediately
without hitting route resolution. Other requests get CORS headers injected and continue through the pipeline
normally.
Positive Consequences
+ OPTIONS preflights handled correctly for all routes.
+ CORS enforcement runs before any auth — no auth bypass possible.
+ Clean separation: CORS is a cross-cutting concern, not a per-route concern.
Negative Consequences / Trade-offs
- All requests pay the CORS header check cost, even non-browser requests.
- CORS config is global (env var) — per-route CORS would need additional work.
API Gateway v2.0.0 — Confidential Page 13

ADR-015: In-process health poller over external probe
STATUS: ACCEPTED
Context
Health checking could be delegated to Kubernetes liveness probes, Consul, or an external monitoring system.
The gateway would need an API to receive deactivation signals.
Decision
A background goroutine in the gateway polls all active services every 30 seconds. On failure, it directly calls
reloadRouteTable — no external callback needed. The poller stops cleanly when the gateway's context is
cancelled via SIGTERM.
Positive Consequences
+ Direct control over route table — no external API needed for deactivation.
+ Goroutine lifecycle tied to gateway process — no orphaned pollers.
+ Simple to reason about — no distributed state or coordination.
Negative Consequences / Trade-offs
- Single point of failure — if the gateway is down, no health polling occurs.
- First-failure deactivation may be too aggressive for transient network issues.
- No consecutive-failure threshold — planned for future improvement.
ADR-016: Weighted random selection for canary routing
STATUS: ACCEPTED
Context
Canary routing requires distributing traffic proportionally between route versions. Options: round-robin (requires
shared atomic counter), consistent hashing (complex), weighted random (stateless).
Decision
weightedSelect() picks a route proportional to its Weight field using time.Now().UnixNano() % totalWeight as a
stateless random source. Weight=0 removes a version from rotation without deregistration.
Positive Consequences
+ Stateless — no shared counter across goroutines.
API Gateway v2.0.0 — Confidential Page 14

+ Lock-free — no mutex needed for the selection algorithm.
+ Weight=0 is a safe no-op rollback without losing route config.
+ Simple to control via a single SQL UPDATE.
Negative Consequences / Trade-offs
- time.Now().UnixNano() % total is not cryptographically random — distribution may not be perfectly uniform at
very low request rates.
- Weight changes take effect only after a route table reload (re-registration).
ADR-017: Shared Transport with per-request Client for
timeouts
STATUS: ACCEPTED
Context
The initial implementation used a single global http.Client with a 30s timeout. Per-route timeouts require
different timeout values per request. Creating a new http.Client per request would break connection pooling.
Decision
The Transport (connection pool) is shared globally. A new http.Client is created per request with the route's
timeout_ms value. The Client is a thin wrapper — creating it is cheap. The Transport manages the actual TCP
connections.
Positive Consequences
+ Per-route timeout correctly enforced from the routes table.
+ Connection pool (Transport) is still shared — no connection churn.
+ Payment routes can have 3s timeout; bulk export routes can have 30s.
Negative Consequences / Trade-offs
- A new http.Client struct is allocated per request — negligible GC pressure.
- timeout_ms=0 in the DB falls back to 5s default — operators must be aware.
ADR-018: X-Request-Id propagation in response headers
STATUS: ACCEPTED
API Gateway v2.0.0 — Confidential Page 15

Context
The gateway generated a request_id for logging but clients had no way to reference it when reporting errors.
Support teams could not correlate a client-reported error with a specific gateway log entry.
Decision
The X-Request-Id header is set on every response in the Proxy middleware, after the upstream response
headers are copied, so it overrides any X-Request-Id the upstream might set. The same value appears in the
gateway's structured log for that request.
Positive Consequences
+ Clients can include X-Request-Id in bug reports for instant log correlation.
+ End-to-end tracing: client error -> gateway log -> upstream log via the same ID.
+ Zero cost — single header write per response.
Negative Consequences / Trade-offs
- Upstream services that set their own X-Request-Id have it overwritten.
- The header name X-Request-Id is non-standard (no RFC) — some tools use X-Correlation-Id.
API Gateway v2.0.0 — Confidential Page 16
