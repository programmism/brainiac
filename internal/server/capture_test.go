// POST /api/remember and /api/link: the write gate, the refusals a form hits,
// and the duplicate candidates a person must answer (#491).

package server

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"

	"github.com/programmism/brainiac/internal/core"
	"github.com/programmism/brainiac/internal/plugins/density"
	"github.com/programmism/brainiac/internal/store"
)

// postJSON sends a body with the bearer token unless token is empty.
func postJSON(t *testing.T, url, token string, body, out any) int {
	t.Helper()
	raw, err := json.Marshal(body)
	if err != nil {
		t.Fatalf("encode: %v", err)
	}
	req, err := http.NewRequest(http.MethodPost, url, bytes.NewReader(raw)) //nolint:noctx // test
	if err != nil {
		t.Fatalf("request: %v", err)
	}
	req.Header.Set("Content-Type", "application/json")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("POST %s: %v", url, err)
	}
	defer func() { _ = resp.Body.Close() }()
	if out != nil {
		raw, _ := io.ReadAll(resp.Body)
		if err := json.Unmarshal(raw, out); err != nil {
			t.Fatalf("decode %s: %v (%s)", url, err, raw)
		}
	}
	return resp.StatusCode
}

func captureServer(t *testing.T) (*httptest.Server, *core.Core, context.Context) {
	t.Helper()
	dsn := os.Getenv("DATABASE_URL")
	if dsn == "" {
		t.Skip("DATABASE_URL not set; skipping REST API test")
	}
	ctx := context.Background()
	pool, err := store.Connect(ctx, dsn)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	t.Cleanup(pool.Close)
	if err := store.Migrate(ctx, pool); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	if _, err := pool.Exec(ctx, "TRUNCATE edges, nodes, chunks, namespace_usage CASCADE"); err != nil {
		t.Fatalf("truncate: %v", err)
	}
	c := core.New(pool, fakeEmbedder{}, density.New())
	srv := httptest.NewServer(New(pool, nil, c, Options{Writable: true, AuthToken: "test-token"}))
	t.Cleanup(srv.Close)
	return srv, c, ctx
}

type rememberReply struct {
	NodeID        string `json:"node_id"`
	CanonicalName string `json:"canonical_name"`
	Created       bool   `json:"created"`
	Duplicates    []struct {
		CanonicalName string `json:"canonical_name"`
		Scope         string `json:"scope"`
		Reason        string `json:"reason"`
	} `json:"duplicates"`
}

func TestAPIRememberCreatesAndFlagsDuplicates(t *testing.T) {
	srv, _, _ := captureServer(t)

	var first rememberReply
	code := postJSON(t, srv.URL+"/api/remember", "test-token", map[string]any{
		"canonical_name": "Quarterly Ledger", "type": "datastore",
		"summary": "the ledger both teams post to", "project": "alpha",
	}, &first)
	if code != http.StatusOK || !first.Created || first.NodeID == "" {
		t.Fatalf("remember = %d %+v", code, first)
	}

	// The same name again is idempotent: matched, not created twice.
	var again rememberReply
	if code := postJSON(t, srv.URL+"/api/remember", "test-token", map[string]any{
		"canonical_name": "Quarterly Ledger", "project": "alpha",
	}, &again); code != http.StatusOK || again.Created || again.NodeID != first.NodeID {
		t.Fatalf("repeat remember = %d %+v", code, again)
	}

	// A near-name in the same project comes back as a candidate to answer,
	// never as a silent merge.
	var near rememberReply
	if code := postJSON(t, srv.URL+"/api/remember", "test-token", map[string]any{
		"canonical_name": "quarterly-ledger", "project": "alpha",
	}, &near); code != http.StatusOK {
		t.Fatalf("near remember = %d", code)
	}
	if !near.Created || len(near.Duplicates) == 0 {
		t.Fatalf("near-name must be stored and flagged: %+v", near)
	}
	if near.Duplicates[0].CanonicalName != "Quarterly Ledger" || near.Duplicates[0].Scope != "project:alpha" {
		t.Fatalf("duplicate candidate = %+v", near.Duplicates[0])
	}
}

func TestAPILinkWritesAndRefuses(t *testing.T) {
	srv, c, ctx := captureServer(t)

	var reply struct {
		EdgeID string `json:"edge_id"`
		Type   string `json:"type"`
	}
	code := postJSON(t, srv.URL+"/api/link", "test-token", map[string]any{
		"from": "Beta Reconciler", "type": "writes-to", "to": "Quarterly Ledger",
		"why": "beta posts its reconciliation batch there", "project": "beta",
		"source_uri": "https://example.invalid/pr/1",
	}, &reply)
	if code != http.StatusOK || reply.EdgeID == "" {
		t.Fatalf("link = %d %+v", code, reply)
	}
	if reply.Type != "writes_to" {
		t.Fatalf("type not normalized: %q", reply.Type)
	}

	// Both endpoints were created in the project, and the edge carries the
	// author the server fills in when the form names nobody.
	det, err := c.GetNode(ctx, "", "Beta Reconciler", "beta")
	if err != nil || det == nil {
		t.Fatalf("endpoint not created: %v", err)
	}
	if len(det.Edges) != 1 || det.Edges[0].Edge.Author != webuiAuthor {
		t.Fatalf("edge = %+v", det.Edges)
	}

	for _, bad := range []struct {
		name string
		body map[string]any
	}{
		{"no why", map[string]any{"from": "A", "type": "depends_on", "to": "B"}},
		{"no to", map[string]any{"from": "A", "type": "depends_on", "why": "x"}},
		{"reserved verb", map[string]any{"from": "A", "type": "supersedes", "to": "B", "why": "x"}},
		{"bad discriminator", map[string]any{
			"from": "A", "type": "depends_on", "to": "B", "why": "x",
			"discriminators": map[string]string{"env": "prod;stg"},
		}},
	} {
		if code := postJSON(t, srv.URL+"/api/link", "test-token", bad.body, nil); code != http.StatusBadRequest {
			t.Fatalf("%s = %d, want 400", bad.name, code)
		}
	}
}

func TestAPIRememberRefusesAnEmptyName(t *testing.T) {
	srv, _, _ := captureServer(t)
	if code := postJSON(t, srv.URL+"/api/remember", "test-token", map[string]any{"type": "service"}, nil); code != http.StatusBadRequest {
		t.Fatalf("nameless remember = %d, want 400", code)
	}
}

func TestAPICaptureNeedsTheToken(t *testing.T) {
	srv, _, _ := captureServer(t)
	for _, path := range []string{"/api/remember", "/api/link"} {
		if code := postJSON(t, srv.URL+path, "", map[string]any{"canonical_name": "X"}, nil); code != http.StatusUnauthorized {
			t.Fatalf("%s without token = %d, want 401", path, code)
		}
	}
}

func TestAPICaptureUnmountedOnReadOnlyDeploy(t *testing.T) {
	srv := httptest.NewServer(New(fakePinger{}, nil, core.New(nil, nil, nil), Options{}))
	defer srv.Close()
	for _, path := range []string{"/api/remember", "/api/link"} {
		var body struct {
			Error string `json:"error"`
		}
		if code := postJSON(t, srv.URL+path, "", map[string]any{"canonical_name": "X"}, &body); code != http.StatusNotFound {
			t.Fatalf("%s on a read-only deploy = %d, want 404", path, code)
		}
		if body.Error == "" {
			t.Fatalf("%s: a 404 must still be JSON the WebUI can read", path)
		}
	}
}
