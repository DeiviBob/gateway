// internal/pipeline/routematch_test.go
package pipeline_test

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/deivi/gateway/internal/pipeline"
	"github.com/deivi/gateway/internal/pipeline/testutil"
	"github.com/deivi/gateway/internal/store"
)

func buildTable(routes []store.Route) *store.RouteTable {
	table := store.NewRouteTable()
	table.Rebuild(routes)
	return table
}

func TestRouteMatch_MatchesExactPath(t *testing.T) {
	table := buildTable([]store.Route{
		*testutil.RouteWith(testutil.WithPath("/api/v1/users")),
	})

	mw := pipeline.RouteMatch(table)
	ctx, rec := testutil.NewContext("GET", "/api/v1/users")

	mw(ctx, func() {})

	require.NotNil(t, ctx.Route)
	assert.Equal(t, "/api/v1/users", ctx.Route.PathPattern)
	assert.Equal(t, http.StatusOK, rec.Code)
}

func TestRouteMatch_LongestPrefixWins(t *testing.T) {
	table := buildTable([]store.Route{
		*testutil.RouteWith(testutil.WithPath("/api/v1/users")),
		*testutil.RouteWith(testutil.WithPath("/api/v1/users/admin")),
	})

	mw := pipeline.RouteMatch(table)
	ctx, _ := testutil.NewContext("GET", "/api/v1/users/admin/settings")
	mw(ctx, func() {})

	require.NotNil(t, ctx.Route)
	assert.Equal(t, "/api/v1/users/admin", ctx.Route.PathPattern,
		"longer prefix should win")
}

func TestRouteMatch_Returns404WhenNoMatch(t *testing.T) {
	table := buildTable([]store.Route{
		*testutil.RouteWith(testutil.WithPath("/api/v1/users")),
	})

	mw := pipeline.RouteMatch(table)
	ctx, rec := testutil.NewContext("GET", "/api/v1/orders")
	mw(ctx, func() {})

	assert.Equal(t, http.StatusNotFound, rec.Code)
	assert.True(t, ctx.Aborted)
}

func TestRouteMatch_RejectsDisallowedMethod(t *testing.T) {
	table := buildTable([]store.Route{
		*testutil.RouteWith(
			testutil.WithPath("/api/v1/users"),
			testutil.WithMethods("GET", "POST"),
		),
	})

	mw := pipeline.RouteMatch(table)
	ctx, rec := testutil.NewContext("DELETE", "/api/v1/users")
	mw(ctx, func() {})

	assert.Equal(t, http.StatusNotFound, rec.Code)
	assert.True(t, ctx.Aborted)
}

func TestRouteMatch_AllowsAllMethodsWhenEmpty(t *testing.T) {
	table := buildTable([]store.Route{
		*testutil.RouteWith(
			testutil.WithPath("/api/v1/users"),
			testutil.WithMethods(), // empty = all allowed
		),
	})

	for _, method := range []string{"GET", "POST", "PUT", "DELETE", "PATCH"} {
		t.Run(method, func(t *testing.T) {
			mw := pipeline.RouteMatch(table)
			ctx, _ := testutil.NewContext(method, "/api/v1/users")
			mw(ctx, func() {})
			assert.NotNil(t, ctx.Route)
		})
	}
}