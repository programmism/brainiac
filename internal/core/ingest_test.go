package core

import (
	"context"
	"errors"
	"fmt"
	"iter"
	"strings"
	"testing"
	"time"

	"github.com/programmism/brainiac/internal/plugins"
)

type sliceConn struct{ docs []plugins.RawDoc }

func (c sliceConn) Fetch(context.Context) iter.Seq2[plugins.RawDoc, error] {
	return func(yield func(plugins.RawDoc, error) bool) {
		for _, d := range c.docs {
			if !yield(d, nil) {
				return
			}
		}
	}
}

func (sliceConn) Watch(context.Context) iter.Seq2[plugins.Change, error] {
	return func(func(plugins.Change, error) bool) {}
}

func TestIngestSelectsChunksAndIsIdempotent(t *testing.T) {
	c, pool := newTestCore(t)
	defer pool.Close()
	ctx := context.Background()

	conn := sliceConn{docs: []plugins.RawDoc{
		{Text: "OrderService writes 1200 orders to Postgres and Kafka every minute for durability during peak load.", SourceURI: "doc://a"},
		{Text: "hi", SourceURI: "doc://b"}, // too short → dropped by the selector
	}}

	s1, err := c.Ingest(ctx, conn, IngestOptions{})
	if err != nil {
		t.Fatalf("ingest: %v", err)
	}
	if s1.Docs != 2 {
		t.Errorf("docs = %d, want 2", s1.Docs)
	}
	if s1.Kept < 1 {
		t.Errorf("kept = %d, want >= 1", s1.Kept)
	}
	if s1.Dropped < 1 {
		t.Errorf("dropped = %d, want >= 1 (the 'hi' doc)", s1.Dropped)
	}

	stored := s1.Kept + s1.Queued
	var count int
	if err := pool.QueryRow(ctx, "SELECT count(*) FROM chunks").Scan(&count); err != nil {
		t.Fatalf("count: %v", err)
	}
	if count != stored {
		t.Errorf("stored chunks = %d, want %d", count, stored)
	}

	// Re-ingest: every stored chunk is unchanged → skipped, nothing new kept.
	s2, err := c.Ingest(ctx, conn, IngestOptions{})
	if err != nil {
		t.Fatalf("re-ingest: %v", err)
	}
	if s2.Kept != 0 || s2.Skipped < stored {
		t.Errorf("re-ingest: kept=%d skipped=%d, want kept=0 skipped>=%d", s2.Kept, s2.Skipped, stored)
	}
}

func TestIngestReembedsOnlyLocalRegion(t *testing.T) {
	c, pool := newTestCore(t)
	defer pool.Close()
	ctx := context.Background()

	var sb strings.Builder
	for i := 0; i < 400; i++ {
		fmt.Fprintf(&sb, "Sentence %d: the quick brown fox jumps over the lazy dog by the river. ", i)
	}
	text := sb.String()
	const uri = "doc://big"

	s1, err := c.Ingest(ctx, sliceConn{docs: []plugins.RawDoc{{Text: text, SourceURI: uri}}}, IngestOptions{})
	if err != nil {
		t.Fatalf("ingest v1: %v", err)
	}
	stored := s1.Kept + s1.Queued // both are embedded + stored
	if stored < 8 {
		t.Fatalf("expected many chunks first time, stored=%d", stored)
	}

	// Edit near the very top and re-ingest.
	edited := text[:40] + "INSERTEDWORD " + text[40:]
	s2, err := c.Ingest(ctx, sliceConn{docs: []plugins.RawDoc{{Text: edited, SourceURI: uri}}}, IngestOptions{})
	if err != nil {
		t.Fatalf("ingest v2: %v", err)
	}
	// Content-defined boundaries self-heal: only a few chunks re-embed; the rest
	// are unchanged and skipped.
	if reembedded := s2.Kept + s2.Queued; reembedded > 3 {
		t.Errorf("early edit re-embedded %d chunks; expected <=3 (cascade!)", reembedded)
	}
	if s2.Skipped < stored-3 {
		t.Errorf("only %d chunks skipped; expected most of %d to be unchanged", s2.Skipped, stored)
	}
}

// errConn yields a fetch error at index errAt, then keeps yielding — simulating a
// paginated connector that hits one bad page mid-backfill.
type errConn struct {
	docs  []plugins.RawDoc
	errAt int
}

func (c errConn) Fetch(context.Context) iter.Seq2[plugins.RawDoc, error] {
	return func(yield func(plugins.RawDoc, error) bool) {
		for i, d := range c.docs {
			if i == c.errAt {
				if !yield(plugins.RawDoc{}, errors.New("simulated fetch error")) {
					return
				}
				continue
			}
			if !yield(d, nil) {
				return
			}
		}
	}
}

func (errConn) Watch(context.Context) iter.Seq2[plugins.Change, error] {
	return func(func(plugins.Change, error) bool) {}
}

// A single fetch error is counted and skipped, not fatal — the good docs on
// either side still import (#241).
func TestIngestNonFatalFetchError(t *testing.T) {
	c, pool := newTestCore(t)
	defer pool.Close()
	ctx := context.Background()

	conn := errConn{
		errAt: 1,
		docs: []plugins.RawDoc{
			{Text: "OrderService writes 1200 orders to Postgres for durability during peak load.", SourceURI: "doc://a"},
			{}, // index 1 → yields the fetch error
			{Text: "PaymentGateway retries charges with idempotency keys during peak load.", SourceURI: "doc://b"},
		},
	}
	s, err := c.Ingest(ctx, conn, IngestOptions{})
	if err != nil {
		t.Fatalf("a mid-stream fetch error must not fail the whole ingest: %v", err)
	}
	if s.FetchErrors != 1 {
		t.Errorf("FetchErrors = %d, want 1", s.FetchErrors)
	}
	if s.Docs != 2 {
		t.Errorf("Docs = %d, want 2 (both good docs past the error)", s.Docs)
	}
	if s.Kept < 2 {
		t.Errorf("Kept = %d, want >= 2 (both good docs stored)", s.Kept)
	}
}

func TestIncrementalMtimeSkip(t *testing.T) {
	c, pool := newTestCore(t)
	defer pool.Close()
	ctx := context.Background()

	const uri = "doc://inc"
	body := "OrderService writes 1200 orders to Postgres and Kafka every minute for durability during peak load."
	t1 := time.Date(2026, 7, 1, 0, 0, 0, 0, time.UTC)
	docAt := func(tm time.Time) sliceConn {
		return sliceConn{docs: []plugins.RawDoc{{Text: body, SourceURI: uri, ModifiedAt: &tm}}}
	}

	// First incremental ingest stores chunks and records the sync point.
	s1, err := c.Ingest(ctx, docAt(t1), IngestOptions{Incremental: true})
	if err != nil {
		t.Fatalf("ingest v1: %v", err)
	}
	stored := s1.Kept + s1.Queued
	if stored < 1 || s1.SkippedDocs != 0 {
		t.Fatalf("v1: stored=%d skippedDocs=%d, want stored>=1 skippedDocs=0", stored, s1.SkippedDocs)
	}

	// Re-ingest with the SAME mtime under Incremental → whole doc skipped before
	// chunking (no chunks even counted).
	s2, err := c.Ingest(ctx, docAt(t1), IngestOptions{Incremental: true})
	if err != nil {
		t.Fatalf("ingest v2: %v", err)
	}
	if s2.SkippedDocs != 1 || s2.Chunks != 0 || s2.Kept != 0 {
		t.Fatalf("v2: %+v — want SkippedDocs=1, Chunks=0, Kept=0", s2)
	}

	// Without Incremental, the same mtime does NOT skip — the doc is reconciled
	// (content unchanged → chunks skipped by hash, but the doc is processed).
	s3, err := c.Ingest(ctx, docAt(t1), IngestOptions{})
	if err != nil {
		t.Fatalf("ingest v3: %v", err)
	}
	if s3.SkippedDocs != 0 || s3.Chunks == 0 {
		t.Fatalf("v3: %+v — want SkippedDocs=0 and the doc processed (Chunks>0)", s3)
	}

	// A newer mtime under Incremental processes the doc again (mtime advanced),
	// though its content is unchanged so chunks are skipped by hash.
	s4, err := c.Ingest(ctx, docAt(t1.Add(time.Hour)), IngestOptions{Incremental: true})
	if err != nil {
		t.Fatalf("ingest v4: %v", err)
	}
	if s4.SkippedDocs != 0 || s4.Skipped < stored {
		t.Fatalf("v4: %+v — want SkippedDocs=0 and unchanged chunks skipped by hash", s4)
	}
}
