# Product Requirements Document — API Gateway
**Version:** 4.0.0 | **Date:** April 2026 | **Status:** Final

---

## 1. Executive Summary

The API Gateway is a high-performance, database-backed request routing layer serving as the single entry point for all client traffic directed at the platform's microservices. Built in Go using a middleware pipeline architecture, it provides sub-millisecond route resolution, dynamic reconfiguration without restarts, and seamless OpenAPI integration.

**v4.0 adds:** multiple upstream instances with round-robin load balancing, WebSocket proxying, rate limit and weight admin endpoints, versioned goose migrations, static token admin authentication, request size limiting, consecutive-failure health polling threshold, and air hot reload.

---

## 2. Problem Statement

| Problem | Impact |
|---------|--------|
| Fragmented authentication | Each microservice validates tokens independently — inconsistent enforcement |
| No multi-auth support | Different clients need JWT, API Keys, or public access per route |
| Unauthenticated admin API | Any process in the network can register services or create credentials |
| Unversioned schema | `CREATE TABLE IF NOT EXISTS` cannot handle production schema changes safely |
| Memory exhaustion | Unbounded request bodies can exhaust gateway memory |
| False-positive deactivations | Single network blip deactivates healthy services |
| Single upstream per route | No load balancing between service instances |
| No WebSocket support | Microservices using WebSockets cannot be proxied |
| Manual canary control | Changing weights or rate limits requires direct DB access |
| Risky deployments | No mechanism to gradually shift traffic between service versions |
| No centralized rate limiting | Services cannot coordinate limits across instances |

---

## 3. Goals & Non-Goals

### Goals
- Single entry point for all client traffic with dynamic reconfiguration
- Per-route auth strategies: `jwt`, `apikey`, `none` — extensible AuthProvider interface
- Redis-cached API key validation for high-throughput M2M workloads
- CORS with per-origin allowlisting for browser clients
- Round-robin load balancing across multiple upstream instances per route
- WebSocket upgrade proxying via TCP hijacking
- Admin endpoints to update rate limits and canary weights without DB access
- Weighted canary routing for zero-risk deployments
- Goose migrations embedded in the binary — run automatically at startup
- Static token authentication on all admin endpoints (`/healthz` exempt)
- Request body size limiting (default 10MB, returns 413)
- Consecutive-failure threshold before health poller deactivates a service
- Prometheus metrics + alert rules for all critical conditions
- Docker image under 20MB via multi-stage build with scratch base

### Non-Goals
- SSL termination (handled upstream by load balancer)
- mTLS for admin API (planned for Kubernetes phase)
- JWKS / OAuth2 / mTLS auth providers (interface ready; implementation is future work)
- WebSocket load balancing (single upstream per WebSocket connection)
- Admin UI (planned for v5)

---

## 4. Functional Requirements

| ID | Feature | Requirement |
|----|---------|-------------|
| FR-01 | Route Registry | PostgreSQL-backed with versioned goose migrations embedded in binary |
| FR-02 | OpenAPI Auto-Discovery | Fetch `/openapi.json` and derive routes from `x-gateway-*` fields |
| FR-03 | In-Memory Route Table | Route resolution never queries the database. Rebuilt atomically on registration |
| FR-04 | Admin Authentication | All admin endpoints require `Authorization: Bearer <ADMIN_TOKEN>`. `/healthz` exempt |
| FR-05 | Multi-Auth | Per-route: `jwt`, `apikey`, `none`. Unknown types → 401 fail-closed |
| FR-06 | JWT Auth | HMAC-SHA256 with scope-based authorization |
| FR-07 | API Key Auth | SHA-256 hash validation, Redis-cached 60s TTL, instant revocation |
| FR-08 | API Key Management | Create, list, revoke. Revocation invalidates Redis cache immediately |
| FR-09 | Rate Limiting | Per-route, per-client Redis sliding window |
| FR-10 | Rate Limit Endpoint | `PATCH /gateway/routes/:id/rate-limit` — update without DB access |
| FR-11 | Circuit Breaker | Per-service with configurable failure threshold and cooldown |
| FR-12 | Retry Logic | Exponential backoff on 502/503/504 |
| FR-13 | Request Size Limit | Reject bodies exceeding `MAX_BODY_BYTES` (default 10MB) with 413 |
| FR-14 | Filter Pipeline | AddRequestHeader, RemoveRequestHeader, InjectUserHeaders per route |
| FR-15 | CORS | Preflight OPTIONS handling, per-origin allowlisting |
| FR-16 | Health Poller | Background poller with consecutive-failure threshold per service |
| FR-17 | X-Request-Id | Every proxy response includes X-Request-Id matching the log entry |
| FR-18 | Per-Route Timeout | Each route enforces its own upstream timeout |
| FR-19 | Canary Routing | Weighted random selection + `PATCH /gateway/routes/:id/weight` |
| FR-20 | Multiple Upstreams | `PUT /gateway/routes/:id/upstreams` — round-robin load balancing |
| FR-21 | WebSocket | Upgrade proxying via TCP hijacking for WebSocket-capable services |
| FR-22 | Service Deregistration | Soft deactivation and hard deletion via admin API |
| FR-23 | Prometheus Metrics | requests_total, request_duration_ms, circuit_breaker_state, active_routes |
| FR-24 | Alert Rules | Circuit breaker, error rate, latency, rate limiting, canary alerts |
| FR-25 | Structured Logging | JSON logs with request_id, service, status, latency_ms, user_id |
| FR-26 | Versioned Migrations | Goose SQL files embedded in binary, run at startup |
| FR-27 | Hot Reload | Air-based hot reload in development |
| FR-28 | Health Check | `GET /healthz` returns 200. No token required |

---

## 5. Non-Functional Requirements

| ID | Category | Requirement |
|----|----------|-------------|
| NFR-01 | Latency | Route resolution < 1ms p99 for up to 1,000 routes |
| NFR-02 | Throughput | 10,000 req/s on a single 2-core instance |
| NFR-03 | Availability | Route table rebuilds non-blocking — traffic continues during registration |
| NFR-04 | Admin Security | ADMIN_TOKEN: minimum 32-byte random hex. Rotate every 90 days |
| NFR-05 | API Key Security | Stored as SHA-256 hash only. Raw key shown once, never recoverable |
| NFR-06 | Request Safety | Bodies exceeding MAX_BODY_BYTES rejected before reading |
| NFR-07 | Health Poller | Consecutive-failure threshold prevents transient blips from deactivating services |
| NFR-08 | Migration Safety | Goose is idempotent — running on up-to-date DB is always a no-op |
| NFR-09 | Startup Time | Ready state within 2 seconds including migration check |
| NFR-10 | Image Size | Docker image under 20MB |
| NFR-11 | Graceful Shutdown | Drain in-flight requests within 15 seconds on SIGTERM |
| NFR-12 | Security Boundary | Admin port (9090) accessible only from private network + token required |

---

## 6. Architecture Overview

### Hot Path (every request)
```
Inbound Request
  → CORS              (preflight handling, origin check)
  → SizeLimit         (reject if body > MAX_BODY_BYTES)
  → Logging           (generate request_id, start timer)
  → RouteMatch        (weighted in-memory lookup)
  → RateLimit         (Redis INCR)
  → Auth              (dispatch by auth_type)
      jwt    → JWTProvider (HMAC-SHA256 + scope check)
      apikey → APIKeyProvider (Redis cache → PostgreSQL)
      none   → pass through
      other  → 401 fail-closed
  → Filters           (header transforms)
  → Proxy             (NextUpstream() round-robin, per-route timeout, retry, circuit break)
  → Set X-Request-Id in response
  → Logging           (emit log + metrics)
```

### Cold Path (registration + health polling)
```
POST /gateway/register  [requires ADMIN_TOKEN]
  → fetch /openapi.json → parse routes → upsert DB → rebuild table

Health Poller (every 30s, background goroutine)
  → GET {upstream}/health for each active service
  → increment consecutive_failure counter on failure
  → deactivate only after health_fail_threshold consecutive failures
  → reset counter on success
```

---

## 7. Success Metrics

| Metric | Target |
|--------|--------|
| p99 route resolution latency | < 1ms |
| API key cache hit rate | > 90% after warmup |
| API key cache speedup | 3x+ (measured: 5.6ms → 1.5ms) |
| Health poller detection time | ≤ threshold × interval (default 90s) |
| Canary rollback time | < 1s via PATCH weight=0 |
| Docker image size | < 20MB |
| Admin auth rejection | 100% of unauthed requests → 401 |

---

## 8. Timeline

| Milestone | Deliverable |
|-----------|-------------|
| M1-M5 | Core pipeline, auth, rate limiting, circuit breaker, OpenAPI, observability |
| M6-M7 | API Key auth + Redis cache, multi-auth extensibility |
| M8-M9 | CORS, health poller, X-Request-Id, per-route timeout, canary routing |
| M10-M11 | Goose migrations, admin auth, request size limit, air hot reload |
| M12 | Multiple upstreams, WebSocket, rate limit + weight PATCH endpoints |
| M13 | Tests (32 unit tests), alert rules, Git setup, documentation |
