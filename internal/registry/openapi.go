// internal/registry/openapi.go
package registry

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
)

// OpenAPISpec is a minimal representation of an OpenAPI 3.x document.
// We only parse what the gateway needs — ignoring the rest.
type OpenAPISpec struct {
	Info  struct{ Version string } `json:"info"`
	Paths map[string]PathItem      `json:"paths"`
}

type PathItem map[string]Operation // key = "get", "post", etc.

type Operation struct {
	XGatewayAuth      string   `json:"x-gateway-auth"`       // "jwt", "none", "apikey"
	XGatewayScopes    []string `json:"x-gateway-scopes"`     // ["read:users"]
	XGatewayRateLimit int      `json:"x-gateway-rate-limit"` // requests per minute
	XGatewayTimeout   int      `json:"x-gateway-timeout"`    // milliseconds
	XGatewayFilters   []struct {
		Name string            `json:"name"`
		Args map[string]string `json:"args"`
	} `json:"x-gateway-filters"`
}

// FetchSpec downloads and parses the OpenAPI spec from the service.
func FetchSpec(serviceURL string) (*OpenAPISpec, error) {
	url := strings.TrimRight(serviceURL, "/") + "/openapi.json"
	resp, err := http.Get(url)
	if err != nil {
		return nil, fmt.Errorf("fetch spec from %s: %w", url, err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("spec endpoint returned %d", resp.StatusCode)
	}

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("read spec body: %w", err)
	}

	var spec OpenAPISpec
	if err := json.Unmarshal(body, &spec); err != nil {
		return nil, fmt.Errorf("parse spec: %w", err)
	}
	return &spec, nil
}
