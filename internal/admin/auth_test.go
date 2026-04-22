// internal/admin/auth_test.go
package admin_test

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/deivi/gateway/internal/admin"
)

const testToken = "test-admin-token-32-bytes-minimum"

func dummyHandler(w http.ResponseWriter, r *http.Request) {
	w.WriteHeader(http.StatusOK)
}

func TestTokenAuth_AllowsValidToken(t *testing.T) {
	handler := admin.TokenAuth(testToken)(http.HandlerFunc(dummyHandler))
	req := httptest.NewRequest("GET", "/gateway/routes", nil)
	req.Header.Set("Authorization", "Bearer "+testToken)
	rec := httptest.NewRecorder()

	handler.ServeHTTP(rec, req)

	assert.Equal(t, http.StatusOK, rec.Code)
}

func TestTokenAuth_RejectsMissingToken(t *testing.T) {
	handler := admin.TokenAuth(testToken)(http.HandlerFunc(dummyHandler))
	req := httptest.NewRequest("GET", "/gateway/routes", nil)
	rec := httptest.NewRecorder()

	handler.ServeHTTP(rec, req)

	assert.Equal(t, http.StatusUnauthorized, rec.Code)
}

func TestTokenAuth_RejectsWrongToken(t *testing.T) {
	handler := admin.TokenAuth(testToken)(http.HandlerFunc(dummyHandler))
	req := httptest.NewRequest("GET", "/gateway/routes", nil)
	req.Header.Set("Authorization", "Bearer wrong-token")
	rec := httptest.NewRecorder()

	handler.ServeHTTP(rec, req)

	assert.Equal(t, http.StatusUnauthorized, rec.Code)
}

func TestTokenAuth_RejectsMalformedHeader(t *testing.T) {
	handler := admin.TokenAuth(testToken)(http.HandlerFunc(dummyHandler))
	req := httptest.NewRequest("GET", "/gateway/routes", nil)
	req.Header.Set("Authorization", "NotBearer "+testToken)
	rec := httptest.NewRecorder()

	handler.ServeHTTP(rec, req)

	assert.Equal(t, http.StatusUnauthorized, rec.Code)
}

func TestTokenAuth_ExemptsHealthz(t *testing.T) {
	handler := admin.TokenAuth(testToken)(http.HandlerFunc(dummyHandler))
	req := httptest.NewRequest("GET", "/healthz", nil)
	// No Authorization header
	rec := httptest.NewRecorder()

	handler.ServeHTTP(rec, req)

	assert.Equal(t, http.StatusOK, rec.Code)
}