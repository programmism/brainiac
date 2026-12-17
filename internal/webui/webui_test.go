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
		{"/", `<script src="/browse.js"></script>`},
		{"/", `data-tab="browse"`},
		{"/browse.js", "async function openNode"},
		{"/browse.js", "function leaveNode"},
		{"/", `<script src="/capture.js"></script>`},
		{"/", `data-tab="capture"`},
		{"/capture.js", "async function doRemember"},
		{"/capture.js", "async function doLink"},
	} {
		resp := httptest.NewRecorder()
		handler.ServeHTTP(resp, httptest.NewRequest(http.MethodGet, asset.path, nil))
		if resp.Code != http.StatusOK || !strings.Contains(resp.Body.String(), asset.want) {
			t.Errorf("%s: status = %d, want HTTP 200 and %q", asset.path, resp.Code, asset.want)
		}
	}
}
