// Tests for the auth gates: hard isolation, Layer-1 reads, and the MCP bearer gate.

package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/programmism/brainiac/internal/core"
	"github.com/programmism/brainiac/internal/mcpserver"
)

// Under Layer 2 hard isolation every /api call — reads included — needs a valid
// principal token; the 401 short-circuits in middleware before any handler/DB, so
// this needs no database (#120).
func TestHardIsolationGatesReads(t *testing.T) {
	c := core.New(nil, nil, nil)
	matcher := staticMatcher{"good": {Name: "a", Read: []string{"a"}, Write: "a"}}
	h := New(fakePinger{}, nil, c, Options{Auth: matcher})

	for _, tc := range []struct {
		name, path, auth string
	}{
		{"read no token", "/api/search?q=x", ""},
		{"read wrong token", "/api/search?q=x", "Bearer nope"},
		{"graph no token", "/api/graph", ""},
	} {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, tc.path, nil)
		if tc.auth != "" {
			req.Header.Set("Authorization", tc.auth)
		}
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("%s: got %d, want 401", tc.name, rec.Code)
		}
	}

	// Capabilities stays public under isolation and advertises that auth is
	// required, so the WebUI can prompt for a token before it has one.
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/capabilities", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("capabilities must stay public: got %d", rec.Code)
	}
	var caps map[string]bool
	if err := json.Unmarshal(rec.Body.Bytes(), &caps); err != nil {
		t.Fatalf("caps decode: %v", err)
	}
	if !caps["auth_required"] {
		t.Fatalf("capabilities should report auth_required under isolation: %v", caps)
	}
}

// With no principals configured, reads stay open (Layer 1 unchanged).
func TestLayer1ReadsStayOpen(t *testing.T) {
	c := core.New(nil, nil, nil)
	h := New(fakePinger{}, nil, c, Options{})
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/capabilities", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("Layer 1 capabilities = %d, want 200 (open)", rec.Code)
	}
}

func do(t *testing.T, h http.Handler, path string) (int, map[string]string) {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, path, nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	var body map[string]string
	_ = json.Unmarshal(rec.Body.Bytes(), &body)
	return rec.Code, body
}

// TestMCPHTTPEndpointBearerGate verifies the opt-in /mcp streamable endpoint is
// mounted behind the AuthToken bearer gate (#440): unauthenticated calls are 401,
// and a valid token gets past auth into the MCP handler (which answers initialize).
func TestMCPHTTPEndpointBearerGate(t *testing.T) {
	c := core.New(nil, nil, nil) // initialize handshake needs no DB
	mcpSrv := mcpserver.New(c, mcpserver.Options{})
	mcpH := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return mcpSrv }, nil)
	h := New(fakePinger{}, nil, c, Options{AuthToken: "test-token", MCP: mcpH})

	const initReq = `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2024-11-05","capabilities":{},"clientInfo":{"name":"t","version":"0"}}}`
	newReq := func(token string) *http.Request {
		r := httptest.NewRequest(http.MethodPost, "/mcp", strings.NewReader(initReq))
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("Accept", "application/json, text/event-stream")
		if token != "" {
			r.Header.Set("Authorization", "Bearer "+token)
		}
		return r
	}

	// No token → 401, and the MCP handler must not run.
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, newReq(""))
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated /mcp: got %d, want 401", rec.Code)
	}

	// Wrong token → 401.
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, newReq("nope"))
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("bad-token /mcp: got %d, want 401", rec.Code)
	}

	// Valid token → past the gate; the MCP handler answers initialize (200 with
	// the server info), not a 401.
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, newReq("test-token"))
	if rec.Code == http.StatusUnauthorized {
		t.Fatalf("authed /mcp: got 401, want past the bearer gate")
	}
	if rec.Code != http.StatusOK {
		t.Fatalf("authed /mcp initialize: got %d, want 200; body=%s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), "serverInfo") {
		t.Fatalf("initialize response missing serverInfo: %s", rec.Body.String())
	}
}

// TestMCPHTTPEndpointNotMountedByDefault: with no MCP handler in Options, /mcp is
// not a route — it falls through to the WebUI catch-all (not a 401/200 MCP reply).
func TestMCPHTTPEndpointNotMountedByDefault(t *testing.T) {
	h := New(fakePinger{}, nil, core.New(nil, nil, nil), Options{AuthToken: "test-token"})
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/mcp", strings.NewReader("{}")))
	if rec.Code == http.StatusUnauthorized {
		t.Fatalf("/mcp should not be gated (not mounted) when Options.MCP is nil, got 401")
	}
}
