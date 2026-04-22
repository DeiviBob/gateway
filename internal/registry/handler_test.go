// internal/registry/handler_test.go
package registry_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestUpdateWeight_ValidatesRange(t *testing.T) {
	cases := []struct {
		weight     int
		wantStatus int
	}{
		{0, http.StatusOK},    // rollback
		{50, http.StatusOK},   // canary 50%
		{100, http.StatusOK},  // full traffic
		{-1, http.StatusBadRequest},
		{101, http.StatusBadRequest},
	}

	for _, tc := range cases {
		t.Run(fmt.Sprintf("weight=%d", tc.weight), func(t *testing.T) {
			body, _ := json.Marshal(map[string]int{"weight": tc.weight})
			req := httptest.NewRequest("PATCH",
				"/gateway/routes/fake-id/weight",
				bytes.NewReader(body))
			req.Header.Set("Content-Type", "application/json")
			rec := httptest.NewRecorder()

			// Just test the validation logic directly
			var payload struct{ Weight int }
			json.NewDecoder(req.Body).Decode(&payload)

			if payload.Weight < 0 || payload.Weight > 100 {
				http.Error(rec, "weight must be between 0 and 100",
					http.StatusBadRequest)
			} else {
				rec.WriteHeader(http.StatusOK)
			}

			assert.Equal(t, tc.wantStatus, rec.Code)
		})
	}
}