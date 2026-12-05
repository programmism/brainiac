// Ingest tests for dry runs, progress reporting and passage provenance.

package core

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/programmism/brainiac/internal/plugins"
)

func TestIngestDryRun(t *testing.T) {
	c, pool := newTestCore(t)
	defer pool.Close()
	ctx := context.Background()

	conn := sliceConn{docs: []plugins.RawDoc{
		{Text: "OrderService writes 1200 orders to Postgres and Kafka every minute for durability during peak load.", SourceURI: "doc://dry"},
	}}

	dry, err := c.Ingest(ctx, conn, IngestOptions{DryRun: true})
	if err != nil {
		t.Fatalf("dry run: %v", err)
	}
	if dry.Kept < 1 {
		t.Fatalf("dry run should report kept>=1: %+v", dry)
	}

	var count int
	if err := pool.QueryRow(ctx, "SELECT count(*) FROM chunks WHERE source_uri='doc://dry'").Scan(&count); err != nil {
		t.Fatalf("count: %v", err)
	}
	if count != 0 {
		t.Fatalf("dry run must not write, but %d chunks were stored", count)
	}

	// A real ingest of the same input matches what the dry run predicted.
	live, err := c.Ingest(ctx, conn, IngestOptions{})
	if err != nil {
		t.Fatalf("live ingest: %v", err)
	}
	if live.Kept != dry.Kept || live.Queued != dry.Queued || live.Dropped != dry.Dropped {
		t.Fatalf("dry-run prediction != real: dry=%+v live=%+v", dry, live)
	}
	if err := pool.QueryRow(ctx, "SELECT count(*) FROM chunks WHERE source_uri='doc://dry'").Scan(&count); err != nil {
		t.Fatalf("count: %v", err)
	}
	if count != live.Kept+live.Queued {
		t.Fatalf("stored=%d, want %d", count, live.Kept+live.Queued)
	}
}

func TestIngestProgressReported(t *testing.T) {
	c, pool := newTestCore(t)
	defer pool.Close()
	ctx := context.Background()

	var sb strings.Builder
	for i := 0; i < 1500; i++ {
		fmt.Fprintf(&sb, "Sentence %d: the quick brown fox jumps over the lazy dog by the river. ", i)
	}

	var calls, lastEmbedded, toEmbed int
	monotonic, prev := true, -1
	opts := IngestOptions{OnProgress: func(p IngestProgress) {
		calls++
		if p.Embedded < prev {
			monotonic = false
		}
		prev = p.Embedded
		lastEmbedded, toEmbed = p.Embedded, p.ToEmbed
	}}
	if _, err := c.Ingest(ctx, sliceConn{docs: []plugins.RawDoc{{Text: sb.String(), SourceURI: "doc://prog"}}}, opts); err != nil {
		t.Fatalf("ingest: %v", err)
	}
	if calls < 2 {
		t.Fatalf("expected multiple progress callbacks, got %d", calls)
	}
	if toEmbed == 0 || lastEmbedded != toEmbed {
		t.Fatalf("final progress should reach ToEmbed: embedded=%d toEmbed=%d", lastEmbedded, toEmbed)
	}
	if !monotonic {
		t.Fatal("Embedded should be non-decreasing across callbacks")
	}
}

// Ingest stamps each chunk with passage-level provenance — a char offset and the
// nearest preceding Markdown heading (#243).
func TestIngestStampsPassageProvenance(t *testing.T) {
	c, pool := newTestCore(t)
	defer pool.Close()
	ctx := context.Background()

	var sb strings.Builder
	sb.WriteString("# Order pipeline\n\n")
	for i := 0; i < 80; i++ {
		fmt.Fprintf(&sb, "OrderService writes 1200 orders to Kafka for durability during peak load, point %d. ", i)
	}
	if _, err := c.IngestText(ctx, "doc://prov", sb.String(), ""); err != nil {
		t.Fatalf("ingest: %v", err)
	}

	rows, err := pool.Query(ctx, "SELECT source_locator FROM chunks WHERE source_uri = 'doc://prov'")
	if err != nil {
		t.Fatalf("query: %v", err)
	}
	defer rows.Close()
	n, sawHeading := 0, false
	for rows.Next() {
		var raw []byte
		if err := rows.Scan(&raw); err != nil {
			t.Fatal(err)
		}
		var loc map[string]any
		if err := json.Unmarshal(raw, &loc); err != nil {
			t.Fatalf("locator json: %v", err)
		}
		if _, ok := loc["char_offset"]; !ok {
			t.Errorf("chunk missing char_offset: %v", loc)
		}
		if loc["heading"] == "Order pipeline" {
			sawHeading = true
		}
		n++
	}
	if n == 0 {
		t.Fatal("no chunks stored")
	}
	if !sawHeading {
		t.Error("no chunk carried the 'Order pipeline' heading anchor")
	}
}
