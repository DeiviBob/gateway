// internal/pipeline/auth_apikey.go
package pipeline

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/redis/go-redis/v9"
	"github.com/deivi/gateway/internal/store"
)

const apiKeyCacheTTL = 60 * time.Second

// cachedIdentity is what we store in Redis — the resolved identity for a key.
type cachedIdentity struct {
	UserID   string   `json:"user_id"`
	Scopes   []string `json:"scopes"`
	IsActive bool     `json:"is_active"`
	KeyID    string   `json:"key_id"`
}

type APIKeyProvider struct {
	DB    *pgxpool.Pool
	Redis *redis.Client
}

func (p *APIKeyProvider) Validate(r *http.Request, route *store.Route) (*Identity, error) {
	raw := r.Header.Get("X-API-Key")
	if raw == "" {
		raw = r.URL.Query().Get("api_key")
	}
	if raw == "" {
		return nil, errors.New("missing API key")
	}

	hash := hashKey(raw)
	cacheKey := "apikey:" + hash

	// ── Try cache first ───────────────────────────────────────────────────────
	cached, err := p.Redis.Get(r.Context(), cacheKey).Bytes()
	if err == nil {
		// Cache hit — deserialize and return
		var ci cachedIdentity
		if jsonErr := json.Unmarshal(cached, &ci); jsonErr == nil {
			if !ci.IsActive {
				return nil, errors.New("API key is revoked")
			}
			if !hasRequiredScopes(ci.Scopes, route.Auth.Scopes) {
				return nil, errors.New("insufficient scopes")
			}
			// Update last_used_at async — same as before
			go p.updateLastUsed(ci.KeyID)
			return &Identity{UserID: ci.UserID, Scopes: ci.Scopes}, nil
		}
	}

	// ── Cache miss — query PostgreSQL ─────────────────────────────────────────
	var (
		keyID    string
		keyName  string
		scopes   []string
		isActive bool
	)
	err = p.DB.QueryRow(context.Background(), `
		SELECT id, name, scopes, is_active
		FROM api_keys
		WHERE key_hash = $1
	`, hash).Scan(&keyID, &keyName, &scopes, &isActive)
	if err != nil {
		return nil, errors.New("invalid API key")
	}

	// Store in Redis regardless of is_active — so revoked keys also get cached
	// and don't hammer the DB. TTL is short (60s) so revocation propagates quickly.
	ci := cachedIdentity{
		UserID:   "apikey:" + keyName,
		Scopes:   scopes,
		IsActive: isActive,
		KeyID:    keyID,
	}
	if data, err := json.Marshal(ci); err == nil {
		p.Redis.Set(r.Context(), cacheKey, data, apiKeyCacheTTL)
	}

	if !isActive {
		return nil, errors.New("API key is revoked")
	}
	if !hasRequiredScopes(scopes, route.Auth.Scopes) {
		return nil, errors.New("insufficient scopes")
	}

	go p.updateLastUsed(keyID)
	return &Identity{UserID: ci.UserID, Scopes: scopes}, nil
}

func (p *APIKeyProvider) updateLastUsed(keyID string) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	p.DB.Exec(ctx, "UPDATE api_keys SET last_used_at = now() WHERE id = $1", keyID)
}

func hashKey(raw string) string {
	sum := sha256.Sum256([]byte(raw))
	return hex.EncodeToString(sum[:])
}