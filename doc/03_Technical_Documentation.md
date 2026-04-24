# Technical Documentation — API Gateway
**Version:** 4.0.0 | **Date:** April 2026

---

## Table of Contents

1. [System Overview](#1-system-overview)
2. [Prerequisites & Installation](#2-prerequisites--installation)
3. [Project Structure](#3-project-structure)
4. [Configuration](#4-configuration)
5. [Core Components](#5-core-components)
6. [Database Migrations](#6-database-migrations)
7. [Admin API Reference](#7-admin-api-reference)
8. [Service Registration Flow](#8-service-registration-flow)
9. [Request Lifecycle](#9-request-lifecycle)
10. [OpenAPI Extensions Reference](#10-openapi-extensions-reference)
11. [API Key Management](#11-api-key-management)
12. [M2M Integration Guide](#12-m2m-integration-guide)
13. [Canary Deployment Guide](#13-canary-deployment-guide)
14. [Multiple Upstreams & Load Balancing](#14-multiple-upstreams--load-balancing)
15. [WebSocket Support](#15-websocket-support)
16. [Development Workflow](#16-development-workflow)
17. [Docker Deployment](#17-docker-deployment)
18. [Observability](#18-observability)

---

## 1. System Overview

Two HTTP servers:

| Server | Port | Auth required | Purpose |
|--------|------|---------------|---------|
| Proxy | :8080 | Per-route | Public. All client requests flow through the pipeline |
| Admin | :9090 | Yes (ADMIN_TOKEN) | Internal only. Registration, routes, API keys, metrics |

> **Security:** Port 9090 requires `Authorization: Bearer <ADMIN_TOKEN>` on all endpoints except `/healthz`. Never expose port 9090 publicly.

---

## 2. Prerequisites & Installation

| Dependency | Version | Install |
|------------|---------|---------|
| Go | 1.26+ | `brew install go` |
| PostgreSQL | 16+ | `docker-compose up -d postgres` |
| Redis | 7+ | `docker-compose up -d redis` |
| Docker | 24+ | `brew install --cask docker` |
| goose | latest | `go install github.com/pressly/goose/v3/cmd/goose@latest` |
| air (dev) | latest | `go install github.com/air-verse/air@latest` |

```bash
git clone https://github.com/yourname/gateway && cd gateway
cp .env.example .env
# Edit: JWT_SECRET, ADMIN_TOKEN (openssl rand -hex 32), CORS_ORIGINS
make infra       # Start PostgreSQL + Redis
make run         # Start gateway (runs migrations automatically)
make dev         # Start with air hot reload
```

---

## 3. Project Structure

```
gateway/
├── cmd/gateway/main.go
├── internal/
│   ├── admin/
│   │   ├── auth.go                    # TokenAuth middleware
│   │   └── auth_test.go
│   ├── config/config.go               # Env vars
│   ├── store/
│   │   ├── models.go                  # Route (Weight, UpstreamURLs, NextUpstream())
│   │   └── route_table.go             # Thread-safe table + weightedSelect()
│   ├── pipeline/
│   │   ├── cors.go                    # CORS + preflight
│   │   ├── sizelimit.go               # Request body size limiter
│   │   ├── logging.go                 # Structured logging + metrics
│   │   ├── routematch.go              # Weighted route matching
│   │   ├── ratelimit.go               # Redis rate limiter
│   │   ├── auth.go                    # Auth dispatcher
│   │   ├── auth_provider.go           # AuthProvider interface
│   │   ├── auth_jwt.go                # JWT HMAC-SHA256
│   │   ├── auth_apikey.go             # API Key + Redis cache
│   │   ├── filters.go                 # Filter pipeline
│   │   ├── proxy.go                   # HTTP + WebSocket proxy
│   │   ├── circuitbreaker.go          # Per-service circuit breaker
│   │   ├── responsewriter.go          # Status-capturing ResponseWriter
│   │   ├── context.go                 # RequestContext
│   │   ├── chain.go                   # Middleware runner
│   │   └── testutil/helpers.go        # Test helpers
│   ├── registry/
│   │   ├── openapi.go                 # OpenAPI fetcher/parser
│   │   ├── service.go                 # Registration logic
│   │   ├── handler.go                 # Admin HTTP handlers
│   │   └── healthcheck.go             # Consecutive-failure health poller
│   ├── db/
│   │   ├── postgres.go                # goose + Connect()
│   │   └── migrations/
│   │       ├── 001_initial_schema.sql
│   │       ├── 002_health_poller_threshold.sql
│   │       └── 003_multiple_upstreams.sql
│   ├── logger/logger.go
│   └── metrics/metrics.go
├── .air.toml
├── alerts.yml
├── Dockerfile
├── docker-compose.yml
├── prometheus.yml
└── Makefile
```

---

## 4. Configuration

| Variable | Default | Required | Description |
|----------|---------|----------|-------------|
| PORT | 8080 | No | Proxy server port |
| POSTGRES_DSN | — | Yes | Full PostgreSQL connection string |
| REDIS_ADDR | localhost:6379 | No | Redis host:port |
| REDIS_PASS | — | No | Redis password |
| JWT_SECRET | — | Yes | HMAC-SHA256 secret for JWT validation |
| ADMIN_TOKEN | — | Yes | Bearer token for admin API. `openssl rand -hex 32` |
| CORS_ORIGINS | * | No | Comma-separated allowed origins. Use explicit list in production |
| MAX_BODY_BYTES | 10485760 | No | Max request body in bytes (default 10MB) |

> **Warning:** Never use `CORS_ORIGINS=*` in production for authenticated endpoints. Set explicit origins.

---

## 5. Core Components

### 5.1 Middleware Pipeline

```go
chain := pipeline.NewChain(
    pipeline.CORS(pipeline.CORSConfig{AllowedOrigins: cfg.CORSOrigins}),
    pipeline.SizeLimit(cfg.MaxBodyBytes),
    pipeline.Logging(log, m),
    pipeline.RouteMatch(table),
    pipeline.RateLimit(rdb),
    pipeline.Auth(providers),
    pipeline.Filters(),
    pipeline.Proxy(cbRegistry, m),
)
```

### 5.2 Auth Provider Dispatch

| `auth_type` | Provider | Validation |
|-------------|----------|------------|
| `none` | pass through | No validation |
| `jwt` | JWTProvider | HMAC-SHA256 verify + scope check |
| `apikey` | APIKeyProvider | Redis cache hit OR PostgreSQL lookup + cache write |
| unknown | fail closed | 401 immediately |

### 5.3 Admin Authentication

All requests to port 9090 require `Authorization: Bearer <ADMIN_TOKEN>` except `/healthz`.

```bash
# Generate token
openssl rand -hex 32

# Use in requests
curl http://localhost:9090/gateway/routes \
  -H "Authorization: Bearer $ADMIN_TOKEN"
```

### 5.4 Multiple Upstreams — Round-Robin

`Route.NextUpstream()` selects an upstream using `time.Now().UnixNano() % len(UpstreamURLs)`. Stateless and lock-free — each goroutine makes an independent selection.

```bash
# Set multiple upstreams
curl -X PUT http://localhost:9090/gateway/routes/$ROUTE_ID/upstreams \
  -H "Authorization: Bearer $TOKEN" \
  -d '{"upstream_urls": ["http://svc-1:3000", "http://svc-2:3000"]}'
```

### 5.5 WebSocket Proxying

WebSocket requests (detected via `Upgrade: websocket` header) bypass the normal HTTP proxy flow. The gateway hijacks the client TCP connection, dials the upstream directly, and creates a bidirectional copy tunnel. No buffering — raw bytes pass through.

### 5.6 Health Poller

Background goroutine. Polls all active services every 30s. Tracks consecutive failures per service in a thread-safe map. Deactivates only after `health_fail_threshold` consecutive failures. Single success resets counter.

| Log message | Meaning |
|-------------|---------|
| `health check failed + below threshold` | Failure recorded, not yet deactivated |
| `health check: below threshold, waiting` | Waiting for more failures |
| `health check recovered` | Success after failures — counter reset |
| `service deactivated by health poller` | Threshold reached |

### 5.7 Circuit Breaker

One `CircuitBreaker` per service. States: `CLOSED` → `OPEN` after `cb_max_failures`. `OPEN` → `HALF-OPEN` after `cb_cooldown_seconds`. `HALF-OPEN` → `CLOSED` on probe success, back to `OPEN` on failure.

### 5.8 Metrics

| Metric | Type | Labels |
|--------|------|--------|
| `gateway_requests_total` | Counter | service, method, status |
| `gateway_request_duration_ms` | Histogram | service, method |
| `gateway_upstream_errors_total` | Counter | service, reason |
| `gateway_circuit_breaker_state` | Gauge | service (0=closed, 1=open, 2=half) |
| `gateway_active_routes` | Gauge | — |

---

## 6. Database Migrations

Migration files are embedded in the binary at compile time. Goose runs pending migrations automatically at startup. Running on an up-to-date database is always a no-op.

```bash
make migrate-status   # Show applied/pending
make migrate-up       # Apply all pending
make migrate-down     # Roll back last
make migrate-create   # Create new migration file
```

**Applied migrations:**

| Migration | Description |
|-----------|-------------|
| 001_initial_schema | services, routes, api_keys tables |
| 002_health_poller_threshold | health_fail_threshold on services |
| 003_multiple_upstreams | upstream_urls TEXT[] on routes |

---

## 7. Admin API Reference

> All endpoints require `Authorization: Bearer <ADMIN_TOKEN>` except `/healthz`.

| Method | Path | Description |
|--------|------|-------------|
| POST | `/gateway/register` | Register/update service. `auto_discover` fetches OpenAPI |
| GET | `/gateway/routes` | List active routes with weights and upstream_urls |
| DELETE | `/gateway/services/:name` | Permanently delete service + routes |
| POST | `/gateway/services/:name/deactivate` | Soft-disable without deleting config |
| PATCH | `/gateway/routes/:id/weight` | Update canary weight (0-100) |
| PATCH | `/gateway/routes/:id/rate-limit` | Update rate limit (0 = disabled) |
| PUT | `/gateway/routes/:id/upstreams` | Set upstream instance list |
| POST | `/gateway/apikeys` | Create API key. Raw key shown once |
| GET | `/gateway/apikeys` | List keys (no raw keys ever) |
| DELETE | `/gateway/apikeys/:id` | Revoke key. Invalidates Redis cache |
| GET | `/metrics` | Prometheus exposition format |
| GET | `/healthz` | Returns 200. **No token required** |

---

## 8. Service Registration Flow

```bash
TOKEN=$(grep ADMIN_TOKEN .env | cut -d'=' -f2-)

curl -X POST http://localhost:9090/gateway/register \
  -H "Content-Type: application/json" \
  -H "Authorization: Bearer $TOKEN" \
  -d '{
    "name": "order-service",
    "upstream_url": "http://order-svc:4000",
    "public_prefix": "/api/v1/orders",
    "version": "2.1.0",
    "auto_discover": true,
    "health_fail_threshold": 3,
    "cb_max_failures": 5,
    "cb_cooldown_seconds": 30
  }'
```

**Registration payload fields:**

| Field | Default | Description |
|-------|---------|-------------|
| name | required | Unique service identifier |
| upstream_url | required | Base URL (single upstream) |
| public_prefix | required | Gateway path prefix |
| version | required | Informational version string |
| auto_discover | false | Fetch `/openapi.json` and derive routes |
| health_fail_threshold | 3 | Consecutive failures before deactivation |
| cb_max_failures | 5 | Failures before circuit opens |
| cb_cooldown_seconds | 30 | Seconds before probing recovery |

---

## 9. Request Lifecycle

| Time | Event |
|------|-------|
| T+0ms | Client sends request |
| T+0.01ms | CORS: origin check, inject headers |
| T+0.02ms | SizeLimit: Content-Length check |
| T+0.03ms | Logging: generate request_id, start timer |
| T+0.04ms | RouteMatch: weightedSelect in-memory lookup |
| T+0.35ms | RateLimit: Redis INCR |
| T+1.2ms | Auth: validate JWT or API key (Redis cache) |
| T+1.3ms | Filters: inject X-User-ID, transform headers |
| T+1.4ms | Proxy: NextUpstream() round-robin, forward request |
| T+18ms | Upstream responds, stream body back |
| T+18ms | Set X-Request-Id in response |
| T+18ms | Logging: emit JSON log + update Prometheus |

---

## 10. OpenAPI Extensions Reference

Place these on individual operations in your microservice's OpenAPI spec:

```yaml
paths:
  /orders:
    get:
      x-gateway-auth: jwt
      x-gateway-scopes: [read:orders]
      x-gateway-rate-limit: 60
      x-gateway-timeout: 3000
      x-gateway-filters:
        - name: InjectUserHeaders
  /reports:
    get:
      x-gateway-auth: apikey        # B2B partners use API keys
      x-gateway-scopes: [read:reports]
      x-gateway-rate-limit: 10
  /health:
    get:
      x-gateway-auth: none          # public endpoint
```

| Field | Type | Default | Notes |
|-------|------|---------|-------|
| `x-gateway-auth` | string | jwt | `jwt` \| `apikey` \| `none`. Unknown → 401 |
| `x-gateway-scopes` | []string | [] | All scopes must be present |
| `x-gateway-rate-limit` | integer | 0 | Max req/minute. 0 = disabled |
| `x-gateway-timeout` | integer | 5000 | Upstream timeout in ms |
| `x-gateway-filters` | []object | [] | Ordered filter pipeline |

**Built-in filters:**
- `AddRequestHeader` — add static header: `args: {name: X-Foo, value: bar}`
- `RemoveRequestHeader` — remove header: `args: {name: X-Internal}`
- `InjectUserHeaders` — add `X-User-ID` and `X-User-Scopes` from validated credential

---

## 11. API Key Management

### Create a key
```bash
curl -X POST http://localhost:9090/gateway/apikeys \
  -H "Authorization: Bearer $TOKEN" \
  -d '{"name":"partner-acme","service_id":"...","scopes":["read:orders"]}'
# → {"key":"gw_a1b2...","warning":"Store this key now. It will never be shown again."}
```

### Use a key
```bash
# Via header (recommended)
curl http://api.company.com/api/v1/orders -H "X-API-Key: gw_a1b2..."

# Via query param (less secure — appears in logs)
curl "http://api.company.com/api/v1/orders?api_key=gw_a1b2..."
```

### Redis cache behavior

| Event | Latency | What happens |
|-------|---------|--------------|
| First request (cache miss) | ~2ms | PostgreSQL lookup + write Redis TTL 60s |
| Subsequent requests (cache hit) | ~0.3ms | No DB query — 3.7x faster |
| Revocation | Instant | Redis DEL + DB update |
| TTL expiry | ~2ms | Cache miss → DB refresh |

### Rotation (zero downtime)
1. Create new key via `POST /gateway/apikeys`
2. Update secret manager with new key
3. Deploy calling system to pick up new key
4. Verify via `last_used_at` in `GET /gateway/apikeys`
5. Revoke old key via `DELETE /gateway/apikeys/:id`

---

## 12. M2M Integration Guide

M2M (Machine-to-Machine) means two systems communicate with no human in the authentication flow. Use `auth_type: apikey` for these routes.

### Full flow

| Stage | Who | What |
|-------|-----|------|
| Key creation | Platform operator | `POST /gateway/apikeys` with ADMIN_TOKEN |
| Secure delivery | Platform operator | Store in secret manager, inject as env var |
| Runtime usage | Calling system | Read from env, send `X-API-Key` header automatically |
| Revocation | Platform operator | `DELETE /gateway/apikeys/:id` — immediate |

### Client examples

**Go:**
```go
req.Header.Set("X-API-Key", os.Getenv("GATEWAY_API_KEY"))
```

**Python:**
```python
session.headers["X-API-Key"] = os.environ["GATEWAY_API_KEY"]
```

**TypeScript:**
```typescript
headers: { "X-API-Key": process.env.GATEWAY_API_KEY! }
```

**Kubernetes Secret:**
```yaml
env:
  - name: GATEWAY_API_KEY
    valueFrom:
      secretKeyRef:
        name: gateway-key
        key: GATEWAY_API_KEY
```

### JWT vs API Key

| Situation | auth_type |
|-----------|-----------|
| Mobile/web app user logged in | jwt |
| B2B partner calling your API | apikey |
| Internal cron job or script | apikey |
| CI/CD pipeline | apikey |
| Public endpoint | none |

---

## 13. Canary Deployment Guide

### Traffic shift stages

| Stage | Weight config | Traffic |
|-------|--------------|---------|
| Silent deploy | v1=100, v2=0 | 0% to v2. Test directly |
| Canary 5% | v1=95, v2=5 | Monitor errors and latency |
| Canary 25% | v1=75, v2=25 | Increasing confidence |
| Full migration | v1=0, v2=100 | All traffic to v2 |
| Rollback | v2=0 | Instant. v2 stays registered |

### Step-by-step

```bash
TOKEN=$(grep ADMIN_TOKEN .env | cut -d'=' -f2-)

# 1. Register v2
curl -X POST http://localhost:9090/gateway/register \
  -H "Authorization: Bearer $TOKEN" \
  -d '{"name":"svc-v2","upstream_url":"http://svc-v2:4001",...}'

# 2. Get route IDs
curl -s http://localhost:9090/gateway/routes \
  -H "Authorization: Bearer $TOKEN" | jq '.[] | {ID, ServiceName, Weight}'

# 3. Start canary at 5%
curl -X PATCH http://localhost:9090/gateway/routes/$V1_ID/weight \
  -H "Authorization: Bearer $TOKEN" -d '{"weight": 95}'
curl -X PATCH http://localhost:9090/gateway/routes/$V2_ID/weight \
  -H "Authorization: Bearer $TOKEN" -d '{"weight": 5}'

# 4. Monitor
# rate(gateway_upstream_errors_total{service="svc-v2"}[5m])

# 5. Full migration
curl -X PATCH http://localhost:9090/gateway/routes/$V2_ID/weight \
  -H "Authorization: Bearer $TOKEN" -d '{"weight": 100}'
curl -X PATCH http://localhost:9090/gateway/routes/$V1_ID/weight \
  -H "Authorization: Bearer $TOKEN" -d '{"weight": 0}'

# 6. Instant rollback
curl -X PATCH http://localhost:9090/gateway/routes/$V2_ID/weight \
  -H "Authorization: Bearer $TOKEN" -d '{"weight": 0}'
```

---

## 14. Multiple Upstreams & Load Balancing

Round-robin distribution across multiple instances of the same service.

```bash
# Set multiple upstreams for a route
curl -X PUT http://localhost:9090/gateway/routes/$ROUTE_ID/upstreams \
  -H "Authorization: Bearer $TOKEN" \
  -H "Content-Type: application/json" \
  -d '{
    "upstream_urls": [
      "http://svc-instance-1:3000",
      "http://svc-instance-2:3000",
      "http://svc-instance-3:3000"
    ]
  }'
```

**How it works:** `Route.NextUpstream()` selects an upstream using `time.Now().UnixNano() % len(UpstreamURLs)`. Stateless and lock-free — each goroutine makes an independent selection without shared counters.

**Limitations:**
- WebSocket connections go to one upstream for their full lifetime
- No sticky sessions
- No health-aware selection (circuit breaker operates at service level, not instance level)

---

## 15. WebSocket Support

WebSocket requests are automatically detected via the `Upgrade: websocket` + `Connection: Upgrade` headers. No special configuration needed — routes with WebSocket clients work automatically.

```javascript
// Client connects normally
const ws = new WebSocket("wss://api.company.com/api/v1/chat");
```

**How it works:**
1. Gateway detects `Upgrade: websocket` header
2. Bypasses normal HTTP proxy flow
3. Hijacks client TCP connection
4. Dials upstream WebSocket endpoint
5. Creates bidirectional `io.Copy` tunnel
6. Raw bytes pass through without buffering

**Limitations:**
- WebSocket connections go to one upstream for their lifetime (no mid-connection failover)
- Circuit breaker does not apply to WebSocket connections
- Retry logic does not apply (WebSocket errors terminate the connection)

---

## 16. Development Workflow

### Hot reload with air

```bash
make dev
# air watches .go files and rebuilds automatically
# No manual Ctrl+C + restart needed
```

> **Note:** Hot reload clears in-memory route table. Re-register services after restart.

### Makefile targets

| Target | Description |
|--------|-------------|
| `make run` | Start gateway (runs migrations automatically) |
| `make dev` | Start with air hot reload |
| `make build` | Compile binary to bin/gateway |
| `make infra` | Start PostgreSQL + Redis |
| `make test` | Run all tests |
| `make test-v` | Run tests with verbose output |
| `make test-cover` | Run tests with coverage report |
| `make test-race` | Run tests with race detector |
| `make migrate-status` | Show migration status |
| `make migrate-up` | Apply pending migrations |
| `make migrate-down` | Roll back last migration |
| `make migrate-create` | Create new migration file |
| `make docker-build` | Build production Docker image (~15MB) |
| `make docker-up` | Start full stack |
| `make docker-down` | Tear down |
| `make docker-logs` | Tail gateway logs |

---

## 17. Docker Deployment

```bash
make docker-build   # ~15MB image with embedded migrations
make docker-up      # postgres + redis + prometheus + gateway
make docker-logs    # tail logs
make docker-down    # tear down
```

> **Note:** In Docker, use `host.docker.internal` instead of `localhost` in `upstream_url` values pointing to services on your host machine.

**docker-compose environment variables to set:**
```yaml
environment:
  ADMIN_TOKEN: "${ADMIN_TOKEN}"      # from .env
  JWT_SECRET: "${JWT_SECRET}"
  CORS_ORIGINS: "https://app.company.com"
  MAX_BODY_BYTES: "10485760"
```

---

## 18. Observability

### Log format

```json
{
  "time": "2026-04-22T10:00:00Z",
  "level": "INFO",
  "msg": "request",
  "request_id": "a1b2c3d4",
  "method": "GET",
  "path": "/api/v1/orders/1",
  "latency_ms": 17,
  "status": 200,
  "service": "order-service",
  "upstream": "http://order-svc-1:4000",
  "user_id": "apikey:partner-acme"
}
```

`user_id` prefixes:
- `user-123` → JWT authenticated user
- `apikey:partner-acme` → API Key M2M caller

### Response headers

| Header | Purpose |
|--------|---------|
| `X-Request-Id` | Correlate response with gateway log entry |
| `Access-Control-Allow-Origin` | CORS allowed origin |
| `Access-Control-Allow-Credentials` | CORS — allow auth headers |

### Key Prometheus queries

```promql
# Request rate per service
rate(gateway_requests_total[1m])

# p99 latency
histogram_quantile(0.99, rate(gateway_request_duration_ms_bucket[5m]))

# Error rate
rate(gateway_upstream_errors_total[1m])

# Open circuit breakers (alert on this)
gateway_circuit_breaker_state == 1

# Active routes
gateway_active_routes

# Canary traffic split
sum by (upstream) (rate(gateway_requests_total[5m]))
```

### Alert rules summary

| Alert | Severity | Condition |
|-------|----------|-----------|
| GatewayDown | critical | Prometheus cannot scrape metrics |
| GatewayNoActiveRoutes | critical | active_routes == 0 for 1m |
| CircuitBreakerOpen | warning | Any circuit in OPEN state |
| CircuitBreakerOpenLong | critical | Circuit OPEN for > 5min |
| HighUpstreamErrorRate | warning | Error rate > 5% for 2m |
| CriticalUpstreamErrorRate | critical | Error rate > 20% for 1m |
| HighLatencyP99 | warning | p99 > 1000ms for 3m |
| CriticalLatencyP99 | critical | p99 > 5000ms for 1m |
| HighRateLimitRejections | warning | > 10 req/s rejected for 2m |
| CanaryHighErrorRate | warning | Canary service > 10% errors |
