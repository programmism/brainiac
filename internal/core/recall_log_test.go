// Verifies recall telemetry values and one persisted row per call.

package core

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/programmism/brainiac/internal/model"
	"github.com/programmism/brainiac/internal/store"
)

func TestRecallLogEntryMeasuresReturnedBundle(t *testing.T) {
	const query = `café "spruce"`
	const project = "garden"
	nearest := 0.3
	res := &RecallResult{
		Query: query,
		Scope: "project:" + project,
		Chunks: []model.ChunkHit{
			{Chunk: model.Chunk{Text: "café & spruce"}},
			{Distance: 0.4},
			{Distance: 0.3},
		},
		Nodes:             []RecallNode{{Node: model.Node{CanonicalName: "Spruce"}}},
		Edges:             []EdgeView{{FromName: "Spruce", ToName: "Nursery"}},
		EvidenceChunks:    []model.Chunk{{Text: "café inventory"}},
		bestChunkDistance: &nearest,
	}
	entry, err := recallLogEntry(query, project, 2345*time.Microsecond, res)
	if err != nil {
		t.Fatal(err)
	}
	if entry.QueryHash != sha256.Sum256([]byte(query)) || entry.Project != project ||
		entry.LatencyUS != 2345 || !entry.Succeeded {
		t.Errorf("unexpected recall metadata: %+v", entry)
	}
	if entry.ChunkCount != 3 || entry.NodeCount != 1 || entry.EdgeCount != 1 || entry.EvidenceCount != 1 {
		t.Errorf("unexpected bundle counts: %+v", entry)
	}
	if entry.BestDistance == nil || *entry.BestDistance != 0.3 {
		t.Errorf("best distance = %v; want 0.3", entry.BestDistance)
	}
	encoded, err := json.Marshal(res)
	if err != nil {
		t.Fatal(err)
	}
	if entry.BundleBytes == nil || *entry.BundleBytes != int64(len(encoded)) {
		t.Errorf("bundle bytes = %v; want %d", entry.BundleBytes, len(encoded))
	}

	res.Chunks = res.Chunks[:1]
	res.bestChunkDistance = nil
	entry, err = recallLogEntry(query, project, 0, res)
	if err != nil || entry.BestDistance != nil || entry.ChunkCount != 1 {
		t.Errorf("lexical-only bundle: entry = %+v, err = %v", entry, err)
	}
}

func TestRecallLogMeasuresRejectedChunk(t *testing.T) {
	c, pool := newTestCore(t)
	defer pool.Close()
	ctx := context.Background()
	const query, project = "opposite specimen", "distance-fixture"
	emb, err := c.embedder.Embed(ctx, query)
	if err != nil {
		t.Fatal(err)
	}
	for i := range emb {
		emb[i] = -emb[i]
	}
	if err := store.InsertChunk(ctx, pool, &model.Chunk{Text: query, Embedding: emb, SourceURI: "doc://fixture"}); err != nil {
		t.Fatal(err)
	}
	res, err := c.Recall(ctx, query, project)
	if err != nil || len(res.Chunks) != 0 {
		t.Fatalf("recall should reject the opposite chunk: result=%+v err=%v", res, err)
	}
	var distance *float64
	if err := pool.QueryRow(ctx, `SELECT best_distance FROM recall_log WHERE project = $1 ORDER BY id DESC LIMIT 1`, project).Scan(&distance); err != nil {
		t.Fatal(err)
	}
	if distance == nil || *distance < 1.99 || *distance > 2 {
		t.Fatalf("logged cosine distance %v; want approximately 2", distance)
	}
}

type failedRecallEmbedder struct{ hashEmbedder }

func (failedRecallEmbedder) Embed(ctx context.Context, _ string) ([]float32, error) {
	return nil, ctx.Err()
}

func TestRecallLogPersistsOneRowPerCall(t *testing.T) {
	c, pool := newTestCore(t)
	defer pool.Close()
	ctx := context.Background()
	const query, project = "spruce inventory", "garden"
	if _, err := pool.Exec(ctx, `DELETE FROM recall_log WHERE project = $1`, project); err != nil {
		t.Fatal(err)
	}
	emb, err := c.embedder.Embed(ctx, query)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.InsertChunk(ctx, pool, &model.Chunk{
		Text: "spruce inventory near the café", Embedding: emb, SourceURI: "doc://garden",
	}); err != nil {
		t.Fatal(err)
	}

	for _, input := range []string{query, " \t" + query + "\n", "\t"} {
		if _, err := c.Recall(ctx, input, project); err != nil {
			t.Fatal(err)
		}
	}
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := New(pool, failedRecallEmbedder{}, nil).Recall(canceled, query, project); !errors.Is(err, ErrEmbed) {
		t.Fatalf("canceled recall error = %v; want ErrEmbed", err)
	}

	rows, err := pool.Query(ctx, `
		SELECT encode(query_hash, 'hex'), succeeded, chunk_count, best_distance, bundle_bytes
		FROM recall_log WHERE project = $1 ORDER BY id`, project)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	wants := []struct {
		query        string
		succeeded    bool
		chunks       int
		zeroDistance bool
	}{
		{query, true, 1, true},
		{query, true, 1, true},
		{"", true, 0, false},
		{query, false, 0, false},
	}
	for i, want := range wants {
		if !rows.Next() {
			t.Fatalf("missing recall log row %d: %v", i, rows.Err())
		}
		var hash string
		var succeeded bool
		var chunks int
		var distance *float64
		var size *int64
		if err := rows.Scan(&hash, &succeeded, &chunks, &distance, &size); err != nil {
			t.Fatal(err)
		}
		wantHash := sha256.Sum256([]byte(want.query))
		if hash != hex.EncodeToString(wantHash[:]) || succeeded != want.succeeded || chunks != want.chunks {
			t.Errorf("row %d: got hash %s, success %t, %d chunks; want %+v", i, hash, succeeded, chunks, want)
		}
		if want.zeroDistance && (distance == nil || *distance != 0) || !want.zeroDistance && distance != nil {
			t.Errorf("row %d: unexpected distance %v", i, distance)
		}
		if want.succeeded && (size == nil || *size <= 0) || !want.succeeded && size != nil {
			t.Errorf("row %d: unexpected bundle size %v", i, size)
		}
	}
	if rows.Next() {
		t.Fatal("unexpected extra recall log row")
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
}
