// internal/store/route_table.go
package store

import (
	"strings"
	"sync"
	"time"
)

// RouteTable is a thread-safe in-memory route registry.
//
// Reads are lock-free via RLock — thousands of concurrent requests
// can match routes simultaneously without blocking each other.
//
// Writes (Rebuild) briefly swap the whole slice under a full Lock.
// This happens only on service registration or admin changes — rare.
type RouteTable struct {
	mu     sync.RWMutex
	routes []Route
}

func NewRouteTable() *RouteTable {
	return &RouteTable{}
}

// Rebuild atomically replaces all routes.
// Safe to call from the registry service whenever routes change.
func (rt *RouteTable) Rebuild(routes []Route) {
	rt.mu.Lock()
	defer rt.mu.Unlock()
	// Copy the slice so the caller can't mutate it after the fact
	cp := make([]Route, len(routes))
	copy(cp, routes)
	rt.routes = cp
}

// Match finds the most specific route for the given path and method.
// "Most specific" = longest matching prefix.
//
// Example:
//
//	routes: ["/api/v1/users", "/api/v1/users/admin"]
//	path:	 "/api/v1/users/admin/settings"
//	result: "/api/v1/users/admin" wins — it's longer
// Match finds the best route for the given path and method.
// If multiple routes match (e.g. v1 and v2 of the same path),
// weighted random selection is used — Weight=90 means 90% of traffic.
func (rt *RouteTable) Match(path, method string) (*Route, bool) {
	rt.mu.RLock()
	defer rt.mu.RUnlock()

	// Collect all matching routes
	var candidates []*Route
	bestLen := -1

	for i := range rt.routes {
		r := &rt.routes[i]
		if !r.allowsMethod(method) {
			continue
		}
		prefix := staticPrefix(r.PathPattern)
		if strings.HasPrefix(path, prefix) && len(prefix) >= bestLen {
			if len(prefix) > bestLen {
				// Longer prefix — reset candidates
				candidates = candidates[:0]
				bestLen = len(prefix)
			}
			candidates = append(candidates, r)
		}
	}

	if len(candidates) == 0 {
		return nil, false
	}
	if len(candidates) == 1 {
		return candidates[0], true
	}

	// Multiple candidates (canary) — weighted random selection
	return weightedSelect(candidates), true
}

// weightedSelect picks a route proportional to its Weight field.
func weightedSelect(candidates []*Route) *Route {
	total := 0
	for _, r := range candidates {
		total += r.Weight
	}
	if total == 0 {
		return candidates[0]
	}

	// Use current nanosecond as simple random source
	// For production use math/rand with a seeded source
	n := int(time.Now().UnixNano() % int64(total))
	for _, r := range candidates {
		n -= r.Weight
		if n < 0 {
			return r
		}
	}
	return candidates[len(candidates)-1]
}

// AllRoutes returns a snapshot of all current routes.
// Used by the admin handler to display the registry.
func (rt *RouteTable) AllRoutes() []Route {
	rt.mu.RLock()
	defer rt.mu.RUnlock()
	cp := make([]Route, len(rt.routes))
	copy(cp, rt.routes)
	return cp
}

// staticPrefix extracts the non-parameterized prefix from a pattern.
// "/api/v1/users/{id}/orders" → "/api/v1/users/"
// "/api/v1/users" → "/api/v1/users"
func staticPrefix(pattern string) string {
	if idx := strings.IndexByte(pattern, '{'); idx != -1 {
		return pattern[:idx]
	}
	return pattern
}

func (r *Route) allowsMethod(method string) bool {
	if len(r.AllowedMethods) == 0 {
		return true // no restriction
	}
	for _, m := range r.AllowedMethods {
		if strings.EqualFold(m, method) {
			return true
		}
	}
	return false
}
