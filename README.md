# API Gateway

High-performance, database-backed API gateway built in Go. Single entry point for all microservice traffic with dynamic route registration, multi-auth support, canary deployments, and full observability.

---

## Quick Start

```bash
cp .env.example .env
# Edit: JWT_SECRET, ADMIN_TOKEN (openssl rand -hex 32), CORS_ORIGINS

make infra       # Start PostgreSQL + Redis
make run         # Start gateway (auto-runs migrations)
make dev         # Start with hot reload (air)
```

Ports:
- `:8080` — Proxy (public)
- `:9090` — Admin (requires `Authorization: Bearer <ADMIN_TOKEN>`)

---

## What's Built

### Core Pipeline
Every request flows through this chain in order:

```
CORS → SizeLimit → Logging → RouteMatch → RateLimit → Auth → Filters → Proxy
```

| Middleware | What it does |
|------------|-------------|
| CORS | Preflight handling + per-origin allowlist (`CORS_ORIGINS`) |
| SizeLimit | Reject bodies > `MAX_BODY_BYTES` (default 10MB) with 413 |
| Logging | Generates `request_id`, emits structured JSON log after response |
| RouteMatch | Weighted in-memory lookup — never hits the database |
| RateLimit | Redis sliding window per route + client |
| Auth | Dispatches to registered `AuthProvider` by `auth_type` |
| Filters | Header transforms (`AddRequestHeader`, `InjectUserHeaders`, etc.) |
| Proxy | `NextUpstream()` round-robin, per-route timeout, retry, circuit break |

### Authentication

| `auth_type` | Provider | Used for |
|-------------|----------|---------|
| `jwt` | JWTProvider (HMAC-SHA256) | End users |
| `apikey` | APIKeyProvider (Redis cache + SHA-256) | B2B partners, M2M, scripts |
| `none` | pass through | Public endpoints |
| unknown | fail-closed | 401 immediately |

New providers implement one interface:
```go
type AuthProvider interface {
    Validate(r *http.Request, route *store.Route) (*Identity, error)
}
```

### Service Registration

Services register at startup by POSTing to the admin API. With `auto_discover: true` the gateway fetches `/openapi.json` and derives routes from `x-gateway-*` extension fields automatically.

```bash
curl -X POST http://localhost:9090/gateway/register \
  -H "Authorization: Bearer $ADMIN_TOKEN" \
  -d '{
    "name": "order-service",
    "upstream_url": "http://order-svc:4000",
    "public_prefix": "/api/v1/orders",
    "version": "2.1.0",
    "auto_discover": true,
    "health_fail_threshold": 3
  }'
```

### OpenAPI Extension Fields

Place these on operations in your service's OpenAPI spec:

```yaml
paths:
  /orders:
    get:
      x-gateway-auth: jwt
      x-gateway-scopes: [read:orders]
      x-gateway-rate-limit: 60
      x-gateway-timeout: 3000
  /reports:
    get:
      x-gateway-auth: apikey      # B2B partners
      x-gateway-scopes: [read:reports]
  /health:
    get:
      x-gateway-auth: none        # public
```

### Canary Deployments

Register v2 and shift traffic gradually via weight:

```bash
# Start canary at 5%
curl -X PATCH http://localhost:9090/gateway/routes/$V1_ID/weight \
  -H "Authorization: Bearer $ADMIN_TOKEN" -d '{"weight": 95}'
curl -X PATCH http://localhost:9090/gateway/routes/$V2_ID/weight \
  -H "Authorization: Bearer $ADMIN_TOKEN" -d '{"weight": 5}'

# Instant rollback
curl -X PATCH http://localhost:9090/gateway/routes/$V2_ID/weight \
  -H "Authorization: Bearer $ADMIN_TOKEN" -d '{"weight": 0}'
```

### Multiple Upstreams (Load Balancing)

```bash
curl -X PUT http://localhost:9090/gateway/routes/$ROUTE_ID/upstreams \
  -H "Authorization: Bearer $ADMIN_TOKEN" \
  -d '{"upstream_urls": ["http://svc-1:3000", "http://svc-2:3000", "http://svc-3:3000"]}'
```

Traffic is distributed via stateless round-robin (`time.Now().UnixNano() % len(upstreams)`).

### API Keys (M2M)

```bash
# Create — raw key shown once only
curl -X POST http://localhost:9090/gateway/apikeys \
  -H "Authorization: Bearer $ADMIN_TOKEN" \
  -d '{"name":"partner-acme","service_id":"...","scopes":["read:orders"]}'

# Use
curl http://api.company.com/api/v1/orders -H "X-API-Key: gw_..."

# Revoke (immediate — invalidates Redis cache)
curl -X DELETE http://localhost:9090/gateway/apikeys/$KEY_ID \
  -H "Authorization: Bearer $ADMIN_TOKEN"
```

Keys are stored as SHA-256 hashes. Validation uses Redis cache (60s TTL) — 3.7x faster than direct DB lookup. Revocation immediately DELs the cache entry.

### WebSocket

WebSocket upgrades are detected automatically via `Upgrade: websocket` header. No config needed — the gateway hijacks the TCP connection and creates a bidirectional tunnel to the upstream.

---

## Admin API Reference

All endpoints require `Authorization: Bearer <ADMIN_TOKEN>` except `/healthz`.

| Method | Path | Description |
|--------|------|-------------|
| POST | `/gateway/register` | Register/update service |
| GET | `/gateway/routes` | List active routes |
| DELETE | `/gateway/services/:name` | Delete service + routes |
| POST | `/gateway/services/:name/deactivate` | Soft-disable service |
| PATCH | `/gateway/routes/:id/weight` | Update canary weight (0-100) |
| PATCH | `/gateway/routes/:id/rate-limit` | Update rate limit (0 = off) |
| PUT | `/gateway/routes/:id/upstreams` | Set upstream instances |
| POST | `/gateway/apikeys` | Create API key |
| GET | `/gateway/apikeys` | List API keys |
| DELETE | `/gateway/apikeys/:id` | Revoke API key |
| GET | `/metrics` | Prometheus metrics |
| GET | `/healthz` | Health check — **no token required** |

---

## Configuration

| Variable | Default | Required | Description |
|----------|---------|----------|-------------|
| `PORT` | 8080 | No | Proxy server port |
| `POSTGRES_DSN` | — | Yes | PostgreSQL connection string |
| `REDIS_ADDR` | localhost:6379 | No | Redis host:port |
| `REDIS_PASS` | — | No | Redis password |
| `JWT_SECRET` | — | Yes | HMAC-SHA256 secret |
| `ADMIN_TOKEN` | — | Yes | Admin API bearer token |
| `CORS_ORIGINS` | * | No | Comma-separated allowed origins |
| `MAX_BODY_BYTES` | 10485760 | No | Max request body (default 10MB) |

---

## Database Migrations

Migrations are embedded in the binary and run automatically at startup.

```bash
make migrate-status    # Show applied/pending
make migrate-up        # Apply all pending
make migrate-down      # Roll back last
make migrate-create    # Create new migration file
```

Current migrations:
- `001_initial_schema` — services, routes, api_keys tables
- `002_health_poller_threshold` — `health_fail_threshold` on services
- `003_multiple_upstreams` — `upstream_urls TEXT[]` on routes

---

## Development

```bash
make dev             # Hot reload with air
make test            # Run all tests
make test-race       # Run tests with race detector
make test-cover      # Coverage report
```

**32 unit tests** covering: AdminAuth, Chain, RouteMatch, Auth (JWT + unknown types), CircuitBreaker, CORS, SizeLimit.

---

## Docker

```bash
make docker-build    # Build ~15MB image
make docker-up       # Start full stack
make docker-logs     # Tail gateway logs
make docker-down     # Tear down
```

Multi-stage build with scratch base. Migrations embedded in binary — no external SQL files needed.

> When gateway runs in Docker, use `host.docker.internal` instead of `localhost` in `upstream_url`.

---

## Observability

**Structured logs** (JSON):
```json
{
  "request_id": "a1b2c3d4",
  "method": "GET",
  "path": "/api/v1/orders/1",
  "latency_ms": 17,
  "status": 200,
  "service": "order-service",
  "user_id": "apikey:partner-acme"
}
```

**Prometheus metrics:**

| Metric | Type | Labels |
|--------|------|--------|
| `gateway_requests_total` | Counter | service, method, status |
| `gateway_request_duration_ms` | Histogram | service, method |
| `gateway_upstream_errors_total` | Counter | service, reason |
| `gateway_circuit_breaker_state` | Gauge | service |
| `gateway_active_routes` | Gauge | — |

**Alert rules** (`alerts.yml`): circuit breaker open, high error rate, high latency p99, no active routes, gateway down, canary errors.

**Prometheus UI:** `http://localhost:9091`

---

## Project Structure

```
internal/
├── admin/          # Admin API token auth middleware
├── config/         # Environment variable loading
├── db/             # goose migrations + connection pool
│   └── migrations/ # SQL migration files (embedded in binary)
├── logger/         # slog JSON logger
├── metrics/        # Prometheus collectors
├── pipeline/       # Middleware chain (hot path)
│   └── testutil/   # Test helpers
├── registry/       # Service registration + health poller (cold path)
└── store/          # In-memory route table + models
```

---

## What's Next

### High priority
- [ ] **Grafana dashboard** — visualize the Prometheus metrics already being collected
- [ ] **JWKS provider** — Auth0/Cognito support (AuthProvider interface is ready)
- [ ] **Integration tests** — full pipeline with real PostgreSQL + Redis using testcontainers

### Medium priority
- [ ] **Admin UI** — React SPA to manage services, routes, API keys, and canary weights
- [ ] **OpenTelemetry** — distributed traces from gateway to upstream to database
- [ ] **mTLS for admin** — for Kubernetes deployment with cert-manager

### Low priority / Future
- [ ] **Health-aware upstream selection** — skip unhealthy instances in round-robin
- [ ] **WebSocket load balancing** — currently one upstream per WS connection
- [ ] **Per-route CORS config** — currently global via CORS_ORIGINS env var
- [ ] **Rate limit per route** — already done via PATCH endpoint, but x-gateway-max-body would be nice
- [ ] **Sticky sessions** — route same client to same upstream instance
- [ ] **Request/response transformation** — currently only headers; body transforms would require more design

---

## Documentation

| Doc | Description |
|-----|-------------|
| `doc/01_PRD.md` | Product requirements, goals, functional/non-functional requirements |
| `doc/02_RFC.md` | Architecture RFC — design decisions and alternatives considered |
| `doc/03_Technical_Documentation.md` | Full implementation reference — components, guides, observability |
| `doc/04_ADR.md` | 26 Architecture Decision Records |
| `doc/05_OpenAPI.yaml` | OpenAPI spec for the admin API — paste into editor.swagger.io |