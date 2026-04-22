// internal/registry/service.go
package registry

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"log/slog"
	"strings"

	"github.com/deivi/gateway/internal/metrics"
	"github.com/deivi/gateway/internal/store"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/redis/go-redis/v9"
)

// RegistrationRequest is the payload a microservice sends to register itself.
type RegistrationRequest struct {
	Name				string `json:"name"`          // "user-service"
	UpstreamURL			string `json:"upstream_url"`  // "http://user-svc:3000"
	PublicPrefix		string `json:"public_prefix"` // "/api/v1/users"
	Version				string `json:"version"`       // "1.0.0"
	// If true, gateway fetches /openapi.json and builds routes automatically
	AutoDiscover		bool `json:"auto_discover"`
	// Opcionales — si no se envían, la DB usa los defaults (5 y 30)
	CBMaxFailures		*int `json:"cb_max_failures"`
	CBCooldownSeconds	*int `json:"cb_cooldown_seconds"`
	HealthFailThreshold *int   `json:"health_fail_threshold"` 
}

// Service handles service registration and route building.
type Service struct {
	db      *pgxpool.Pool
	table   *store.RouteTable
	log     *slog.Logger
	metrics *metrics.Metrics
	rdb   *redis.Client
}


func NewService(db *pgxpool.Pool, table *store.RouteTable,
	log *slog.Logger, m *metrics.Metrics, rdb *redis.Client) *Service {
	return &Service{db: db, table: table, log: log, metrics: m, rdb: rdb}
}


// Register persists the service and its routes, then rebuilds the in-memory table.
func (s *Service) Register(ctx context.Context, req RegistrationRequest) error {
	s.log.Info("registering service",
		slog.String("name", req.Name),
		slog.String("upstream", req.UpstreamURL),
		slog.String("version", req.Version),
		slog.Bool("auto_discover", req.AutoDiscover),
	)

	serviceID, err := s.upsertService(ctx, req)
	if err != nil {
		s.log.Error("upsert service failed",
			slog.String("name", req.Name),
			slog.String("error", err.Error()),
		)
		return fmt.Errorf("upsert service: %w", err)
	}

	if req.AutoDiscover {
		spec, err := FetchSpec(req.UpstreamURL)
		if err != nil {
			s.log.Error("fetch openapi spec failed",
				slog.String("name", req.Name),
				slog.String("error", err.Error()),
			)
			return fmt.Errorf("fetch openapi spec: %w", err)
		}
		if err := s.saveRoutesFromSpec(ctx, serviceID, req, spec); err != nil {
			return fmt.Errorf("save routes: %w", err)
		}
	}

	if err := s.reloadRouteTable(ctx); err != nil {
		return err
	}

	s.log.Info("service registered successfully",
		slog.String("name", req.Name),
		slog.String("id", serviceID),
	)
	return nil
}

func (s *Service) upsertService(ctx context.Context, req RegistrationRequest) (string, error) {
	cbMaxFailures := 5
	cbCooldown := 30
	healthThreshold := 3 
	if req.CBMaxFailures != nil {
		cbMaxFailures = *req.CBMaxFailures
	}
	if req.CBCooldownSeconds != nil {
		cbCooldown = *req.CBCooldownSeconds
	}
	if req.HealthFailThreshold != nil {
		healthThreshold = *req.HealthFailThreshold
	}

	var id string
	err := s.db.QueryRow(ctx, `
		INSERT INTO services (name, version, upstream_url, cb_max_failures, cb_cooldown_seconds, health_fail_threshold)
		VALUES ($1, $2, $3, $4, $5, $6)
		ON CONFLICT (name) DO UPDATE
			SET version             = EXCLUDED.version,
			    upstream_url        = EXCLUDED.upstream_url,
			    cb_max_failures     = EXCLUDED.cb_max_failures,
			    cb_cooldown_seconds = EXCLUDED.cb_cooldown_seconds,
			    is_active           = true,    -- ← reactiva siempre al re-registrar
			    registered_at       = now()
		RETURNING id
	`, req.Name, req.Version, req.UpstreamURL, cbMaxFailures, cbCooldown, healthThreshold).Scan(&id)
	return id, err
}

func (s *Service) saveRoutesFromSpec(ctx context.Context, serviceID string, req RegistrationRequest, spec *OpenAPISpec) error {
	// Delete old routes for this service before inserting new ones
	_, err := s.db.Exec(ctx, `DELETE FROM routes WHERE service_id = $1`, serviceID)
	if err != nil {
		return err
	}

	for path, item := range spec.Paths {
		methods := make([]string, 0, len(item))
		for method := range item {
			methods = append(methods, strings.ToUpper(method))
		}

		// Use the first operation's gateway config (they're usually identical per path)
		var op Operation
		for _, o := range item {
			op = o
			break
		}

		fullPath := req.PublicPrefix
		if path != "/" {
			fullPath = strings.TrimRight(req.PublicPrefix, "/") + path
		}

		authType := op.XGatewayAuth
		if authType == "" {
			authType = "jwt" // default: require auth
		}
		timeout := op.XGatewayTimeout
		if timeout == 0 {
			timeout = 5000
		}
		scopes := op.XGatewayScopes
		if scopes == nil {
			scopes = []string{}
		}

		_, err := s.db.Exec(ctx, `
			INSERT INTO routes
				(service_id, path_pattern, upstream_url, allowed_methods,
				 strip_prefix, auth_type, auth_scopes, rate_limit_rpm, timeout_ms)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)
		`,
			serviceID, fullPath, req.UpstreamURL, methods,
			true, authType, scopes, op.XGatewayRateLimit, timeout,
		)
		if err != nil {
			return fmt.Errorf("insert route %s: %w", fullPath, err)
		}
	}
	return nil
}

// reloadRouteTable queries all active routes from DB and pushes them into memory.
// This is the only place that bridges the cold path (DB) and the hot path (memory).
func (s *Service) reloadRouteTable(ctx context.Context) error {
	rows, err := s.db.Query(ctx, `
		SELECT r.id, r.service_id, svc.name,
				 r.path_pattern, r.upstream_url, r.allowed_methods,
				 r.strip_prefix, r.auth_type, r.auth_scopes,
				 r.rate_limit_rpm, r.timeout_ms, r.retry_count,
				 svc.cb_max_failures, svc.cb_cooldown_seconds,
				 r.weight, svc.api_version,
				 svc.health_fail_threshold
		FROM routes r
		JOIN services svc ON svc.id = r.service_id
		WHERE svc.is_active = true
		ORDER BY length(r.path_pattern) DESC -- longer patterns first
	`)
	if err != nil {
		return fmt.Errorf("query routes: %w", err)
	}
	defer rows.Close()

	var routes []store.Route
	for rows.Next() {
		var r store.Route
		var authType string
		err := rows.Scan(
			&r.ID, &r.ServiceID, &r.ServiceName,
			&r.PathPattern, &r.UpstreamURL, &r.AllowedMethods,
			&r.StripPrefix, &authType, &r.Auth.Scopes,
			&r.RateLimitRPM, &r.TimeoutMs, &r.RetryCount,
			&r.CBMaxFailures, &r.CBCooldownSeconds,
			&r.Weight, &r.APIVersion,
			&r.HealthFailThreshold,
		)
		if err != nil {
			return fmt.Errorf("scan route: %w", err)
		}
		r.Auth.Type = store.AuthType(authType)
		routes = append(routes, r)
	}

	s.table.Rebuild(routes)
	s.metrics.ActiveRoutes.Set(float64(len(routes)))
	return nil
}

// LoadAll loads all active routes from DB into memory.
// Called once at startup so the gateway is ready before accepting traffic.
func (s *Service) LoadAll(ctx context.Context) error {
	return s.reloadRouteTable(ctx)
}

func (s *Service) ListRoutes() []store.Route {
	return s.table.AllRoutes()
}

// Deregister removes a service and all its routes, then rebuilds the route table.
// The CASCADE on the FK means deleting the service automatically deletes its routes.
func (s *Service) Deregister(ctx context.Context, name string) error {
	s.log.Info("deregistering service", slog.String("name", name))

	result, err := s.db.Exec(ctx, `
		DELETE FROM services WHERE name = $1
	`, name)
	if err != nil {
		s.log.Error("deregister failed",
			slog.String("name", name),
			slog.String("error", err.Error()),
		)
		return fmt.Errorf("deregister service: %w", err)
	}

	// pgx returns the number of affected rows
	rowsAffected := result.RowsAffected()
	if rowsAffected == 0 {
		return fmt.Errorf("service %q not found", name)
	}

	// Rebuild in-memory table without the deleted service
	if err := s.reloadRouteTable(ctx); err != nil {
		return err
	}

	s.log.Info("service deregistered successfully", slog.String("name", name))
	return nil
}

// Deactivate disables a service without deleting it.
// Its routes disappear from the route table but remain in the DB.
// Re-registering the service reactivates it automatically.
func (s *Service) Deactivate(ctx context.Context, name string) error {
	s.log.Info("deactivating service", slog.String("name", name))

	result, err := s.db.Exec(ctx, `
		UPDATE services SET is_active = false WHERE name = $1
	`, name)
	if err != nil {
		return fmt.Errorf("deactivate service: %w", err)
	}

	if result.RowsAffected() == 0 {
		return fmt.Errorf("service %q not found", name)
	}

	return s.reloadRouteTable(ctx)
}

func generateAPIKey() (string, error) {
    b := make([]byte, 32) // 256 bits de entropía
    if _, err := rand.Read(b); err != nil {
        return "", err
    }
    return "gw_" + hex.EncodeToString(b), nil // prefix para identificarla
}

func hashAPIKey(raw string) string {
    sum := sha256.Sum256([]byte(raw))
    return hex.EncodeToString(sum[:])
}