openapi: 3.1.0

info:
  title: API Gateway — Admin API
  version: 2.0.0
  description: |
    The Admin API is served on port **9090** — internal use only.
    Handles service registration, route management, API key management,
    health checks, and Prometheus metrics.

    > **Security**: Never expose port 9090 publicly.

    ## What's new in v2.0
    - CORS support with per-origin allowlisting
    - Redis-cached API key validation (3.7x faster, instant revocation)
    - Background health poller — dead services deactivated automatically
    - X-Request-Id in all proxy responses for log correlation
    - Per-route timeout enforcement from the routes table
    - Weighted canary routing via the `weight` column

    ## Authentication Types

    | `auth_type` | Provider | Used for |
    |---|---|---|
    | `jwt` | JWTProvider (HMAC-SHA256) | End users via your auth server |
    | `apikey` | APIKeyProvider (Redis cache + SHA-256 lookup) | B2B partners, scripts, M2M |
    | `none` | pass through | Public endpoints |
    | any other | fail closed | 401 immediately |

    ## Canary Routing

    Routes with the same path pattern are selected by weighted random:
    ```sql
    UPDATE routes SET weight=90 WHERE upstream_url='http://svc-v1:3001';
    UPDATE routes SET weight=10 WHERE upstream_url='http://svc-v2:3002';
    ```
    Weight=0 removes a version from rotation without deregistration.

  contact:
    name: Platform Engineering
    email: platform@company.com

servers:
  - url: http://localhost:9090
    description: Local development
  - url: http://gateway:9090
    description: Internal Docker network

tags:
  - name: Registration
    description: Service registration and lifecycle
  - name: Routes
    description: Route inspection
  - name: API Keys
    description: API key CRUD and revocation
  - name: Operations
    description: Health check and metrics

paths:

  /gateway/register:
    post:
      tags: [Registration]
      operationId: registerService
      summary: Register or update a service
      description: |
        Registers or updates a service (matched by `name`).

        **Behavior:**
        - Always sets `is_active = true` — reactivates deactivated services
        - If `auto_discover: true`: fetches `/openapi.json`, derives routes from `x-gateway-*` fields, replaces all existing routes
        - If `auto_discover: false`: upserts service record only, routes unchanged

        **Triggers:** route table rebuild, health poller picks up service on next tick
      requestBody:
        required: true
        content:
          application/json:
            schema:
              $ref: '#/components/schemas/RegistrationRequest'
            examples:
              auto_discover:
                summary: Full registration with OpenAPI auto-discovery
                value:
                  name: order-service
                  upstream_url: http://order-svc:4000
                  public_prefix: /api/v1/orders
                  version: 2.1.0
                  auto_discover: true
              canary_v2:
                summary: Register v2 for canary deployment
                value:
                  name: order-service-v2
                  upstream_url: http://order-svc-v2:4001
                  public_prefix: /api/v1/orders
                  version: 2.0.0
                  auto_discover: false
              strict_circuit_breaker:
                summary: Payment service with strict thresholds
                value:
                  name: payment-service
                  upstream_url: http://payment-svc:5000
                  public_prefix: /api/v1/payments
                  version: 1.0.0
                  auto_discover: true
                  cb_max_failures: 2
                  cb_cooldown_seconds: 60
      responses:
        '201':
          description: Registered successfully
          content:
            application/json:
              schema:
                $ref: '#/components/schemas/StatusResponse'
              example:
                status: registered
        '400':
          $ref: '#/components/responses/BadRequest'
        '500':
          $ref: '#/components/responses/InternalError'

  /gateway/services/{name}:
    delete:
      tags: [Registration]
      operationId: deregisterService
      summary: Permanently delete a service
      description: |
        Deletes the service and all its routes (ON DELETE CASCADE).
        Route table rebuilt immediately.
        For temporary disabling, use POST /gateway/services/{name}/deactivate.
      parameters:
        - $ref: '#/components/parameters/ServiceName'
      responses:
        '200':
          description: Deleted
          content:
            application/json:
              schema:
                $ref: '#/components/schemas/StatusResponse'
              example:
                status: deregistered
        '404':
          $ref: '#/components/responses/NotFound'
        '500':
          $ref: '#/components/responses/InternalError'

  /gateway/services/{name}/deactivate:
    post:
      tags: [Registration]
      operationId: deactivateService
      summary: Soft-disable a service
      description: |
        Sets `is_active = false`. Routes removed from memory immediately.
        Service config retained in DB. Re-registration reactivates instantly.

        **Use cases:** planned maintenance, incident response, canary rollback.

        Note: the health poller can also trigger deactivation automatically
        if the service's health endpoint fails.
      parameters:
        - $ref: '#/components/parameters/ServiceName'
      responses:
        '200':
          description: Deactivated
          content:
            application/json:
              schema:
                $ref: '#/components/schemas/StatusResponse'
              example:
                status: deactivated
        '404':
          $ref: '#/components/responses/NotFound'
        '500':
          $ref: '#/components/responses/InternalError'

  /gateway/routes:
    get:
      tags: [Routes]
      operationId: listRoutes
      summary: List all active routes
      description: |
        Snapshot of routes in the in-memory route table.
        Ordered by path length descending (most specific first).
        Includes `Weight` field for canary routing inspection.
      responses:
        '200':
          description: Active routes
          content:
            application/json:
              schema:
                type: array
                items:
                  $ref: '#/components/schemas/Route'
              example:
                - ID: 6ac063a5-87f1-497d-a0e5-95bd1c3b5810
                  ServiceName: order-service
                  PathPattern: /api/v1/orders/{id}
                  UpstreamURL: http://order-svc:4000
                  AllowedMethods: [GET, PUT, DELETE]
                  Auth:
                    Type: jwt
                    Scopes: [read:orders]
                  Weight: 90
                  RateLimitRPM: 0
                  TimeoutMs: 5000
                - ID: 9bd17abc-1234-5678-abcd-ef0987654321
                  ServiceName: order-service-v2
                  PathPattern: /api/v1/orders/{id}
                  UpstreamURL: http://order-svc-v2:4001
                  AllowedMethods: [GET, PUT, DELETE]
                  Auth:
                    Type: jwt
                    Scopes: [read:orders]
                  Weight: 10
                  RateLimitRPM: 0
                  TimeoutMs: 5000

  /gateway/apikeys:
    post:
      tags: [API Keys]
      operationId: createAPIKey
      summary: Create a new API key
      description: |
        Generates a 256-bit random key prefixed with `gw_`.
        Stores SHA-256 hash only — raw key **never** persisted.
        Returns raw key **once**. Store immediately.

        **Validation flow (per request):**
        1. Hash incoming `X-API-Key` with SHA-256
        2. Check Redis cache (`apikey:{hash}`) — hit returns identity in ~0.3ms
        3. On cache miss: query PostgreSQL, write to Redis (TTL 60s)

        **Revocation:** immediate Redis DEL + DB update.
      requestBody:
        required: true
        content:
          application/json:
            schema:
              $ref: '#/components/schemas/CreateAPIKeyRequest'
            examples:
              partner:
                value:
                  name: partner-acme
                  service_id: b1481167-bc57-4579-af2a-7b9d3f68d483
                  scopes: [read:orders, read:reports]
              internal_cron:
                value:
                  name: billing-cron
                  service_id: b1481167-bc57-4579-af2a-7b9d3f68d483
                  scopes: [read:invoices]
      responses:
        '201':
          description: Key created. Store immediately — shown once only.
          content:
            application/json:
              schema:
                $ref: '#/components/schemas/CreateAPIKeyResponse'
              example:
                key: gw_a1b2c3d4e5f6g7h8i9j0k1l2m3n4o5p6q7r8s9t0u1v2w3x4y5z6
                warning: Store this key now. It will never be shown again.
        '400':
          $ref: '#/components/responses/BadRequest'
        '500':
          $ref: '#/components/responses/InternalError'

    get:
      tags: [API Keys]
      operationId: listAPIKeys
      summary: List all API keys
      description: |
        Returns key metadata. Raw key and hash never included.
        Use `id` to revoke.
        `last_used_at` is updated asynchronously on each valid request.
      responses:
        '200':
          description: API key list
          content:
            application/json:
              schema:
                type: array
                items:
                  $ref: '#/components/schemas/APIKeyRecord'
        '500':
          $ref: '#/components/responses/InternalError'

  /gateway/apikeys/{id}:
    delete:
      tags: [API Keys]
      operationId: revokeAPIKey
      summary: Revoke an API key
      description: |
        Sets `is_active = false` AND deletes the Redis cache entry immediately.
        Next request with this key returns 401 instantly — no TTL wait.
        Key record retained for audit.
      parameters:
        - name: id
          in: path
          required: true
          schema:
            type: string
            format: uuid
      responses:
        '200':
          description: Revoked
          content:
            application/json:
              schema:
                $ref: '#/components/schemas/StatusResponse'
              example:
                status: revoked
        '404':
          $ref: '#/components/responses/NotFound'
        '500':
          $ref: '#/components/responses/InternalError'

  /healthz:
    get:
      tags: [Operations]
      operationId: healthCheck
      summary: Gateway health check
      description: Returns 200 when the gateway process is accepting connections.
      responses:
        '200':
          description: Healthy
          content:
            text/plain:
              schema:
                type: string
              example: OK

  /metrics:
    get:
      tags: [Operations]
      operationId: prometheusMetrics
      summary: Prometheus metrics
      description: |
        Prometheus exposition format. Scrape every 15s.

        **Metrics:**
        | Metric | Type | Labels |
        |--------|------|--------|
        | `gateway_requests_total` | Counter | service, method, status |
        | `gateway_request_duration_ms` | Histogram | service, method |
        | `gateway_upstream_errors_total` | Counter | service, reason |
        | `gateway_circuit_breaker_state` | Gauge | service (0=closed,1=open,2=half) |
        | `gateway_active_routes` | Gauge | — |

        **Key queries:**
        ```promql
        # Request rate per service
        rate(gateway_requests_total[1m])

        # p99 latency
        histogram_quantile(0.99, rate(gateway_request_duration_ms_bucket[5m]))

        # Open circuits
        gateway_circuit_breaker_state == 1

        # Canary traffic split
        sum by (upstream) (rate(gateway_requests_total[5m]))
        ```
      responses:
        '200':
          description: Prometheus exposition format
          content:
            text/plain:
              schema:
                type: string

components:

  parameters:
    ServiceName:
      name: name
      in: path
      required: true
      schema:
        type: string
        example: order-service

  responses:
    BadRequest:
      description: Invalid request
      content:
        application/json:
          schema:
            $ref: '#/components/schemas/ErrorResponse'
    NotFound:
      description: Not found
      content:
        application/json:
          schema:
            $ref: '#/components/schemas/ErrorResponse'
    InternalError:
      description: Internal server error
      content:
        application/json:
          schema:
            $ref: '#/components/schemas/ErrorResponse'

  schemas:

    RegistrationRequest:
      type: object
      required: [name, upstream_url, public_prefix, version]
      properties:
        name:
          type: string
          description: Unique service identifier.
          example: order-service
        upstream_url:
          type: string
          format: uri
          description: |
            Upstream service base URL.
            Use `host.docker.internal` when gateway runs in Docker and service is on host.
          example: http://order-svc:4000
        public_prefix:
          type: string
          description: Gateway path prefix. Combined with OpenAPI paths to form route patterns.
          example: /api/v1/orders
        version:
          type: string
          description: Informational version string.
          example: 2.1.0
        auto_discover:
          type: boolean
          default: false
          description: |
            If true: fetch `/openapi.json` and derive routes from `x-gateway-*` fields.
            If false: upsert service record only.
        cb_max_failures:
          type: integer
          minimum: 1
          default: 5
          description: Failures before circuit opens. Recommended 2 for critical, 5 for general, 10 for non-critical.
        cb_cooldown_seconds:
          type: integer
          minimum: 5
          default: 30
          description: Seconds circuit stays open before probing recovery.

    CreateAPIKeyRequest:
      type: object
      required: [name, service_id, scopes]
      properties:
        name:
          type: string
          description: Human label. Appears in logs as `apikey:{name}`.
          example: partner-acme
        service_id:
          type: string
          format: uuid
          description: Parent service UUID from GET /gateway/routes (ServiceID field).
          example: b1481167-bc57-4579-af2a-7b9d3f68d483
        scopes:
          type: array
          items:
            type: string
          description: Scopes granted. Must be superset of required route scopes.
          example: [read:orders, read:reports]

    CreateAPIKeyResponse:
      type: object
      properties:
        key:
          type: string
          description: Raw key prefixed with `gw_`. Store immediately — never shown again.
          example: gw_a1b2c3d4e5f6g7h8i9j0
        warning:
          type: string
          example: Store this key now. It will never be shown again.

    APIKeyRecord:
      type: object
      description: Key metadata. Never includes raw key or hash.
      properties:
        id:
          type: string
          format: uuid
        name:
          type: string
          example: partner-acme
        scopes:
          type: array
          items:
            type: string
        is_active:
          type: boolean
        created_at:
          type: string
          format: date-time
        last_used_at:
          type: string
          format: date-time
          nullable: true

    Route:
      type: object
      properties:
        ID:
          type: string
          format: uuid
        ServiceID:
          type: string
          format: uuid
        ServiceName:
          type: string
        PathPattern:
          type: string
          description: Gateway path with optional `{param}` segments. Longest-prefix matching.
          example: /api/v1/orders/{id}
        UpstreamURL:
          type: string
          format: uri
        AllowedMethods:
          type: array
          items:
            type: string
          description: Empty = all methods allowed.
        StripPrefix:
          type: boolean
          description: Strip PathPattern prefix before forwarding.
        Auth:
          $ref: '#/components/schemas/AuthConfig'
        Filters:
          type: array
          items:
            $ref: '#/components/schemas/FilterConfig'
        Weight:
          type: integer
          minimum: 0
          maximum: 100
          description: |
            Canary routing weight. Multiple routes matching the same path are selected
            proportionally. Weight=0 removes version from rotation without deregistration.
          example: 90
        RateLimitRPM:
          type: integer
          description: 0 = disabled.
        TimeoutMs:
          type: integer
          description: Per-route upstream timeout. Enforced independently of global client timeout.
        RetryCount:
          type: integer
        CBMaxFailures:
          type: integer
        CBCooldownSeconds:
          type: integer
        APIVersion:
          type: string
          description: Service version string for informational purposes.
          example: v1

    AuthConfig:
      type: object
      properties:
        Type:
          type: string
          enum: [none, jwt, apikey]
          description: |
            - `none` — no auth
            - `jwt` — HMAC-SHA256 JWT in `Authorization: Bearer` header
            - `apikey` — Redis-cached SHA-256 lookup; key in `X-API-Key` header or `?api_key=` param
        Scopes:
          type: array
          items:
            type: string
          description: All scopes must be present. Empty = no scope enforcement.

    FilterConfig:
      type: object
      required: [Name]
      properties:
        Name:
          type: string
          description: |
            Built-in filters:
            - `AddRequestHeader` — add static header to upstream
            - `RemoveRequestHeader` — remove header before forwarding
            - `InjectUserHeaders` — add `X-User-ID` and `X-User-Scopes` from credential
        Args:
          type: object
          additionalProperties:
            type: string

    StatusResponse:
      type: object
      properties:
        status:
          type: string

    ErrorResponse:
      type: object
      properties:
        error:
          type: string

# OpenAPI extension fields for microservice specs
x-gateway-extension-reference:
  description: |
    Place these on individual operations in your microservice's OpenAPI spec.
    The gateway reads them during auto-discovery (auto_discover: true).

  x-gateway-auth:
    type: string
    enum: [none, jwt, apikey]
    default: jwt

  x-gateway-scopes:
    type: array
    items:
      type: string
    default: []

  x-gateway-rate-limit:
    type: integer
    default: 0
    description: Max requests per minute per client. 0 = disabled.

  x-gateway-timeout:
    type: integer
    default: 5000
    description: Upstream timeout in milliseconds.

  x-gateway-filters:
    type: array
    default: []

  example-spec: |
    paths:
      /orders:
        get:
          x-gateway-auth: jwt
          x-gateway-scopes: [read:orders]
          x-gateway-rate-limit: 60
          x-gateway-timeout: 3000
      /reports:
        get:
          x-gateway-auth: apikey       # B2B partners
          x-gateway-scopes: [read:reports]
          x-gateway-rate-limit: 10
      /health:
        get:
          x-gateway-auth: none         # public

