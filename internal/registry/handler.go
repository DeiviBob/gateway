// internal/registry/handler.go
package registry

import (
	"encoding/json"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
)

// Handler exposes the registry over HTTP.
// These routes are served on a separate admin port — never exposed publicly.
type Handler struct {
	svc *Service
}

func NewHandler(svc *Service) *Handler {
	return &Handler{svc: svc}
}

// Register handles POST /gateway/register
func (h *Handler) Register(w http.ResponseWriter, r *http.Request) {
	var req RegistrationRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "invalid request body", http.StatusBadRequest)
		return
	}

	if req.Name == "" || req.UpstreamURL == "" {
		http.Error(w, "name and upstream_url are required", http.StatusBadRequest)
		return
	}

	if err := h.svc.Register(r.Context(), req); err != nil {
		http.Error(w, "registration failed: "+err.Error(), http.StatusInternalServerError)
		return
	}

	w.WriteHeader(http.StatusCreated)
	json.NewEncoder(w).Encode(map[string]string{"status": "registered"})
}

func (h *Handler) ListRoutes(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(h.svc.ListRoutes())
}

// Deregister handles DELETE /gateway/services/{name}
func (h *Handler) Deregister(w http.ResponseWriter, r *http.Request) {
	name := chi.URLParam(r, "name")
	if name == "" {
		http.Error(w, "service name is required", http.StatusBadRequest)
		return
	}

	if err := h.svc.Deregister(r.Context(), name); err != nil {
		if strings.Contains(err.Error(), "not found") {
			http.Error(w, err.Error(), http.StatusNotFound)
			return
		}
		http.Error(w, "deregister failed: "+err.Error(), http.StatusInternalServerError)
		return
	}

	w.WriteHeader(http.StatusOK)
	json.NewEncoder(w).Encode(map[string]string{"status": "deregistered"})
}

// Deactivate handles POST /gateway/services/{name}/deactivate
func (h *Handler) Deactivate(w http.ResponseWriter, r *http.Request) {
	name := chi.URLParam(r, "name")
	if name == "" {
		http.Error(w, "service name is required", http.StatusBadRequest)
		return
	}

	if err := h.svc.Deactivate(r.Context(), name); err != nil {
		if strings.Contains(err.Error(), "not found") {
			http.Error(w, err.Error(), http.StatusNotFound)
			return
		}
		http.Error(w, "deactivate failed: "+err.Error(), http.StatusInternalServerError)
		return
	}

	w.WriteHeader(http.StatusOK)
	json.NewEncoder(w).Encode(map[string]string{"status": "deactivated"})
}

// CreateAPIKey handles POST /gateway/apikeys
func (h *Handler) CreateAPIKey(w http.ResponseWriter, r *http.Request) {
    var req struct {
        Name      string   `json:"name"`
        ServiceID string   `json:"service_id"`
        Scopes    []string `json:"scopes"`
    }
    if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
        http.Error(w, "invalid request body", http.StatusBadRequest)
        return
    }

    // Generate a cryptographically random key
    raw, err := generateAPIKey()
    if err != nil {
        http.Error(w, "failed to generate key", http.StatusInternalServerError)
        return
    }

    hash := hashAPIKey(raw)

    _, err = h.svc.db.Exec(r.Context(), `
        INSERT INTO api_keys (key_hash, service_id, name, scopes)
        VALUES ($1, $2, $3, $4)
    `, hash, req.ServiceID, req.Name, req.Scopes)
    if err != nil {
        http.Error(w, "failed to store key", http.StatusInternalServerError)
        return
    }

    // Return the raw key ONCE — it's never stored and cannot be recovered
    w.Header().Set("Content-Type", "application/json")
    w.WriteHeader(http.StatusCreated)
    json.NewEncoder(w).Encode(map[string]string{
        "key":     raw,
        "warning": "Store this key now. It will never be shown again.",
    })
}

// RevokeAPIKey handles DELETE /gateway/apikeys/{id}
func (h *Handler) RevokeAPIKey(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	if id == "" {
		http.Error(w, "key id is required", http.StatusBadRequest)
		return
	}

	// Get the key hash before revoking — needed to invalidate cache
	var keyHash string
	err := h.svc.db.QueryRow(r.Context(),
		"SELECT key_hash FROM api_keys WHERE id = $1", id,
	).Scan(&keyHash)
	if err != nil {
		http.Error(w, "api key not found", http.StatusNotFound)
		return
	}

	// Revoke in DB
	result, err := h.svc.db.Exec(r.Context(),
		"UPDATE api_keys SET is_active = false WHERE id = $1", id)
	if err != nil {
		http.Error(w, "failed to revoke key", http.StatusInternalServerError)
		return
	}
	if result.RowsAffected() == 0 {
		http.Error(w, "api key not found", http.StatusNotFound)
		return
	}

	// Invalidate Redis cache immediately — don't wait for TTL
	h.svc.rdb.Del(r.Context(), "apikey:"+keyHash)

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]string{"status": "revoked"})
}

// ListAPIKeys handles GET /gateway/apikeys
func (h *Handler) ListAPIKeys(w http.ResponseWriter, r *http.Request) {
	rows, err := h.svc.db.Query(r.Context(), `
		SELECT id, name, scopes, is_active, created_at, last_used_at
		FROM api_keys
		ORDER BY created_at DESC
	`)
	if err != nil {
		http.Error(w, "failed to list keys", http.StatusInternalServerError)
		return
	}
	defer rows.Close()

	type APIKeyRow struct {
		ID         string    `json:"id"`
		Name       string    `json:"name"`
		Scopes     []string  `json:"scopes"`
		IsActive   bool      `json:"is_active"`
		CreatedAt  time.Time `json:"created_at"`
		LastUsedAt *time.Time `json:"last_used_at"`
	}

	var keys []APIKeyRow
	for rows.Next() {
		var k APIKeyRow
		err := rows.Scan(&k.ID, &k.Name, &k.Scopes,
			&k.IsActive, &k.CreatedAt, &k.LastUsedAt)
		if err != nil {
			http.Error(w, "scan error", http.StatusInternalServerError)
			return
		}
		keys = append(keys, k)
	}

	if keys == nil {
		keys = []APIKeyRow{}
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(keys)
}

// UpdateWeight handles PATCH /gateway/routes/:id/weight
func (h *Handler) UpdateWeight(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	if id == "" {
		http.Error(w, "route id is required", http.StatusBadRequest)
		return
	}

	var req struct {
		Weight int `json:"weight"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "invalid request body", http.StatusBadRequest)
		return
	}

	if req.Weight < 0 || req.Weight > 100 {
		http.Error(w, "weight must be between 0 and 100", http.StatusBadRequest)
		return
	}

	result, err := h.svc.db.Exec(r.Context(), `
		UPDATE routes SET weight = $1 WHERE id = $2
	`, req.Weight, id)
	if err != nil {
		http.Error(w, "failed to update weight", http.StatusInternalServerError)
		return
	}

	if result.RowsAffected() == 0 {
		http.Error(w, "route not found", http.StatusNotFound)
		return
	}

	// Reload route table so change takes effect immediately
	if err := h.svc.reloadRouteTable(r.Context()); err != nil {
		http.Error(w, "weight updated but reload failed", http.StatusInternalServerError)
		return
	}

	h.svc.log.Info("route weight updated",
		slog.String("route_id", id),
		slog.Int("weight", req.Weight),
	)

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]any{
		"status": "updated",
		"weight": req.Weight,
	})
}

// UpdateRateLimit handles PATCH /gateway/routes/:id/rate-limit
func (h *Handler) UpdateRateLimit(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	if id == "" {
		http.Error(w, "route id is required", http.StatusBadRequest)
		return
	}

	var req struct {
		RateLimitRPM int `json:"rate_limit_rpm"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "invalid request body", http.StatusBadRequest)
		return
	}

	if req.RateLimitRPM < 0 {
		http.Error(w, "rate_limit_rpm must be >= 0 (0 = disabled)",
			http.StatusBadRequest)
		return
	}

	result, err := h.svc.db.Exec(r.Context(), `
		UPDATE routes SET rate_limit_rpm = $1 WHERE id = $2
	`, req.RateLimitRPM, id)
	if err != nil {
		http.Error(w, "failed to update rate limit", http.StatusInternalServerError)
		return
	}

	if result.RowsAffected() == 0 {
		http.Error(w, "route not found", http.StatusNotFound)
		return
	}

	if err := h.svc.reloadRouteTable(r.Context()); err != nil {
		http.Error(w, "rate limit updated but reload failed",
			http.StatusInternalServerError)
		return
	}

	h.svc.log.Info("route rate limit updated",
		slog.String("route_id", id),
		slog.Int("rate_limit_rpm", req.RateLimitRPM),
	)

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]any{
		"status":        "updated",
		"rate_limit_rpm": req.RateLimitRPM,
	})
}

// UpdateUpstreams handles PUT /gateway/routes/:id/upstreams
func (h *Handler) UpdateUpstreams(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	if id == "" {
		http.Error(w, "route id is required", http.StatusBadRequest)
		return
	}

	var req struct {
		UpstreamURLs []string `json:"upstream_urls"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "invalid request body", http.StatusBadRequest)
		return
	}

	if len(req.UpstreamURLs) == 0 {
		http.Error(w, "upstream_urls cannot be empty", http.StatusBadRequest)
		return
	}

	// Set primary upstream_url to first in list for backwards compat
	result, err := h.svc.db.Exec(r.Context(), `
		UPDATE routes
		SET upstream_url  = $1,
		    upstream_urls = $2
		WHERE id = $3
	`, req.UpstreamURLs[0], req.UpstreamURLs, id)
	if err != nil {
		http.Error(w, "failed to update upstreams", http.StatusInternalServerError)
		return
	}

	if result.RowsAffected() == 0 {
		http.Error(w, "route not found", http.StatusNotFound)
		return
	}

	if err := h.svc.reloadRouteTable(r.Context()); err != nil {
		http.Error(w, "upstreams updated but reload failed",
			http.StatusInternalServerError)
		return
	}

	h.svc.log.Info("route upstreams updated",
		slog.String("route_id", id),
		slog.Int("upstream_count", len(req.UpstreamURLs)),
	)

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]any{
		"status":        "updated",
		"upstream_urls": req.UpstreamURLs,
	})
}