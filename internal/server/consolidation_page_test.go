// Pagination errors return a client error before querying the graph.

package server

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/programmism/brainiac/internal/core"
)

func TestConsolidationRejectsInvalidPage(t *testing.T) {
	handler := New(nil, nil, &core.Core{}, Options{})
	for _, query := range []string{"limit=", "limit=large", "limit=-1", "limit=101", "offset=-1", "offset=9999999999999999999999"} {
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/api/consolidate?"+query, nil))
		if response.Code != http.StatusBadRequest {
			t.Errorf("%s: status = %d, want 400", query, response.Code)
		}
	}
}
