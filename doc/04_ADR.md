# Architecture Decision Records — API Gateway
**Version:** 4.0.0 | **Date:** April 2026

---

## Index

| ADR | Title | Status |
|-----|-------|--------|
| ADR-001 | Go as the implementation language | Accepted |
| ADR-002 | Middleware pipeline over hexagonal architecture | Accepted |
| ADR-003 | PostgreSQL as the route registry backing store | Accepted |
| ADR-004 | In-memory route table with Redis for rate limits | Accepted |
| ADR-005 | Per-service circuit breaker with configurable thresholds | Accepted |
| ADR-006 | OpenAPI auto-discovery for route registration | Accepted |
| ADR-007 | Separate proxy and admin server ports | Accepted |
| ADR-008 | Multi-stage Docker build with scratch base image | Accepted |
| ADR-009 | Structured logging with slog over third-party libraries | Accepted |
| ADR-010 | Prometheus metrics over push-based telemetry | Accepted |
| ADR-011 | AuthProvider interface for multi-auth support | Accepted |
| ADR-012 | SHA-256 hashing for API key storage | Accepted |
| ADR-013 | Redis caching for API key validation | Accepted |
| ADR-014 | CORS middleware position — first in pipeline | Accepted |
| ADR-015 | In-process health poller over external probe | Accepted |
| ADR-016 | Weighted random selection for canary routing | Accepted |
| ADR-017 | Shared Transport with per-request Client for timeouts | Accepted |
| ADR-018 | X-Request-Id propagation in response headers | Accepted |
| ADR-019 | goose over golang-migrate for schema migrations | Accepted |
| ADR-020 | Static token over mTLS for admin API authentication | Accepted |
| ADR-021 | Two-layer request size limiting | Accepted |
| ADR-022 | Consecutive-failure threshold for health poller | Accepted |
| ADR-023 | air for hot reload in development | Accepted |
| ADR-024 | Stateless round-robin for multiple upstream instances | Accepted |
| ADR-025 | TCP hijacking for WebSocket proxying | Accepted |
| ADR-026 | Admin endpoints for weight and rate limit updates | Accepted |

---

## ADR-001: Go as the implementation language

**Status:** Accepted

**Context:** Performance-critical infrastructure handling every client request. Language choice affects throughput, memory footprint, cold start time, deployment complexity, and middleware pipeline ergonomics.

**Decision:** Go is selected. Standard library provides `net/http`, `sync`, and `log/slog` without external dependencies. Goroutines make concurrent proxying trivial. Single binary enables scratch Docker image under 20MB.

**Positive consequences:**
- Zero runtime dependencies. Single binary deployment
- Goroutines handle C10K+ concurrent connections
- `sync.RWMutex` enables lock-free concurrent route reads
- Cross-compilation to `linux/amd64` from macOS/arm64 is trivial

**Negative consequences:**
- Less expressive type system than TypeScript for complex domain modeling
- No built-in dependency injection — manual wiring in `main.go`
- Error handling verbosity compared to languages with Result types

---

## ADR-002: Middleware pipeline over hexagonal architecture

**Status:** Accepted

**Context:** The team considered hexagonal architecture (ports and adapters) for the gateway. Hexagonal protects rich domain models from infrastructure concerns.

**Decision:** A middleware pipeline is used instead. The gateway has no rich domain model — its core logic is a sequence of transformations on an HTTP request context. The pipeline expresses this naturally. Hexagonal architecture is reserved for the microservices the gateway routes to.

**Positive consequences:**
- Code structure directly mirrors the request processing mental model
- Adding, removing, or reordering steps requires minimal changes
- Each middleware is a pure function — trivially testable

**Negative consequences:**
- Less formal separation of concerns — discipline required
- No enforced interface boundaries between hot path and infrastructure

---

## ADR-003: PostgreSQL as the route registry backing store

**Status:** Accepted

**Context:** The route registry needs durability, consistency, and queryability. Options: PostgreSQL, SQLite, etcd, Consul KV.

**Decision:** PostgreSQL with `services`, `routes`, and `api_keys` tables + `ON DELETE CASCADE`. Schema versioned via goose migrations (ADR-019).

**Positive consequences:**
- ACID transactions guarantee consistency during registration
- `ON DELETE CASCADE` simplifies deregistration
- Already operated by the platform team

**Negative consequences:**
- External dependency — gateway cannot start without PostgreSQL
- Not suitable for millions of routes without further optimization

---

## ADR-004: In-memory route table with Redis for rate limits

**Status:** Accepted

**Context:** Route resolution must be fast (every request). Rate limiting needs coordination across multiple gateway instances.

**Decision:** In-memory slice protected by `sync.RWMutex`. Rebuilt from PostgreSQL on registration. Rate limit counters in Redis `INCR` with 1-minute TTL. Fail-open on Redis unavailability.

**Positive consequences:**
- Route resolution ~0.01ms vs ~0.5ms PostgreSQL query
- Redis `INCR` atomic — correct coordination across instances
- Rebuild is atomic — no partial state visible

**Negative consequences:**
- In-memory state lost on restart — must reload from PostgreSQL
- Redis on hot path for rate-limited routes

---

## ADR-005: Per-service circuit breaker with configurable thresholds

**Status:** Accepted

**Context:** Without circuit breaking, a slow upstream degrades the entire gateway via timeout accumulation.

**Decision:** One `CircuitBreaker` per service in a `CircuitBreakerRegistry`. Thresholds from `cb_max_failures` and `cb_cooldown_seconds` stored per service.

**Positive consequences:**
- Service failures fully isolated — one dead service does not affect others
- Configurable: payments stricter (2 failures) than notifications (10 failures)
- Circuit state exposed as Prometheus gauge for alerting

**Negative consequences:**
- State is in-memory only — not shared across gateway instances
- Threshold changes require re-registration

---

## ADR-006: OpenAPI auto-discovery for route registration

**Status:** Accepted

**Context:** Manual registration duplicates information between API docs and gateway config.

**Decision:** Gateway fetches `/openapi.json` at registration time and derives route config from `x-gateway-*` extension fields. Manual registration via `auto_discover: false` remains available.

**Positive consequences:**
- Zero manual route maintenance
- OpenAPI is the single source of truth for API docs and gateway config

**Negative consequences:**
- Service must expose `/openapi.json`
- Spec errors block registration
- Spec parsing is synchronous at registration time

---

## ADR-007: Separate proxy and admin server ports

**Status:** Accepted

**Context:** Management operations could share the proxy port. Single port conflates public and internal traffic.

**Decision:** Port 8080 (public proxy) and port 9090 (internal admin + ADMIN_TOKEN required).

**Positive consequences:**
- Clear security boundary — admin API never accidentally exposed via CDN
- Different timeout configurations per server
- Admin firewalled independently

**Negative consequences:**
- Two ports to configure
- Services need to know two addresses

---

## ADR-008: Multi-stage Docker build with scratch base image

**Status:** Accepted

**Context:** Image size affects pull time, registry storage, and attack surface.

**Decision:** Two-stage Dockerfile: builder (`golang:1.26-alpine`) compiles with `CGO_ENABLED=0`. Final stage copies binary + SSL certs into `scratch`.

**Positive consequences:**
- ~15MB final image. No shell, no package manager, minimal attack surface
- Build dependencies never appear in production image

**Negative consequences:**
- No shell in scratch — cannot exec into container for debugging
- Alpine builder needs git install step

---

## ADR-009: Structured logging with slog over third-party libraries

**Status:** Accepted

**Context:** Structured logging essential for production observability. Options: zap, zerolog, logrus, slog.

**Decision:** `log/slog` from Go 1.21+ standard library. JSON output, structured fields, zero external dependencies.

**Positive consequences:**
- Zero external dependencies
- JSON output integrates with all major log aggregators
- `request_id` propagation correlates gateway and service logs

**Negative consequences:**
- No built-in log sampling or rotation

---

## ADR-010: Prometheus metrics over push-based telemetry

**Status:** Accepted

**Context:** Pull (Prometheus scrapes) vs push (gateway pushes to collector).

**Decision:** `prometheus/client_golang` exposes metrics at `GET /metrics` on admin port. Custom registry for explicit control.

**Positive consequences:**
- Pull model — gateway never needs to know where its metrics collector is
- Custom registry prevents accidental metric exposure

**Negative consequences:**
- Prometheus must reach the admin port

---

## ADR-011: AuthProvider interface for multi-auth support

**Status:** Accepted

**Context:** Initial JWT-only implementation blocked API Key and future providers. A switch statement would require pipeline changes for every new type.

**Decision:** `AuthProvider` interface with `Validate(r, route)` method. Auth middleware dispatches to registered provider. Unknown types fail closed with 401.

**Positive consequences:**
- Adding new auth types is purely additive — zero pipeline changes
- Fail-closed prevents misconfiguration from bypassing auth
- `providers` map in `main.go` is the explicit, discoverable registry

**Negative consequences:**
- One DB lookup per API key request on cache miss
- All provider errors surface as 401

---

## ADR-012: SHA-256 hashing for API key storage

**Status:** Accepted

**Context:** API keys must be stored securely. Options: raw (insecure), bcrypt, SHA-256.

**Decision:** SHA-256 used. Raw keys never persisted. Shown once at creation.

**Positive consequences:**
- Database breach does not expose raw keys
- SHA-256 fast — appropriate for 256-bit entropy secrets
- O(1) lookup via indexed hash

**Negative consequences:**
- Not appropriate for low-entropy secrets like passwords (use bcrypt for those)
- Lost keys cannot be recovered

---

## ADR-013: Redis caching for API key validation

**Status:** Accepted

**Context:** Every API key request hit PostgreSQL. At scale this becomes a bottleneck.

**Decision:** `APIKeyProvider` caches identity in Redis with 60s TTL. Revocation immediately DELs the cache key.

**Positive consequences:**
- 3.7x speedup measured: 5.6ms (DB) → 1.5ms (Redis)
- Revocation is immediate — DEL on revoke, not TTL expiry

**Negative consequences:**
- Redis now on hot path for API key routes
- 60s window if cache DEL missed (mitigated by explicit DEL on revocation)

---

## ADR-014: CORS middleware position — first in pipeline

**Status:** Accepted

**Context:** OPTIONS preflight requests do not match routes (OPTIONS not in AllowedMethods) → 404 if CORS runs after RouteMatch.

**Decision:** CORS middleware runs before RouteMatch. Preflights return 204 immediately without hitting route resolution.

**Positive consequences:**
- OPTIONS preflights handled correctly for all routes
- CORS enforcement before auth — no bypass possible

**Negative consequences:**
- All requests pay the CORS check cost
- CORS config is global — per-route CORS needs additional work

---

## ADR-015: In-process health poller over external probe

**Status:** Accepted

**Context:** External health checking requires a callback API to deactivate services.

**Decision:** Background goroutine polls services every 30s. Direct route table control. Stops cleanly on SIGTERM.

**Positive consequences:**
- Direct route table control — no external API needed
- Goroutine lifecycle tied to gateway process

**Negative consequences:**
- Single point of failure — if gateway is down, no polling
- First-failure deactivation was too aggressive — addressed by ADR-022

---

## ADR-016: Weighted random selection for canary routing

**Status:** Accepted

**Context:** Canary routing needs proportional traffic distribution. Round-robin requires shared atomic counter.

**Decision:** `weightedSelect()` uses `time.Now().UnixNano() % totalWeight`. Stateless and lock-free. `Weight=0` removes version without deregistration.

**Positive consequences:**
- Stateless — no shared counter across goroutines
- Lock-free selection algorithm
- `Weight=0` is safe rollback without losing route config

**Negative consequences:**
- Not perfectly uniform at very low request rates
- Weight changes take effect only after route table reload

---

## ADR-017: Shared Transport with per-request Client for timeouts

**Status:** Accepted

**Context:** Global `http.Client` with 30s timeout ignores per-route `timeout_ms`. Creating new `http.Client` per request breaks connection pooling.

**Decision:** `Transport` (connection pool) shared globally. New `http.Client` per request with route's `timeout_ms`. Client is a thin struct — cheap to create.

**Positive consequences:**
- Per-route timeout correctly enforced
- Connection pool still shared — no connection churn

**Negative consequences:**
- New `http.Client` allocated per request — negligible GC pressure
- `timeout_ms=0` falls back to 5s default

---

## ADR-018: X-Request-Id propagation in response headers

**Status:** Accepted

**Context:** Gateway generated `request_id` for logging but clients had no way to reference it when reporting errors.

**Decision:** `X-Request-Id` set on every proxy response after upstream headers are copied. Same value in the gateway's structured log.

**Positive consequences:**
- Clients include `X-Request-Id` in bug reports for instant log correlation
- End-to-end tracing: client error → gateway log → upstream log

**Negative consequences:**
- Upstream `X-Request-Id` is overwritten by gateway's value
- Non-standard header name — some tools use `X-Correlation-Id`

---

## ADR-019: goose over golang-migrate for schema migrations

**Status:** Accepted

**Context:** Schema changes need versioning. Options: goose, golang-migrate, Atlas.

**Decision:** goose selected. Supports embedding migration files into binary via Go embed package. No external files needed in production. Idempotent.

**Positive consequences:**
- Migration files embedded in binary at compile time
- No filesystem access needed in production container
- Idempotent startup — safe to always call `goose.Up()`

**Negative consequences:**
- Migration files cannot be changed after compilation — requires a new release
- Large data migrations block startup — should be run separately

---

## ADR-020: Static token over mTLS for admin API authentication

**Status:** Accepted

**Context:** Admin port 9090 was unauthenticated. mTLS provides stronger identity but requires PKI setup.

**Decision:** Static bearer token via `ADMIN_TOKEN` env var. `TokenAuth` middleware on `adminRouter`. `/healthz` exempt. mTLS planned for Kubernetes phase.

**Positive consequences:**
- 30-minute implementation vs 2-3 hours for mTLS
- Sufficient when admin port is network-restricted
- Easy to rotate — update env var and restart

**Negative consequences:**
- Shared token — no per-user audit trail
- String comparison — should use `crypto/subtle.ConstantTimeCompare` in future

---

## ADR-021: Two-layer request size limiting

**Status:** Accepted

**Context:** Unbounded request bodies can exhaust gateway memory. Single-layer protection has gaps.

**Decision:** Layer 1: `Content-Length` header check in `SizeLimit` middleware (fast path). Layer 2: `http.MaxBytesReader` wrap (catches omitted/falsified `Content-Length`). Applied to both proxy pipeline and admin server.

**Positive consequences:**
- Fast rejection for well-behaved clients that declare body size
- Correct handling of chunked transfers and omitted Content-Length
- Both servers protected with a single `MAX_BODY_BYTES` config value

**Negative consequences:**
- Legitimate large payloads (file uploads) require tuning `MAX_BODY_BYTES`
- Per-route size limits not yet supported — global config only

---

## ADR-022: Consecutive-failure threshold for health poller

**Status:** Accepted

**Context:** Original health poller deactivated services on the first failure. A single 100ms network blip removed a healthy service from the route table.

**Decision:** `health_fail_threshold` column on services (default 3). `HealthPoller` tracks consecutive failures per service in a thread-safe map. Deactivates only after threshold consecutive failures. Single success resets counter.

**Positive consequences:**
- Transient network blips no longer cause false-positive deactivations
- Threshold configurable per service
- Recovery is immediate — single success resets counter to zero

**Negative consequences:**
- Dead service takes up to `threshold × interval` seconds to deactivate (default 90s)
- Consecutive counter is in-memory — resets on gateway restart

---

## ADR-023: air for hot reload in development

**Status:** Accepted

**Context:** Every code change required manual Ctrl+C + restart, slowing development iteration.

**Decision:** `air` watches `.go` files via `.air.toml`. Rebuilds and restarts on change. Binary in `tmp/` (gitignored). Development-only.

**Positive consequences:**
- Sub-2s rebuild from file save to ready
- Zero-config after initial install
- Standard in the Go community

**Negative consequences:**
- Restart clears in-memory route table — services must re-register
- `tmp/` directory must be gitignored

---

## ADR-024: Stateless round-robin for multiple upstream instances

**Status:** Accepted

**Context:** Multiple instances of the same service need load balancing. Options: shared atomic counter (round-robin), consistent hashing, stateless random.

**Decision:** `Route.NextUpstream()` uses `time.Now().UnixNano() % len(UpstreamURLs)`. Stateless — no shared counter across goroutines. Lock-free selection.

**Positive consequences:**
- No shared mutable state — each goroutine selects independently
- Lock-free — no mutex needed for upstream selection
- Simple to reason about and test

**Negative consequences:**
- Not perfectly uniform at very low request rates
- No health-aware selection — circuit breaker operates at service level, not instance level
- WebSocket connections cannot be load balanced (single upstream per connection)

---

## ADR-025: TCP hijacking for WebSocket proxying

**Status:** Accepted

**Context:** WebSocket requires a protocol upgrade from HTTP to a persistent bidirectional connection. Standard `httputil.ReverseProxy` buffers responses — incompatible with WebSocket's streaming nature.

**Decision:** WebSocket requests detected via `Upgrade: websocket` header. Gateway hijacks the client TCP connection using `http.Hijacker`, dials the upstream directly, and creates a bidirectional `io.Copy` tunnel. Raw bytes pass through without buffering.

**Positive consequences:**
- Zero buffering — raw bytes pass through at wire speed
- Works with any WebSocket subprotocol
- No additional dependencies

**Negative consequences:**
- Circuit breaker does not apply to WebSocket connections
- Retry logic does not apply — WebSocket errors terminate the connection
- WebSocket load balancing not supported — one upstream per connection for its lifetime
- TLS upstream WebSocket (`wss://`) requires additional implementation

---

## ADR-026: Admin endpoints for weight and rate limit updates

**Status:** Accepted

**Context:** Changing canary weights or rate limits required direct PostgreSQL access — fragile, not auditable, requires DB credentials for operators.

**Decision:** `PATCH /gateway/routes/:id/weight` and `PATCH /gateway/routes/:id/rate-limit` endpoints. Both update the DB and immediately rebuild the route table. Both require `ADMIN_TOKEN`.

**Positive consequences:**
- Operators never need direct DB access for routine canary operations
- Changes are logged via the gateway's structured log
- Route table reload is atomic — change takes effect immediately
- Input validation prevents invalid values (weight 0-100, rate limit ≥ 0)

**Negative consequences:**
- Each PATCH triggers a full route table reload — acceptable given how rarely weights change
- No history of weight changes — audit trail limited to gateway logs
