package core

import (
	"context"
	"math"
	"testing"

	"github.com/programmism/brainiac/internal/model"
	"github.com/programmism/brainiac/internal/plugins/density"
	"github.com/programmism/brainiac/internal/store"
)

func TestHybridSearchGatesLexicalHitsByDistance(t *testing.T) {
	_, pool := newTestCore(t)
	defer pool.Close()
	ctx := context.Background()

	const query = "ORD500"
	const denseText = "the overflow handler reports a fault"
	const nearText = "the widget assembler emits ORD500 on overflow"
	const farText = "the training manual lists ORD500 among sample error codes"
	embedder := angleEmbedder{angles: map[string]float64{
		query: 0, denseText: 0, nearText: atDistance(0.40), farText: atDistance(0.60),
	}}
	for _, fixture := range []struct{ uri, text string }{
		{"doc://dense", denseText}, {"doc://near", nearText}, {"doc://far", farText},
	} {
		emb, _ := embedder.Embed(ctx, fixture.text)
		chunk := &model.Chunk{Text: fixture.text, Embedding: emb, SourceURI: fixture.uri}
		if err := store.InsertChunk(ctx, pool, chunk); err != nil {
			t.Fatalf("insert %s: %v", fixture.uri, err)
		}
	}
	if err := store.InsertChunk(ctx, pool, &model.Chunk{
		Text: "the archive lists ORD500 without an embedding", SourceURI: "doc://archive",
	}); err != nil {
		t.Fatalf("insert chunk without embedding: %v", err)
	}

	// The dense hit at distance 0 leaves both keyword hits outside the vector
	// arm's relative gap. Only the lexical arm can contribute them.
	for _, tc := range []struct {
		name string
		max  float64
		want map[string]float64
	}{
		{"default", 0, map[string]float64{"doc://dense": 0, "doc://near": 0.40, "doc://far": 0.60}},
		{"tighter cutoff", 0.50, map[string]float64{"doc://dense": 0, "doc://near": 0.40}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := New(pool, embedder, density.New(), WithRetrievalThresholds(RetrievalThresholds{MaxChunkDistance: tc.max}))
			checkHits := func(operation string, hits []model.ChunkHit) {
				t.Helper()
				if len(hits) != len(tc.want) {
					t.Errorf("%s: got %d hits, want %d: %+v", operation, len(hits), len(tc.want), hits)
				}
				for _, h := range hits {
					want, ok := tc.want[h.SourceURI]
					if !ok || math.Abs(h.Distance-want) > 0.001 {
						t.Errorf("%s: unexpected hit %s at distance %.4f, want %v", operation, h.SourceURI, h.Distance, tc.want)
					}
				}
			}
			hits, err := c.Search(ctx, query, 10, "", false)
			if err != nil {
				t.Fatalf("search: %v", err)
			}
			checkHits("search", hits)

			res, err := c.Recall(ctx, query, "")
			if err != nil {
				t.Fatalf("recall: %v", err)
			}
			checkHits("recall", res.Chunks)
		})
	}
}
