// Tests threshold-free distance comparisons with missing scores and ties.

package core

import (
	"context"
	"strings"
	"testing"

	"github.com/programmism/brainiac/internal/model"
	"github.com/programmism/brainiac/internal/store"
)

func TestCompareEvalDistancesMeasuresOverlapAndTie(t *testing.T) {
	strong, weakLow, negative, weakHigh, far := 0.1, 0.3, 0.4, 0.5, 0.7
	res := compareEvalDistances([]QueryResult{
		{WeakPositive: true, Distances: EvalDistances{Chunk: &weakLow}},
		{WeakPositive: true, Distances: EvalDistances{Chunk: &weakHigh}},
		{WeakPositive: true},
		{Distances: EvalDistances{Chunk: &strong}}, // an ordinary positive
		{ExpectedEmpty: true, NegativeGroup: "near_domain", Distances: EvalDistances{Chunk: &negative}},
		{ExpectedEmpty: true, NegativeGroup: "near_domain", Distances: EvalDistances{Chunk: &weakHigh}},
		{ExpectedEmpty: true, NegativeGroup: "off_topic", Distances: EvalDistances{Chunk: &far}},
		{ExpectedEmpty: true, NegativeGroup: "off_topic"},
	})
	if len(res) != 6 {
		t.Fatalf("got %d comparisons, want 2 groups for each of 3 vector lists", len(res))
	}
	near, off := res[0], res[1]
	if near.Lane != "chunk" || near.NegativeGroup != "near_domain" || near.AUC == nil || *near.AUC != 0.625 {
		t.Errorf("near-domain overlap = %+v, want AUC 0.625", near)
	}
	if p := near.WeakPositives; p.Queries != 3 || p.Measured != 2 || p.Min == nil || p.Max == nil || *p.Min != 0.3 || *p.Max != 0.5 {
		t.Errorf("weak positives = %+v, want two measured scores and one missing", p)
	}
	if off.AUC == nil || *off.AUC != 1 || off.Negatives.Measured != 1 || off.Negatives.Queries != 2 {
		t.Errorf("off-topic separation = %+v, want AUC 1 from one measured negative", off)
	}
	if c := res[2]; c.Lane != "node_name" || c.AUC != nil || c.WeakPositives.Measured != 0 || c.Negatives.Min != nil {
		t.Errorf("missing distances = %+v, want unmeasured", c)
	}
}

func TestEvalRequiresEvidenceForWeakPositives(t *testing.T) {
	c := &Core{}
	for _, empty := range []bool{false, true} {
		_, err := c.Eval(context.Background(), []GoldenQuery{{Query: "example", ExpectedEmpty: empty, WeakPositive: true}}, 0)
		if err == nil || !strings.Contains(err.Error(), "weak_positive requires expected evidence") {
			t.Fatalf("Eval error = %v, want missing expected evidence", err)
		}
	}
}

func TestEvalReportsDistancesOfFilteredCandidates(t *testing.T) {
	c, pool := newTestCore(t)
	defer pool.Close()
	ctx := context.Background()
	const query = "where do orchids bloom"
	c.embedder = angleEmbedder{angles: map[string]float64{query: 0}}
	vector, err := c.embedder.Embed(ctx, "marine telemetry")
	if err != nil {
		t.Fatal(err)
	}
	if err := store.InsertNode(ctx, pool, &model.Node{
		CanonicalName: "Marine Telemetry", NameEmbedding: vector, SummaryEmbedding: vector,
	}); err != nil {
		t.Fatal(err)
	}
	if err := store.InsertChunk(ctx, pool, &model.Chunk{
		Text: "marine telemetry", SourceURI: "doc://marine", Embedding: vector,
	}); err != nil {
		t.Fatal(err)
	}
	res, err := c.Eval(ctx, []GoldenQuery{{Query: query, ExpectedEmpty: true}}, 0)
	if err != nil {
		t.Fatal(err)
	}
	q := res.PerQuery[0]
	if !q.Empty() {
		t.Fatalf("orthogonal candidates should be filtered, got %+v", q)
	}
	for _, distance := range []*float64{q.Distances.Chunk, q.Distances.NodeName, q.Distances.NodeSummary} {
		if distance == nil || *distance != 1 {
			t.Fatalf("expected raw cosine distance 1 for every list, got %+v", q.Distances)
		}
	}
}
