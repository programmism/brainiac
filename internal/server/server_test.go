package server

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5/middleware"

	"github.com/programmism/brainiac/internal/core"
)

type fakePinger struct{ err error }

func (f fakePinger) Ping(context.Context) error { return f.err }

// staticMatcher is a test PrincipalMatcher: it resolves a token to a principal by
// exact match, ignoring the clock (expiry/revocation are covered in config tests).
type staticMatcher map[string]*core.Principal

func (m staticMatcher) Match(token string, _ time.Time) *core.Principal { return m[token] }

func TestMetricsAndVersion(t *testing.T) {
	h := New(fakePinger{}, nil, nil, Options{})

	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "brainiac_http_request_duration_seconds_count") {
		t.Fatalf("/metrics = %d, body=%q", rec.Code, rec.Body.String())
	}

	code, body := do(t, h, "/healthz")
	if code != http.StatusOK || body["version"] == "" {
		t.Fatalf("healthz version missing: %d %v", code, body)
	}
}

func TestWebUIMounted(t *testing.T) {
	h := New(fakePinger{}, nil, nil, Options{})
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET / = %d, want 200", rec.Code)
	}
	if !bytesContains(rec.Body.Bytes(), "Brainiac") {
		t.Fatal("root did not serve the WebUI")
	}
}

func bytesContains(b []byte, s string) bool {
	return len(b) > 0 && strings.Contains(string(b), s)
}

// The access logger emits one JSON object per request, carrying the chi
// request-id for correlation (#258).
func TestJSONAccessLog(t *testing.T) {
	var buf bytes.Buffer
	f := &jsonLogFormatter{w: &buf}

	req := httptest.NewRequest(http.MethodGet, "/api/search?q=secret", nil)
	req = req.WithContext(context.WithValue(req.Context(), middleware.RequestIDKey, "req-123"))
	entry := f.NewLogEntry(req)
	entry.Write(200, 512, nil, 3*time.Millisecond, nil)

	var rec map[string]any
	if err := json.Unmarshal(bytes.TrimSpace(buf.Bytes()), &rec); err != nil {
		t.Fatalf("access log line is not valid JSON: %v\n%s", err, buf.String())
	}
	if rec["msg"] != "http_request" || rec["method"] != "GET" || rec["status"] != float64(200) {
		t.Errorf("fields wrong: %+v", rec)
	}
	if rec["request_id"] != "req-123" {
		t.Errorf("missing request_id: %+v", rec)
	}
	// The path is logged but never the query (which can carry secrets).
	if rec["path"] != "/api/search" {
		t.Errorf("path = %v, want /api/search (no query)", rec["path"])
	}
	if strings.Contains(buf.String(), "secret") {
		t.Errorf("query leaked into the access log: %s", buf.String())
	}
}

// Per-route metrics label the matched chi pattern and count status codes, so
// /healthz never pollutes the /api p95 and errors are visible (#259).
func TestPerRouteMetrics(t *testing.T) {
	c := core.New(nil, nil, nil)
	h := New(fakePinger{}, nil, c, Options{})

	// A healthy route and a guaranteed 404 (unmatched /api path is JSON 404).
	h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/healthz", nil))
	h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/api/does-not-exist", nil))

	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	body := rec.Body.String()

	if !strings.Contains(body, `brainiac_http_route_duration_seconds_count{route="/healthz"}`) {
		t.Errorf("healthz route latency not recorded:\n%s", body)
	}
	if !strings.Contains(body, `code="404"`) {
		t.Errorf("404 error not counted:\n%s", body)
	}
}
