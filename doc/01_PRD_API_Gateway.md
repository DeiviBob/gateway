PRODUCT REQUIREMENTS DOCUMENT
API Gateway
Dynamic Database-Backed Gateway — Multi-Auth, Canary Routing, CORS,
Health Polling
| Version | 2.0.0          | Author | Platform Engineering |
| ------- | -------------- | ------ | -------------------- |
| Date    | April 21, 2026 | Status | Final                |
API Gateway v2.0.0 — Confidential Page 1

Table of Contents
1. Executive Summary
2. Problem Statement
3. Goals & Non-Goals
4. User Personas
5. Functional Requirements
6. Non-Functional Requirements
7. Architecture Overview
8. Feature Specifications
9. Success Metrics
10. Timeline & Milestones
API Gateway v2.0.0 — Confidential Page 2

1. Executive Summary
The API Gateway is a high-performance, database-backed request routing layer that serves as the single entry
point for all client traffic directed at the platform's microservices. Built in Go using a middleware pipeline
architecture, it provides sub-millisecond route resolution, dynamic reconfiguration without restarts, and
seamless integration with OpenAPI-compliant services.
Version 2.0 introduces a complete production-readiness layer: CORS support for browser clients, Redis-cached
API key validation for high-throughput M2M traffic, proactive health polling that removes dead services before
requests fail, X-Request-Id propagation for end-to-end request tracing, per-route timeout enforcement, and
weighted canary routing for zero-risk deployments.
NOTE
All features described in this document are fully implemented and tested in production. Version 2.0 is the
recommended baseline for new deployments.
2. Problem Statement
As the platform grows toward microservices, critical problems emerge at the network boundary:
Fragmented Authentication: Each microservice independently validates tokens, duplicating logic and
creating inconsistent enforcement.
No Multi-Auth Support: Different clients need different auth strategies — users need JWT, partners need
API Keys, public endpoints need no auth.
Manual Route Management: Adding a new service requires manual config updates, causing deployment
friction and human error.
No Centralized Rate Limiting: Individual services cannot coordinate rate limits across instances.
Poor Observability: Request traces are fragmented. No single place to correlate a client request to the
downstream service.
Resilience Gaps: No circuit breaking between the edge and downstream services causes cascading
timeouts.
Risky Deployments: No mechanism to gradually shift traffic from old to new service versions. All deploys are
big-bang.
Browser Incompatibility: No CORS support means browser-based SPAs cannot call the API without errors.
Dead Service Blindness: Gateway discovers a service is down only when a real request fails — not
proactively.
API Gateway v2.0.0 — Confidential Page 3

3. Goals & Non-Goals
3.1 Goals
(cid:127) Provide a single, consistent entry point for all external and internal API traffic.
(cid:127) Enable zero-downtime service registration and route updates via a REST API.
(cid:127) Support multiple authentication strategies per route: JWT, API Key, and public (none).
(cid:127) Provide Redis-cached API key validation for high-throughput M2M workloads.
(cid:127) Implement CORS middleware with per-origin allowlisting for browser clients.
(cid:127) Proactively detect and remove dead services via a configurable health poller.
(cid:127) Propagate X-Request-Id in responses for end-to-end request correlation.
(cid:127) Enforce per-route timeouts from the route registry.
(cid:127) Support weighted canary routing for gradual traffic shifting between service versions.
(cid:127) Implement per-service circuit breaking with configurable thresholds.
(cid:127) Expose Prometheus metrics and structured JSON logs for every request.
(cid:127) Auto-discover routes from OpenAPI 3.x specifications at service registration time.
(cid:127) Ship as a single binary deployable in a Docker container under 20MB.
3.2 Non-Goals
(cid:127) SSL termination (handled upstream by a load balancer or Nginx).
(cid:127) Service discovery (services register explicitly via the admin API).
(cid:127) Storage of request/response bodies for auditing.
(cid:127) WebSocket proxying (out of scope for v2).
(cid:127) JWKS, OAuth2, and mTLS auth providers (interface is ready; implementation is future work).
4. User Personas
Persona Primary Need
Platform Engineer Reliable deployment tooling, canary routing controls, health poller visibility.
Microservice Developer Simple registration API, OpenAPI extension field docs, per-route timeout config.
Security Engineer Centralized auth enforcement, instant API key revocation, CORS origin
allowlisting.
B2B Partner / Integration Stable API key credentials, clear scope documentation, predictable rate limits.
Developer
API Gateway v2.0.0 — Confidential Page 4

SRE / On-call Engineer Prometheus alerts, X-Request-Id in responses for log correlation, one-command
service deactivation.
Frontend Developer CORS headers on all responses, preflight OPTIONS support, X-Request-Id for
error reporting.
API Gateway v2.0.0 — Confidential Page 5

5. Functional Requirements
ID Feature Requirement
FR-01 Route Registry Persistent route registry in PostgreSQL with services, routes, and api_keys
tables.
FR-02 OpenAPI Fetch /openapi.json and derive routes from x-gateway-* extension fields.
Auto-Discovery
FR-03 In-Memory Route Table Route resolution never queries the database. In-memory table rebuilt
atomically on registration.
FR-04 Multi-Auth Support Per-route auth strategies: jwt, apikey, none. Unknown types rejected with
401 (fail closed).
FR-05 JWT Authentication HMAC-SHA256 JWT validation with scope-based authorization per route.
FR-06 API Key Authentication SHA-256 hash validation against api_keys table. Results cached in Redis
with 60s TTL.
FR-07 API Key Management Admin endpoints to create, list, and revoke keys. Revocation invalidates
Redis cache immediately.
FR-08 Rate Limiting Per-route, per-client rate limits using Redis sliding window counters.
FR-09 Circuit Breaker Per-service circuit breaker with configurable failure threshold and cooldown.
FR-10 Retry Logic Retry upstream on 502/503/504 with exponential backoff up to configured
retry count.
FR-11 Filter Pipeline Configurable filter pipeline per route: AddRequestHeader,
RemoveRequestHeader, InjectUserHeaders.
FR-12 CORS Support Preflight OPTIONS handling and CORS headers with per-origin allowlisting.
FR-13 Health Poller Background poller checks service health every 30s. Deactivates
unresponsive services proactively.
FR-14 X-Request-Id Every response includes X-Request-Id header matching the gateway log
entry.
FR-15 Per-Route Timeout Each route enforces its own upstream timeout from the routes table.
FR-16 Canary Routing Weighted random route selection enables gradual traffic shifting between
service versions.
API Gateway v2.0.0 — Confidential Page 6

FR-17 Service Deregistration Soft deactivation and hard deletion via admin API. Route table rebuilt
immediately.
FR-18 Prometheus Metrics gateway_requests_total, gateway_request_duration_ms,
gateway_circuit_breaker_state, gateway_active_routes.
FR-19 Structured Logging JSON logs per request with request_id, service, status, latency_ms, user_id.
FR-20 Health Check GET /healthz returns 200 when the gateway is operational.
6. Non-Functional Requirements
ID Category Requirement
NFR-0 Latency Route resolution overhead under 1ms at p99 for up to 1,000 routes.
1
NFR-0 Throughput 10,000 requests/second on a single 2-core instance.
2
NFR-0 Availability Route table rebuilds are non-blocking. Traffic continues during registration events.
3
NFR-0 API Key Security Keys stored as SHA-256 hashes only. Raw keys shown once and never
4 recoverable.
NFR-0 CORS Security Wildcard origins (*) should only be used for public endpoints. Authenticated
5 endpoints require explicit origin lists.
NFR-0 Canary Safety Weight=0 effectively removes a service version from routing without
6 deregistration.
NFR-0 Startup Time Gateway reaches ready state within 2 seconds of process start.
7
NFR-0 Image Size Docker image under 20MB using multi-stage build with scratch base.
8
NFR-0 Graceful On SIGTERM, drain in-flight requests within 15 seconds before exiting.
9 Shutdown
NFR-1 Security Boundary Admin port (9090) accessible only from within the private network.
0
API Gateway v2.0.0 — Confidential Page 7

7. Architecture Overview
7.1 Hot Path (every request)
Inbound Request
-> CORS Middleware (preflight handling, origin check, inject headers)
-> Logging Middleware (generate request_id, start timer)
-> Route Match (weighted in-memory table lookup)
-> Rate Limit (Redis INCR with 60s TTL)
-> Auth Dispatcher (routes to AuthProvider by auth_type)
|-> JWTProvider (HMAC-SHA256 verify + scope check)
|-> APIKeyProvider (Redis cache hit OR PostgreSQL lookup + cache write)
|-> none (pass through)
|-> unknown (401 fail closed)
-> Filter Pipeline (header transforms, user identity injection)
-> Upstream Proxy (per-route timeout, retry, circuit break)
-> Logging Middleware (record status, latency, emit log + metrics)
-> Set X-Request-Id in response
7.2 Cold Path (registration + health polling)
POST /gateway/register
-> Fetch /openapi.json -> parse routes -> upsert DB -> rebuild route table
Health Poller (every 30s, background goroutine)
-> GET {upstream_url}/health for each active service
-> On failure: SET is_active=false -> rebuild route table
-> Service reactivates on next POST /gateway/register
8. Feature Specifications
8.1 Canary Routing
Canary routing allows gradual traffic shifting between service versions by assigning weights to routes. When
multiple routes match the same path, the gateway uses weighted random selection to choose the upstream.
Weight=0 removes a version from rotation without deregistration.
API Gateway v2.0.0 — Confidential Page 8

| Scenario          | Weight config | Result                                |     |
| ----------------- | ------------- | ------------------------------------- | --- |
| Normal deployment | v1=100        | All traffic to v1                     |     |
| Canary 10%        | v1=90, v2=10  | ~10% of traffic to v2                 |     |
| 50/50 split       | v1=50, v2=50  | Equal distribution                    |     |
| Full migration    | v1=0, v2=100  | All traffic to v2                     |     |
| Rollback          | v2=0          | Instant rollback, v2 stays registered |     |
8.2 CORS Configuration
CORS origins are configured via the CORS_ORIGINS environment variable as a comma-separated list. The
CORS middleware runs first in the pipeline so OPTIONS preflight requests are handled before route matching.
| Config                      | Behavior            |     | Use case         |
| --------------------------- | ------------------- | --- | ---------------- |
| CORS_ORIGINS=*              | Allow all origins   |     | Development only |
| CORS_ORIGINS=https://app.co | Allow single origin |     | Single SPA       |
CORS_ORIGINS=https://app.co,https:// Allow multiple SPA + admin panel
admin.co
8.3 Health Poller Behavior
| Event | Gateway action |     | Recovery |
| ----- | -------------- | --- | -------- |
Service returns 5xx on /health Mark is_active=false, rebuild route table Re-register via POST
/gateway/register
Service unreachable Mark is_active=false, rebuild route table Re-register via POST
| (timeout/refused) |     |     | /gateway/register |
| ----------------- | --- | --- | ----------------- |
Service returns 2xx on /health No action (service already active) N/A
8.4 API Key Redis Cache
| Event | Cache behavior |     |     |
| ----- | -------------- | --- | --- |
First request with new key Cache miss -> PostgreSQL lookup -> write to Redis (TTL 60s)
API Gateway v2.0.0 — Confidential Page 9

Subsequent requests (within 60s) Cache hit -> no DB query (~3.7x faster)
Key revocation DELETE /gateway/apikeys/:id -> Redis DEL immediately -> next request
401
TTL expiry Cache miss on next request -> DB lookup refreshes cache
9. Success Metrics
| Metric |     | Target | Measurement |
| ------ | --- | ------ | ----------- |
p99 route resolution latency < 1ms gateway_request_duration_ms histogram
API key cache hit rate > 90% after warmup Redis vs DB query ratio
| API key cache speedup |     | 3x+ faster | Measured: 0.005s -> 0.0015s |
| --------------------- | --- | ---------- | --------------------------- |
Health poller detection time < 35s Interval (30s) + check timeout (5s)
| Canary rollback time    |     | < 1s           | Time from weight=0 to no traffic |
| ----------------------- | --- | -------------- | -------------------------------- |
| CORS preflight response |     | 204 No Content | OPTIONS request test             |
| Docker image size       |     | < 20MB         | Multi-stage scratch build        |
10. Timeline & Milestones
| Milest | Timeline | Deliverable |     |
| ------ | -------- | ----------- | --- |
one
| M1  | Week 1-2 | Core pipeline + route registry + PostgreSQL/Redis  |     |
| --- | -------- | -------------------------------------------------- | --- |
| M2  | Week 3   | JWT auth + rate limiting + filter pipeline         |     |
| M3  | Week 4   | Circuit breaker + retry logic + structured logging |     |
| M4  | Week 5   | OpenAPI auto-discovery + registration API          |     |
| M5  | Week 6   | Prometheus metrics + Dockerfile + docker-compose   |     |
| M6  | Week 7   | API Key auth + key management + Redis cache        |     |
API Gateway v2.0.0 — Confidential Page 10

| M7  | Week 8 | Multi-auth extensibility + deregistration + admin API |
| --- | ------ | ----------------------------------------------------- |
M8 Week 9 CORS + health poller + X-Request-Id + per-route timeout
| M9  | Week 10 | Canary routing + weighted selection + load testing |
| --- | ------- | -------------------------------------------------- |
| M10 | Week 11 | Documentation + ADRs + OpenAPI spec                |
API Gateway v2.0.0 — Confidential Page 11
