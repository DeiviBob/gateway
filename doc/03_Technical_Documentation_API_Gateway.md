TECHNICAL DOCUMENTATION
API Gateway
Complete Implementation Reference — v2.0 including CORS, Health Polling,
Canary Routing, and M2M Guide
| Version | 2.0.0          | Author | Platform Engineering |
| ------- | -------------- | ------ | -------------------- |
| Date    | April 21, 2026 | Status | Final                |
API Gateway v2.0.0 — Confidential Page 1

Table of Contents
1. System Overview
2. Prerequisites & Installation
3. Project Structure
4. Configuration
5. Core Components
5.1 Middleware Pipeline
5.2 Auth Provider System
5.3 CORS Middleware
5.4 Health Poller
5.5 Circuit Breaker
5.6 Canary Routing
5.7 Metrics
6. Database Schema
7. Service Registration Flow
8. Request Lifecycle
9. OpenAPI Extensions Reference
10. Admin API Reference
11. API Key Management
12. M2M Integration Guide
12.1 What is M2M?
12.2 Full M2M flow
12.3 Secure key delivery
12.4 Client code examples
12.5 Key lifecycle & rotation
12.6 JWT vs API Key guide
13. Canary Deployment Guide
13.1 What is canary?
13.2 Step-by-step canary deploy
13.3 Rollback procedure
14. Running Locally
15. Docker Deployment
16. Observability
API Gateway v2.0.0 — Confidential Page 2

1. System Overview
The API Gateway exposes two HTTP servers:
| Server | Port | Purpose |
| ------ | ---- | ------- |
Proxy Server :8080 Public. All client requests flow through the middleware pipeline.
Admin Server :9090 Internal only. Registration, route management, API keys, metrics.
WARNING
Port 9090 must never be exposed publicly. Restrict at the network level.
2. Prerequisites & Installation
| Dependency | Version | Install                       |
| ---------- | ------- | ----------------------------- |
| Go         | 1.26+   | brew install go               |
| PostgreSQL | 16+     | docker-compose up -d postgres |
| Redis      | 7+      | docker-compose up -d redis    |
| Docker     | 24+     | brew install --cask docker    |
git clone https://github.com/yourname/gateway && cd gateway
cp .env.example .env   # Edit JWT_SECRET and CORS_ORIGINS
make infra             # Start PostgreSQL + Redis
make run               # Start the gateway
3. Project Structure
gateway/
|- cmd/gateway/main.go
|- internal/
|  |- config/config.go              # Env vars including CORS_ORIGINS
API Gateway v2.0.0 — Confidential Page 3

| |- store/
| | |- models.go # Route (with Weight, APIVersion)
| | |- route_table.go # Thread-safe table + weightedSelect()
| |- pipeline/
| | |- context.go # RequestContext
| | |- chain.go # Middleware runner
| | |- cors.go # CORS + preflight handler
| | |- logging.go # Structured logging + metrics
| | |- routematch.go # Weighted route matching
| | |- ratelimit.go # Redis rate limiter
| | |- auth.go # Auth dispatcher
| | |- auth_provider.go # AuthProvider interface
| | |- auth_jwt.go # JWT HMAC-SHA256
| | |- auth_apikey.go # API Key + Redis cache
| | |- filters.go # Filter pipeline
| | |- proxy.go # Proxy + per-route timeout + retry
| | |- circuitbreaker.go # Per-service circuit breaker
| | |- responsewriter.go # Status-capturing ResponseWriter
| |- registry/
| | |- openapi.go # OpenAPI fetcher/parser
| | |- service.go # Registration + route reload
| | |- handler.go # Admin HTTP handlers
| | |- healthcheck.go # Background health poller
| |- db/postgres.go
| |- logger/logger.go
| |- metrics/metrics.go
API Gateway v2.0.0 — Confidential Page 4

4. Configuration
| Variable | Default | Require | Description |
| -------- | ------- | ------- | ----------- |
d
| PORT         | 8080           | No  | Proxy server port                     |
| ------------ | -------------- | --- | ------------------------------------- |
| POSTGRES_DSN |                | Yes | Full PostgreSQL connection string     |
| REDIS_ADDR   | localhost:6379 | No  | Redis host:port                       |
| REDIS_PASS   |                | No  | Redis password                        |
| JWT_SECRET   |                | Yes | HMAC-SHA256 secret for JWT validation |
CORS_ORIGINS * No Comma-separated allowed origins. Use * for dev only.
WARNING
In production, set CORS_ORIGINS to an explicit list:
CORS_ORIGINS=https://app.company.com,https://admin.company.com
5. Core Components
5.1 Middleware Pipeline
chain := pipeline.NewChain(
    pipeline.CORS(pipeline.CORSConfig{AllowedOrigins: cfg.CORSOrigins}),
    pipeline.Logging(log, m),
    pipeline.RouteMatch(table),
    pipeline.RateLimit(rdb),
    pipeline.Auth(providers),
    pipeline.Filters(),
    pipeline.Proxy(cbRegistry, m),
)
5.2 Auth Provider System
| auth_type | Provider | Strategy |     |
| --------- | -------- | -------- | --- |
API Gateway v2.0.0 — Confidential Page 5

none pass through No validation.
jwt JWTProvider HMAC-SHA256 verify + scope check.
apikey APIKeyProvider Redis cache lookup OR PostgreSQL + cache write.
unknown fail closed 401 immediately. No upstream call.
5.3 CORS Middleware
Runs first in the pipeline. OPTIONS preflights return 204 immediately without hitting route matching.
Non-OPTIONS requests with a valid Origin get CORS headers injected and continue through the pipeline
normally.
# Test preflight
curl -X OPTIONS http://localhost:8080/api/v1/users \
-H 'Origin: https://app.company.com' \
-H 'Access-Control-Request-Method: GET'
# -> 204 No Content + Access-Control-* headers
# Test rejected origin
curl -X OPTIONS http://localhost:8080/api/v1/users \
-H 'Origin: https://malicious.com'
# -> 403 Forbidden
5.4 Health Poller
Background goroutine started in main.go with the graceful shutdown context. Polls all active services every 30
seconds. On failure, sets is_active=false and rebuilds the route table. Services reactivate by re-registering.
poller := registry.NewHealthPoller(regSvc, log, 30*time.Second)
poller.Start(ctx) // stops cleanly on SIGTERM
5.5 Circuit Breaker
One CircuitBreaker per service. Thresholds from cb_max_failures and cb_cooldown_seconds. CLOSED ->
OPEN on threshold. OPEN -> HALF-OPEN after cooldown. HALF-OPEN -> CLOSED on probe success.
5.6 Canary Routing
When multiple routes match a path, weightedSelect() picks the upstream proportionally. Weight is set in the
routes table. Weight=0 removes a version from rotation without deregistration.
API Gateway v2.0.0 — Confidential Page 6

# Set canary weights (90% v1, 10% v2)
UPDATE routes SET weight=90 WHERE upstream_url='http://svc-v1:3001';
UPDATE routes SET weight=10 WHERE upstream_url='http://svc-v2:3002';
# Instant rollback
UPDATE routes SET weight=0 WHERE upstream_url='http://svc-v2:3002';
5.7 Metrics
Metric Type Labels Description
gateway_requests_total Counter service,method,status Total proxied requests
gateway_request_duration_ms Histogram service,method Latency in ms
gateway_upstream_errors_total Counter service,reason Upstream errors
gateway_circuit_breaker_state Gauge service 0=closed 1=open 2=half
gateway_active_routes Gauge — Routes in memory
API Gateway v2.0.0 — Confidential Page 7

6. Database Schema
CREATE TABLE services (
id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
name TEXT UNIQUE NOT NULL, version TEXT NOT NULL,
upstream_url TEXT NOT NULL, health_path TEXT DEFAULT '/health',
is_active BOOLEAN DEFAULT true, api_version TEXT DEFAULT 'v1',
cb_max_failures INTEGER DEFAULT 5,
cb_cooldown_seconds INTEGER DEFAULT 30,
registered_at TIMESTAMPTZ DEFAULT now()
);
CREATE TABLE routes (
id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
service_id UUID REFERENCES services(id) ON DELETE CASCADE,
path_pattern TEXT NOT NULL, upstream_url TEXT NOT NULL,
allowed_methods TEXT[] DEFAULT '{}',
strip_prefix BOOLEAN DEFAULT true,
auth_type TEXT DEFAULT 'jwt', auth_scopes TEXT[] DEFAULT '{}',
rate_limit_rpm INTEGER DEFAULT 0, timeout_ms INTEGER DEFAULT 5000,
retry_count INTEGER DEFAULT 2, filters JSONB DEFAULT '[]',
weight INTEGER DEFAULT 100 -- canary routing weight
);
CREATE TABLE api_keys (
id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
key_hash TEXT UNIQUE NOT NULL, -- SHA-256 only, never raw key
service_id UUID REFERENCES services(id) ON DELETE CASCADE,
name TEXT NOT NULL, scopes TEXT[] DEFAULT '{}',
is_active BOOLEAN DEFAULT true,
created_at TIMESTAMPTZ DEFAULT now(), last_used_at TIMESTAMPTZ
);
7. Service Registration Flow
API Gateway v2.0.0 — Confidential Page 8

// Startup
func registerWithGateway() {
http.Post("http://gateway:9090/gateway/register", "application/json",
`{"name":"order-service","upstream_url":"http://order-svc:4000",
"public_prefix":"/api/v1/orders","version":"2.1.0","auto_discover":true}`)
}
// Graceful shutdown
func deregisterFromGateway() {
http.NewRequest(DELETE, "http://gateway:9090/gateway/services/order-service", nil)
}
8. Request Lifecycle
Time Event
T+0ms Client sends GET /api/v1/orders/123 with X-API-Key header
T+0.01ms CORS: Origin header present, allowed, inject CORS response headers
T+0.02ms Logging: generate request_id=a1b2c3d4, start timer
T+0.03ms RouteMatch: weightedSelect finds /api/v1/orders/{id} (auth_type=apikey)
T+0.35ms RateLimit: Redis INCR passes
T+0.5ms Auth: APIKeyProvider checks Redis cache — cache hit, returns identity
T+0.6ms Filters: inject X-User-ID: apikey:partner-acme
T+0.7ms Proxy: per-route timeout=5000ms, circuit=CLOSED, forward to upstream
T+17ms Proxy: upstream 200, stream body, set X-Request-Id: a1b2c3d4 in response
T+17ms Logging: latency=16ms, status=200, emit JSON log + update Prometheus
API Gateway v2.0.0 — Confidential Page 9

9. OpenAPI Extensions Reference
paths:
/orders:
get:
x-gateway-auth: jwt
x-gateway-scopes: [read:orders]
x-gateway-rate-limit: 60
x-gateway-timeout: 3000
/reports:
get:
x-gateway-auth: apikey
x-gateway-scopes: [read:reports]
x-gateway-rate-limit: 10
/health:
get:
x-gateway-auth: none
Field Type Defaul Notes
t
x-gateway-auth string jwt jwt | apikey | none. Unknown -> 401.
x-gateway-scopes []string [] All scopes must be present in token or key.
x-gateway-rate-limit integer 0 Max requests/minute. 0 = disabled.
x-gateway-timeout integer 5000 Upstream timeout in milliseconds.
x-gateway-filters []object [] Ordered filter pipeline.
10. Admin API Reference
Metho Path Description
d
POST /gateway/register Register/update service. Triggers route rebuild.
API Gateway v2.0.0 — Confidential Page 10

| GET | /gateway/routes | List active routes with weights. |
| --- | --------------- | -------------------------------- |
DELET /gateway/services/:name Permanently delete service + routes.
E
POST /gateway/services/:name/deactivate Soft-disable without deleting config.
| POST | /gateway/apikeys | Create API key. Raw key shown once.    |
| ---- | ---------------- | -------------------------------------- |
| GET  | /gateway/apikeys | List keys with metadata (no raw keys). |
DELET /gateway/apikeys/:id Revoke key. Invalidates Redis cache.
E
| GET | /metrics | Prometheus metrics.                  |
| --- | -------- | ------------------------------------ |
| GET | /healthz | Returns 200 when gateway is healthy. |
11. API Key Management
11.1 Creating a key
curl -X POST http://localhost:9090/gateway/apikeys \
  -H 'Content-Type: application/json' \
  -d '{"name":"partner-acme","service_id":"...","scopes":["read:orders"]}'

# -> {"key":"gw_a1b2...","warning":"Store this key now. It will never be shown again."}
11.2 Redis cache behavior
Event What happens
First request Cache miss -> PostgreSQL (2ms) -> write Redis TTL 60s
Subsequent (60s) Cache hit -> no DB query (0.3ms, ~3.7x faster)
Revocation Redis DEL immediately -> next request gets 401 instantly
TTL expiry Cache miss -> DB refresh
API Gateway v2.0.0 — Confidential Page 11

12. M2M Integration Guide
12.1 What is M2M?
M2M (Machine-to-Machine) means two systems communicate directly with no human in the authentication flow.
No login screen, no browser redirect, no user session. The calling system holds a long-lived API key and
presents it automatically on every request.
JWT is for human auth flows — a user logs in, gets a short-lived token, renews it. API Keys are for M2M — a
system gets a credential once, stores it securely, and uses it indefinitely until explicitly revoked.
12.2 Full M2M flow
Stage Who What happens
1. Key creation Platform operator POST /gateway/apikeys. Key shown once.
2. Secure Platform operator Store in secret manager, inject as env var.
delivery
3. Runtime Calling system Read from env, send X-API-Key header automatically.
usage
4. Revocation Platform operator DELETE /gateway/apikeys/:id. Immediate effect.
12.3 Secure key delivery
# AWS Secrets Manager
aws secretsmanager create-secret \
--name 'billing/gateway-api-key' --secret-string 'gw_...'
# Kubernetes Secret
kubectl create secret generic billing-key \
--from-literal=GATEWAY_API_KEY='gw_...'
# Pod spec
env:
- name: GATEWAY_API_KEY
valueFrom:
secretKeyRef:
name: billing-key
API Gateway v2.0.0 — Confidential Page 12

key: GATEWAY_API_KEY
CAUTION
Never hardcode API keys in source code or commit them to version control.
12.4 Client code examples
Go
func NewGatewayClient() *GatewayClient {
return &GatewayClient{
baseURL: "https://api.company.com",
apiKey: os.Getenv("GATEWAY_API_KEY"),
http: &http.Client{},
}
}
func (c *GatewayClient) Get(path string) (*http.Response, error) {
req, _ := http.NewRequest("GET", c.baseURL+path, nil)
req.Header.Set("X-API-Key", c.apiKey)
return c.http.Do(req)
}
Python
class GatewayClient:
def __init__(self):
self.session = requests.Session()
self.session.headers["X-API-Key"] = os.environ["GATEWAY_API_KEY"]
self.base_url = "https://api.company.com"
def get(self, path): return self.session.get(f"{self.base_url}{path}")
TypeScript
class GatewayClient {
private headers = { "X-API-Key": process.env.GATEWAY_API_KEY! };
async get<T>(path: string): Promise<T> {
API Gateway v2.0.0 — Confidential Page 13

const r = await fetch(`https://api.company.com${path}`, { headers: this.headers });
return r.json();
}
}
12.5 Key lifecycle & rotation
Key type Rotation cadence Reason
Production / partner Every 90 days Industry standard for long-lived credentials
CI/CD pipeline Every 30 days Short-lived systems, short-lived keys
Internal cron jobs Every 180 days Lower risk, periodic rotation
Any suspected leak Immediately Revoke first, investigate second
Zero-downtime rotation
1. Create new key via POST /gateway/apikeys.
2. Update secret manager with new key.
3. Deploy/restart calling system to pick up new key.
4. Verify new key is being used via last_used_at in GET /gateway/apikeys.
5. Revoke old key via DELETE /gateway/apikeys/:id.
12.6 JWT vs API Key decision guide
Situation auth_type Reason
Mobile/web app user logged in jwt User identity from login flow. Short-lived tokens.
B2B partner calling your API apikey No human. Long-lived, revocable instantly.
Internal cron job or script apikey Unattended. No login flow possible.
CI/CD pipeline apikey Automated. Key in pipeline secret store.
Public endpoint (health, none No auth needed.
catalog)
API Gateway v2.0.0 — Confidential Page 14

13. Canary Deployment Guide
13.1 What is canary?
Canary deployment gradually shifts traffic from a stable version to a new version. The new version is the
'canary' — if it fails, only a fraction of users are affected and rollback is instant. The gateway controls the split
via the weight column in the routes table — no code changes or restarts required.
| Stage          | Weight config | Traffic split                                |
| -------------- | ------------- | -------------------------------------------- |
| Silent deploy  | v1=100, v2=0  | 0% to v2. Test directly.                     |
| Canary 5%      | v1=95, v2=5   | 5% of real traffic to v2.                    |
| Canary 25%     | v1=75, v2=25  | Monitor error rate and latency.              |
| Canary 50%     | v1=50, v2=50  | Equal split. High confidence?                |
| Full migration | v1=0, v2=100  | All traffic to v2.                           |
| Rollback       | v2=0          | Instant. v2 stays registered for inspection. |
13.2 Step-by-step canary deploy
# 1. Register v2 with weight=0 (no traffic yet)
curl -X POST http://localhost:9090/gateway/register \
  -d '{"name":"order-svc-v2","upstream_url":"http://order-v2:4001",
        "public_prefix":"/api/v1/orders","version":"2.0.0",
        "auto_discover":false}'

# 2. Set weight=0 so no traffic goes there yet
UPDATE routes SET weight=0 WHERE upstream_url='http://order-v2:4001';

# 3. Test v2 directly (bypassing the gateway)
curl http://order-v2:4001/health

# 4. Start canary at 5%
UPDATE routes SET weight=95 WHERE upstream_url='http://order-v1:4000';
UPDATE routes SET weight=5  WHERE upstream_url='http://order-v2:4001';

API Gateway v2.0.0 — Confidential Page 15

# 5. Monitor in Prometheus
# rate(gateway_upstream_errors_total{service='order-svc-v2'}[5m])
# 6. Gradually increase
UPDATE routes SET weight=50 WHERE upstream_url='http://order-v2:4001';
UPDATE routes SET weight=50 WHERE upstream_url='http://order-v1:4000';
# 7. Full migration
UPDATE routes SET weight=100 WHERE upstream_url='http://order-v2:4001';
UPDATE routes SET weight=0 WHERE upstream_url='http://order-v1:4000';
13.3 Rollback procedure
Rollback is a single SQL update — no redeployment, no gateway restart:
# Instant rollback — remove all traffic from v2
UPDATE routes SET weight=0 WHERE upstream_url='http://order-v2:4001';
UPDATE routes SET weight=100 WHERE upstream_url='http://order-v1:4000';
# Reload route table
curl -X POST http://localhost:9090/gateway/register \
-d '{"name":"order-svc-v1","upstream_url":"http://order-v1:4000",
"public_prefix":"/api/v1/orders","version":"1.0.0",
"auto_discover":false}'
# Verify v2 gets zero traffic
curl http://localhost:9090/gateway/routes | jq '.[] | {upstream: .UpstreamURL, weight: .Weight}'
WARNING
Keep v2 registered at weight=0 while investigating the issue. Deregister only after the root cause is understood.
14. Running Locally
make infra && make run
# Register service
curl -X POST http://localhost:9090/gateway/register \
API Gateway v2.0.0 — Confidential Page 16

-H 'Content-Type: application/json' \
-d '{"name":"my-svc","upstream_url":"http://localhost:3001",
"public_prefix":"/api/v1","version":"1.0.0","auto_discover":true}'
# Test CORS preflight
curl -X OPTIONS http://localhost:8080/api/v1/users \
-H 'Origin: https://app.company.com'
# Verify X-Request-Id in response
curl -v http://localhost:8080/api/v1/users 2>&1 | grep X-Request-Id
15. Docker Deployment
make docker-build # ~15MB image
make docker-up # postgres + redis + prometheus + gateway
make docker-logs # tail gateway logs
make docker-down # tear down
WARNING
In Docker, use host.docker.internal instead of localhost in upstream_url values.
16. Observability
16.1 Log format
{"time":"2026-04-21T12:00:00Z","level":"INFO","msg":"request",
"request_id":"a1b2c3d4","method":"GET","path":"/api/v1/orders/1",
"latency_ms":17,"status":200,"service":"order-service",
"upstream":"http://order-svc:4000","user_id":"apikey:partner-acme"}
# user_id prefixes:
# "user-123" -> JWT authenticated user
# "apikey:partner-acme" -> API Key M2M caller
API Gateway v2.0.0 — Confidential Page 17

16.2 Response headers
| Header       | Value    | Purpose                             |
| ------------ | -------- | ----------------------------------- |
| X-Request-Id | a1b2c3d4 | Correlate response with gateway log |
entry
Access-Control-Allow-Origin https://app.company.com CORS — allowed origin
| Access-Control-Allow-Credenti | true | CORS — allow cookies/auth |
| ----------------------------- | ---- | ------------------------- |
| als                           |      | headers                   |
16.3 Key Prometheus queries
| Query Name   | PromQL                           |     |
| ------------ | -------------------------------- | --- |
| Request rate | rate(gateway_requests_total[1m]) |     |
p99 latency histogram_quantile(0.99, rate(gateway_request_duration_ms_bucket[5m]))
| Error rate    | rate(gateway_upstream_errors_total[1m]) |     |
| ------------- | --------------------------------------- | --- |
| Open circuits | gateway_circuit_breaker_state == 1      |     |
| Active routes | gateway_active_routes                   |     |
Canary traffic split sum by (upstream) (rate(gateway_requests_total[5m]))
API Gateway v2.0.0 — Confidential Page 18
