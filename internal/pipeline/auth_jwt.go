// internal/pipeline/auth_jwt.go
package pipeline

import (
    "errors"
    "net/http"
    "strings"

    "github.com/golang-jwt/jwt/v5"
    "github.com/deivi/gateway/internal/store"
)

type JWTProvider struct {
    Secret []byte
}

func (p *JWTProvider) Validate(r *http.Request, route *store.Route) (*Identity, error) {
    raw, err := extractBearer(r)
    if err != nil {
        return nil, err
    }

    claims := &gatewayClaims{}
    _, err = jwt.ParseWithClaims(raw, claims, func(t *jwt.Token) (any, error) {
        if _, ok := t.Method.(*jwt.SigningMethodHMAC); !ok {
            return nil, errors.New("unexpected signing method")
        }
        return p.Secret, nil
    })
    if err != nil {
        return nil, errors.New("invalid token")
    }

    if !hasRequiredScopes(claims.Scopes, route.Auth.Scopes) {
        return nil, errors.New("insufficient scopes")
    }

    return &Identity{
        UserID: claims.Subject,
        Scopes: claims.Scopes,
    }, nil
}

type gatewayClaims struct {
    jwt.RegisteredClaims
    Scopes []string `json:"scopes"`
}

func extractBearer(r *http.Request) (string, error) {
    h := r.Header.Get("Authorization")
    if h == "" {
        return "", errors.New("missing Authorization header")
    }
    parts := strings.SplitN(h, " ", 2)
    if len(parts) != 2 || !strings.EqualFold(parts[0], "bearer") {
        return "", errors.New("expected 'Bearer <token>'")
    }
    return parts[1], nil
}

func hasRequiredScopes(have, required []string) bool {
    if len(required) == 0 {
        return true
    }
    haveSet := make(map[string]struct{}, len(have))
    for _, s := range have {
        haveSet[s] = struct{}{}
    }
    for _, s := range required {
        if _, ok := haveSet[s]; !ok {
            return false
        }
    }
    return true
}