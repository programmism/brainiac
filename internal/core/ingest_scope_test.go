// Ingest tests for project scoping, text ingestion and provenance on recall.

package core

import (
	"context"
	"strings"
	"testing"

	"github.com/programmism/brainiac/internal/plugins"
)

func TestSearchLensScopesByProject(t *testing.T) {
	c, pool := newTestCore(t)
	defer pool.Close()
	ctx := context.Background()

	// Same distinctive text ingested under two projects.
	const body = "PaymentGateway retries charges with idempotency keys during peak load."
	if _, err := c.IngestText(ctx, "doc://alpha", body, "alpha"); err != nil {
		t.Fatalf("ingest alpha: %v", err)
	}
	if _, err := c.IngestText(ctx, "doc://beta", body, "beta"); err != nil {
		t.Fatalf("ingest beta: %v", err)
	}
	// And a universal (global) doc.
	if _, err := c.IngestText(ctx, "doc://global", body, ""); err != nil {
		t.Fatalf("ingest global: %v", err)
	}

	// Lens for alpha sees alpha + global, not beta.
	hits, err := c.Search(ctx, body, 10, "alpha", false)
	if err != nil {
		t.Fatalf("search alpha: %v", err)
	}
	got := map[string]bool{}
	for _, h := range hits {
		got[h.SourceURI] = true
	}
	if !got["doc://alpha"] || !got["doc://global"] {
		t.Fatalf("alpha lens should include alpha + global: %v", got)
	}
	if got["doc://beta"] {
		t.Fatalf("alpha lens must not include beta: %v", got)
	}

	// No project → spans all scopes.
	all, err := c.Search(ctx, body, 10, "", false)
	if err != nil {
		t.Fatalf("search all: %v", err)
	}
	allGot := map[string]bool{}
	for _, h := range all {
		allGot[h.SourceURI] = true
	}
	if !allGot["doc://alpha"] || !allGot["doc://beta"] || !allGot["doc://global"] {
		t.Fatalf("no-project search should span all: %v", allGot)
	}
}

func TestIngestText(t *testing.T) {
	c, pool := newTestCore(t)
	defer pool.Close()
	ctx := context.Background()

	const uri = "notion://team-wiki"
	st, err := c.IngestText(ctx, uri, "OrderService streams events to Kafka for durability and audit.", "")
	if err != nil {
		t.Fatalf("ingest text: %v", err)
	}
	if st.Docs != 1 || st.Kept < 1 {
		t.Fatalf("ingest text stats: %+v", st)
	}

	// Editing the same source reconciles (old replaced, not accumulated).
	st2, err := c.IngestText(ctx, uri, "OrderService streams events to RabbitMQ now for throughput reasons.", "")
	if err != nil {
		t.Fatalf("re-ingest text: %v", err)
	}
	if st2.Deleted < 1 || st2.Kept < 1 {
		t.Fatalf("edit reconcile stats: %+v", st2)
	}
	var count int
	if err := pool.QueryRow(ctx, "SELECT count(*) FROM chunks WHERE source_uri=$1", uri).Scan(&count); err != nil {
		t.Fatalf("count: %v", err)
	}
	if count != 1 {
		t.Fatalf("chunks for %s = %d, want 1", uri, count)
	}

	if _, err := c.IngestText(ctx, "", "x", ""); err == nil {
		t.Error("empty source_uri should error")
	}
}

func TestIngestActualizesEditedDoc(t *testing.T) {
	c, pool := newTestCore(t)
	defer pool.Close()
	ctx := context.Background()

	const uri = "doc://x"
	v1 := sliceConn{docs: []plugins.RawDoc{{Text: "OrderService writes 1200 orders to Postgres for durability.", SourceURI: uri}}}
	if _, err := c.Ingest(ctx, v1, IngestOptions{}); err != nil {
		t.Fatalf("ingest v1: %v", err)
	}

	// Edit the same source: old content must be replaced, not accumulated.
	v2 := sliceConn{docs: []plugins.RawDoc{{Text: "OrderService now writes 1200 orders to Kafka instead for throughput.", SourceURI: uri}}}
	s2, err := c.Ingest(ctx, v2, IngestOptions{})
	if err != nil {
		t.Fatalf("ingest v2: %v", err)
	}
	if s2.Deleted < 1 || s2.Kept < 1 {
		t.Fatalf("edit reconcile: deleted=%d kept=%d, want deleted>=1 kept>=1", s2.Deleted, s2.Kept)
	}

	// Exactly the new content remains for this source; the old chunk is gone.
	var count int
	if err := pool.QueryRow(ctx, "SELECT count(*) FROM chunks WHERE source_uri=$1", uri).Scan(&count); err != nil {
		t.Fatalf("count: %v", err)
	}
	if count != 1 {
		t.Fatalf("chunks for %s = %d, want 1 (stale replaced)", uri, count)
	}
	var text string
	if err := pool.QueryRow(ctx, "SELECT text FROM chunks WHERE source_uri=$1", uri).Scan(&text); err != nil {
		t.Fatalf("text: %v", err)
	}
	if !strings.Contains(text, "Kafka") {
		t.Fatalf("remaining chunk should be the edited (Kafka) text, got %q", text)
	}
}

func TestRecallScopeProvenance(t *testing.T) {
	c, pool := newTestCore(t)
	defer pool.Close()
	ctx := context.Background()

	const body = "PaymentGateway retries charges with idempotency keys during peak load."
	if _, err := c.IngestText(ctx, "doc://alpha", body, "alpha"); err != nil {
		t.Fatalf("ingest alpha: %v", err)
	}
	if _, err := c.IngestText(ctx, "doc://global", body, ""); err != nil {
		t.Fatalf("ingest global: %v", err)
	}

	// Search under alpha: hits carry a scope label — alpha's own vs the global doc.
	hits, err := c.Search(ctx, body, 10, "alpha", false)
	if err != nil {
		t.Fatalf("search alpha: %v", err)
	}
	scopes := map[string]string{}
	for _, h := range hits {
		scopes[h.SourceURI] = h.Scope
	}
	if scopes["doc://alpha"] != "project:alpha" {
		t.Errorf("alpha hit scope = %q, want project:alpha", scopes["doc://alpha"])
	}
	if scopes["doc://global"] != "global" {
		t.Errorf("global hit scope = %q, want global", scopes["doc://global"])
	}

	// Recall against a project with no content: everything returned is global, so
	// it must be flagged as a fallback (#143).
	empty, err := c.Recall(ctx, body, "neznaika")
	if err != nil {
		t.Fatalf("recall neznaika: %v", err)
	}
	if empty.Scope != "project:neznaika" {
		t.Errorf("recall scope = %q, want project:neznaika", empty.Scope)
	}
	if len(empty.Chunks) == 0 {
		t.Fatal("expected global fallback chunks, got none")
	}
	if !empty.ScopeFallback {
		t.Error("recall against empty project returning only global should set ScopeFallback")
	}

	// Recall against a project that has content: not a fallback.
	got, err := c.Recall(ctx, body, "alpha")
	if err != nil {
		t.Fatalf("recall alpha: %v", err)
	}
	if got.ScopeFallback {
		t.Error("recall with in-project results must not flag fallback")
	}
}
