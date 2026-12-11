package webui

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestServesIndex(t *testing.T) {
	handler := Handler()
	for _, asset := range []struct{ path, want string }{
		{"/", `<script src="/consolidation.js"></script>`},
		{"/consolidation.js", "async function doConsolidate"},
	} {
		resp := httptest.NewRecorder()
		handler.ServeHTTP(resp, httptest.NewRequest(http.MethodGet, asset.path, nil))
		if resp.Code != http.StatusOK || !strings.Contains(resp.Body.String(), asset.want) {
			t.Errorf("%s: status = %d, want HTTP 200 and %q", asset.path, resp.Code, asset.want)
		}
	}
}
