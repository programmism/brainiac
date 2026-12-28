package core

import (
	"context"
	"strings"
	"testing"

	"github.com/programmism/brainiac/internal/model"
	"github.com/programmism/brainiac/internal/store"
)

func TestEvalRecallAtK(t *testing.T) {
	c, pool := newTestCore(t)
	defer pool.Close()
	ctx := context.Background()

	// Both chunks qualify for the same query. Only one should survive k=1.
	emb, _ := hashEmbedder{}.Embed(ctx, "orders use kafka")
	for _, chunk := range []model.Chunk{
		{Text: "orders use kafka", Embedding: emb, SourceURI: "doc://a"},
		{Text: "fulfillment receives purchase events", Embedding: emb, SourceURI: "doc://b"},
	} {
		if err := store.InsertChunk(ctx, pool, &chunk); err != nil {
			t.Fatalf("seed chunk: %v", err)
		}
	}
	edge := GoldenEdge{From: "OrderService", Type: "publishes_to", To: "Kafka"}
	if _, err := c.Link(ctx, LinkInput{From: edge.From, Type: edge.Type, To: edge.To, Why: "seeded from the golden set"}); err != nil {
		t.Fatalf("seed edge: %v", err)
	}

	golden := []GoldenQuery{
		{Query: "orders use kafka", ExpectedSources: []string{"doc://a", "doc://b"}}, // partial hit at k=1
		{Query: "orders use kafka", ExpectedSources: []string{"doc://missing"}},      // miss
		{Query: "Why does OrderService publish to Kafka?", ExpectedNodes: []string{"OrderService", "Kafka"}, ExpectedEdges: []GoldenEdge{edge}},
		{Query: "When should tulip bulbs be planted?", ExpectedEmpty: true, NegativeGroup: "off_topic"},
		{Query: "Where is the Kafka partition key configured?", ExpectedEmpty: true, NegativeGroup: "near_domain"},
	}
	res, err := c.Eval(ctx, golden, 1)
	if err != nil {
		t.Fatalf("eval: %v", err)
	}
	if res.SourceQueries != 2 || res.RecallAtK != 0.5 || res.MeanSourceRecall != 0.25 {
		t.Errorf("source metrics = %d queries, recall@1 %.2f, mean %.2f, want 2 queries, 0.5, 0.25",
			res.SourceQueries, res.RecallAtK, res.MeanSourceRecall)
	}
	if !res.PerQuery[0].Hit || res.PerQuery[1].Hit {
		t.Errorf("per-query hits = %+v", res.PerQuery)
	}
	if res.Nodes != (EvalMatches{Found: 2, Expected: 2}) || res.Edges != (EvalMatches{Found: 1, Expected: 1}) {
		t.Errorf("graph matches = %+v nodes, %+v edges, want 2/2 nodes and 1/1 edges", res.Nodes, res.Edges)
	}
	if res.Negatives != (EvalNegatives{Queries: 2, Empty: 1}) ||
		res.NegativeGroups["off_topic"] != (EvalNegatives{Queries: 1, Empty: 1}) ||
		res.NegativeGroups["near_domain"] != (EvalNegatives{Queries: 1}) {
		t.Errorf("negative results = %+v, groups %+v", res.Negatives, res.NegativeGroups)
	}
	if q := res.PerQuery[4]; q.ReturnedChunks != 0 || q.ReturnedNodes != 1 || q.ReturnedEdges != 1 {
		t.Errorf("near-domain leak = %+v, want one node and one edge without chunks", q)
	}
}

func TestScoreGoldenQueryMatchesCanonicalNamesAndDirectedEdges(t *testing.T) {
	bundle := &RecallResult{
		Nodes: []RecallNode{{Node: model.Node{CanonicalName: "OrderService", Aliases: []string{"Checkout"}}}},
		Edges: []EdgeView{{FromName: "OrderService", ToName: "Postgres", Edge: model.Edge{Type: "writes_to"}}},
	}
	q := scoreGoldenQuery(GoldenQuery{
		ExpectedNodes: []string{"OrderService", "Checkout", "Postgres"},
		ExpectedEdges: []GoldenEdge{
			{From: "OrderService", Type: "writes_to", To: "Postgres"},
			{From: "Postgres", Type: "writes_to", To: "OrderService"},
			{From: "OrderService", Type: "reads_from", To: "Postgres"},
		},
	}, bundle)
	if q.Nodes != (EvalMatches{Found: 1, Expected: 3}) || q.Edges != (EvalMatches{Found: 1, Expected: 3}) {
		t.Errorf("graph matches = %+v nodes, %+v edges, want 1/3 of each", q.Nodes, q.Edges)
	}
}

func TestScoreGoldenQueryEmptyChecksEveryLayer(t *testing.T) {
	for _, tc := range []struct {
		name   string
		bundle RecallResult
		empty  bool
	}{
		{name: "empty", empty: true},
		{name: "chunks", bundle: RecallResult{Chunks: []model.ChunkHit{{}}}},
		{name: "nodes", bundle: RecallResult{Nodes: []RecallNode{{}}}},
		{name: "edges", bundle: RecallResult{Edges: []EdgeView{{}}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			q := scoreGoldenQuery(GoldenQuery{ExpectedEmpty: true}, &tc.bundle)
			if q.Empty() != tc.empty {
				t.Errorf("Empty() = %v, want %v", q.Empty(), tc.empty)
			}
			if q.Passed() != tc.empty {
				t.Errorf("Passed() = %v, want %v", q.Passed(), tc.empty)
			}
		})
	}
}

func TestSummarizeEvalKeepsSourceAndNegativeGroupsIndependent(t *testing.T) {
	res := summarizeEval([]QueryResult{
		{Expected: 2, Found: 1, Hit: true, Recall: 0.5},
		{Expected: 1},
		{Nodes: EvalMatches{Found: 1, Expected: 2}, Edges: EvalMatches{Found: 1, Expected: 1}},
		{ExpectedEmpty: true, NegativeGroup: "off_topic"},
		{ExpectedEmpty: true, NegativeGroup: "near_domain", ReturnedEdges: 1},
	}, 5)
	if res.SourceQueries != 2 || res.RecallAtK != 0.5 || res.MeanSourceRecall != 0.25 {
		t.Errorf("source metrics = %d queries, recall@5 %.2f, mean %.2f, want 2 queries, 0.5, 0.25",
			res.SourceQueries, res.RecallAtK, res.MeanSourceRecall)
	}
	if res.Nodes != (EvalMatches{Found: 1, Expected: 2}) || res.Edges != (EvalMatches{Found: 1, Expected: 1}) {
		t.Errorf("graph matches = %+v nodes, %+v edges, want 1/2 nodes and 1/1 edges", res.Nodes, res.Edges)
	}
	if res.Negatives != (EvalNegatives{Queries: 2, Empty: 1}) ||
		res.NegativeGroups["off_topic"] != (EvalNegatives{Queries: 1, Empty: 1}) ||
		res.NegativeGroups["near_domain"] != (EvalNegatives{Queries: 1}) {
		t.Errorf("negative results = %+v, groups %+v", res.Negatives, res.NegativeGroups)
	}
}

func TestEvalRejectsConflictingExpectations(t *testing.T) {
	c := &Core{}
	_, err := c.Eval(context.Background(), []GoldenQuery{{
		Query: "example", ExpectedEmpty: true, ExpectedNodes: []string{"Catalog"},
	}}, 0)
	if err == nil || !strings.Contains(err.Error(), "expected_empty conflicts with expected evidence") {
		t.Fatalf("Eval error = %v, want conflicting expectations error", err)
	}
}

// An entity the bundle admitted, which has relationships and was shown none of
// them, fails its query whatever else that query expected: no golden case wants
// an answer that reads thin when it is in fact trimmed.
func TestStarvedEntityFailsItsQuery(t *testing.T) {
	bundle := &RecallResult{
		Nodes: []RecallNode{
			{Node: model.Node{CanonicalName: "Shown"}, EdgesShown: 3},
			{Node: model.Node{CanonicalName: "Childless"}}, // no relationships at all: fine
			{Node: model.Node{CanonicalName: "Starved"}, EdgesOmitted: 4},
		},
	}
	got := scoreGoldenQuery(GoldenQuery{Query: "q", ExpectedNodes: []string{"Shown"}}, bundle)

	if len(got.StarvedNodes) != 1 || got.StarvedNodes[0] != "Starved" {
		t.Fatalf("starved entities: got %v, want [Starved]", got.StarvedNodes)
	}
	if got.Passed() {
		t.Error("a query that starved an entity passed")
	}

	// And the run counts it, so the gate can refuse on it.
	if res := summarizeEval([]QueryResult{got}, 5); res.StarvedQueries != 1 {
		t.Errorf("starved queries counted: %d, want 1", res.StarvedQueries)
	}

	// Without the starved entity the same case passes, so nothing else changed.
	bundle.Nodes = bundle.Nodes[:2]
	if ok := scoreGoldenQuery(GoldenQuery{Query: "q", ExpectedNodes: []string{"Shown"}}, bundle); !ok.Passed() {
		t.Errorf("a clean bundle failed: %+v", ok)
	}
}
