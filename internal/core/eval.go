// Scores the source and graph evidence returned by Recall against golden queries.

package core

import (
	"context"
	"fmt"
	"strings"
)

// DefaultEvalK is the default cutoff for recall@k.
const DefaultEvalK = DefaultRecallChunks

// GoldenQuery is one evaluation case. Expected items are optional and additive.
type GoldenQuery struct {
	Query           string       `json:"query"`
	ExpectedSources []string     `json:"expected_sources,omitempty"`
	ExpectedNodes   []string     `json:"expected_nodes,omitempty"`
	ExpectedEdges   []GoldenEdge `json:"expected_edges,omitempty"`
	ExpectedEmpty   bool         `json:"expected_empty,omitempty"`
	NegativeGroup   string       `json:"negative_group,omitempty"`
	WeakPositive    bool         `json:"weak_positive,omitempty"`
}

// GoldenEdge identifies a directed edge by canonical endpoint names and type.
type GoldenEdge struct {
	From string `json:"from"`
	Type string `json:"type"`
	To   string `json:"to"`
}

// EvalMatches counts how many expected graph items were returned.
type EvalMatches struct {
	Found    int `json:"found"`
	Expected int `json:"expected"`
}

// EvalNegatives counts queries that expect an empty bundle and those that got one.
type EvalNegatives struct {
	Queries int `json:"queries"`
	Empty   int `json:"empty"`
}

// QueryResult is the per-query outcome. Hit and Recall describe chunk sources.
type QueryResult struct {
	Query                string        `json:"query"`
	Expected             int           `json:"expected"`
	Found                int           `json:"found"`
	Hit                  bool          `json:"hit"`
	Recall               float64       `json:"recall"`
	Nodes                EvalMatches   `json:"nodes"`
	Edges                EvalMatches   `json:"edges"`
	ExpectedEmpty        bool          `json:"expected_empty,omitempty"`
	NegativeGroup        string        `json:"negative_group,omitempty"`
	ReturnedChunks       int           `json:"returned_chunks"`
	ReturnedNodes        int           `json:"returned_nodes"`
	ReturnedEdges        int           `json:"returned_edges"`
	WeakPositive         bool          `json:"weak_positive,omitempty"`
	Distances            EvalDistances `json:"nearest_distances"`
	IdentifierTokens     int           `json:"identifier_tokens"`
	IdentifierCandidates int           `json:"identifier_candidates"`
	// StarvedNodes are entities the bundle admitted that have relationships
	// inside the lens and were shown none of them. There is no query for which
	// that is correct, so it fails the case whatever else it expected.
	StarvedNodes []string `json:"starved_nodes,omitempty"`
}

// Empty reports whether Recall returned an empty bundle.
func (q QueryResult) Empty() bool {
	return q.ReturnedChunks == 0 && q.ReturnedNodes == 0 && q.ReturnedEdges == 0
}

// Passed checks the source hit, graph matches and empty-bundle expectation for one query.
func (q QueryResult) Passed() bool {
	if len(q.StarvedNodes) > 0 {
		return false
	}
	if q.ExpectedEmpty {
		return q.Empty()
	}
	sourceOK := q.Hit || (q.Expected == 0 && q.Nodes.Expected+q.Edges.Expected > 0)
	return sourceOK && q.Nodes.Found == q.Nodes.Expected && q.Edges.Found == q.Edges.Expected
}

// EvalResult aggregates a run (SYSTEM.md §9).
type EvalResult struct {
	K                int           `json:"k"`
	Queries          int           `json:"queries"`
	SourceQueries    int           `json:"source_queries"`
	RecallAtK        float64       `json:"recall_at_k"`        // fraction of source queries with ≥1 expected in top-k
	MeanSourceRecall float64       `json:"mean_source_recall"` // mean of per-source-query found/expected
	Nodes            EvalMatches   `json:"nodes"`
	Edges            EvalMatches   `json:"edges"`
	Negatives        EvalNegatives `json:"negatives"`
	// StarvedQueries counts cases where some admitted entity was shown none of
	// its relationships — a bundle that looks thin rather than trimmed.
	StarvedQueries      int                      `json:"starved_queries,omitempty"`
	NegativeGroups      map[string]EvalNegatives `json:"negative_groups,omitempty"`
	PerQuery            []QueryResult            `json:"per_query"`
	DistanceComparisons []EvalDistanceComparison `json:"distance_comparisons,omitempty"`
}

// Eval runs the Recall retrieval path across all scopes and uses k as the chunk
// limit. It does not record benchmark queries in operational recall telemetry.
func (c *Core) Eval(ctx context.Context, golden []GoldenQuery, k int) (*EvalResult, error) {
	if k <= 0 {
		k = DefaultEvalK
	}
	results := make([]QueryResult, 0, len(golden))
	for i, g := range golden {
		query := strings.TrimSpace(g.Query)
		switch {
		case query == "":
			return nil, fmt.Errorf("golden query %d: query is empty", i+1)
		case g.ExpectedEmpty && len(g.ExpectedSources)+len(g.ExpectedNodes)+len(g.ExpectedEdges) > 0:
			return nil, fmt.Errorf("golden query %d: expected_empty conflicts with expected evidence", i+1)
		case g.NegativeGroup != "" && !g.ExpectedEmpty:
			return nil, fmt.Errorf("golden query %d: negative_group requires expected_empty", i+1)
		case g.WeakPositive && (g.ExpectedEmpty || len(g.ExpectedSources)+len(g.ExpectedNodes)+len(g.ExpectedEdges) == 0):
			return nil, fmt.Errorf("golden query %d: weak_positive requires expected evidence", i+1)
		}
		bundle, err := c.recall(ctx, query, "", k)
		if err != nil {
			return nil, fmt.Errorf("golden query %d: %w", i+1, err)
		}
		results = append(results, scoreGoldenQuery(g, bundle))
	}
	return summarizeEval(results, k), nil
}

func summarizeEval(results []QueryResult, k int) *EvalResult {
	res := &EvalResult{K: k, Queries: len(results), PerQuery: results}
	var hits int
	var sumRecall float64
	for _, q := range results {
		res.Nodes.Expected += q.Nodes.Expected
		res.Nodes.Found += q.Nodes.Found
		res.Edges.Expected += q.Edges.Expected
		res.Edges.Found += q.Edges.Found
		if q.Expected > 0 {
			res.SourceQueries++
			if q.Hit {
				hits++
			}
			sumRecall += q.Recall
		}
		if len(q.StarvedNodes) > 0 {
			res.StarvedQueries++
		}
		if q.ExpectedEmpty {
			res.Negatives = res.Negatives.record(q.Empty())
			if q.NegativeGroup != "" {
				if res.NegativeGroups == nil {
					res.NegativeGroups = make(map[string]EvalNegatives)
				}
				res.NegativeGroups[q.NegativeGroup] = res.NegativeGroups[q.NegativeGroup].record(q.Empty())
			}
		}
	}
	if res.SourceQueries > 0 {
		res.RecallAtK = float64(hits) / float64(res.SourceQueries)
		res.MeanSourceRecall = sumRecall / float64(res.SourceQueries)
	}
	res.DistanceComparisons = compareEvalDistances(results)
	return res
}

func scoreGoldenQuery(g GoldenQuery, bundle *RecallResult) QueryResult {
	sources := make(map[string]bool, len(bundle.Chunks))
	for _, h := range bundle.Chunks {
		sources[h.SourceURI] = true
	}
	nodes := make(map[string]bool, len(bundle.Nodes))
	for _, n := range bundle.Nodes {
		nodes[n.CanonicalName] = true
	}
	edges := make(map[GoldenEdge]bool, len(bundle.Edges))
	for _, e := range bundle.Edges {
		edges[GoldenEdge{From: e.FromName, Type: e.Edge.Type, To: e.ToName}] = true
	}
	q := QueryResult{
		Query: g.Query, Expected: len(g.ExpectedSources),
		Found:         countEvalMatches(g.ExpectedSources, sources),
		Nodes:         EvalMatches{Found: countEvalMatches(g.ExpectedNodes, nodes), Expected: len(g.ExpectedNodes)},
		Edges:         EvalMatches{Found: countEvalMatches(g.ExpectedEdges, edges), Expected: len(g.ExpectedEdges)},
		ExpectedEmpty: g.ExpectedEmpty, NegativeGroup: g.NegativeGroup,
		ReturnedChunks: len(bundle.Chunks), ReturnedNodes: len(bundle.Nodes), ReturnedEdges: len(bundle.Edges),
		WeakPositive: g.WeakPositive,
		Distances: EvalDistances{
			Chunk: bundle.bestChunkDistance, NodeName: bundle.bestNameDistance, NodeSummary: bundle.bestSummaryDistance,
		},
		IdentifierTokens: bundle.identifierTokens, IdentifierCandidates: bundle.identifierCandidates,
		StarvedNodes: starvedNodes(bundle),
	}
	q.Hit = q.Found > 0
	if q.Expected > 0 {
		q.Recall = float64(q.Found) / float64(q.Expected)
	}
	return q
}

// starvedNodes lists entities the bundle admitted, which have relationships
// inside the lens, and which were shown none of them. The edge budget is shared
// so that this cannot happen; a case that produces one is reporting a bundle
// that reads as thin when it is in fact trimmed.
func starvedNodes(bundle *RecallResult) []string {
	var starved []string
	for _, n := range bundle.Nodes {
		if n.EdgesShown == 0 && n.EdgesOmitted > 0 {
			starved = append(starved, n.CanonicalName)
		}
	}
	return starved
}

func countEvalMatches[T comparable](expected []T, returned map[T]bool) int {
	found := 0
	for _, want := range expected {
		if returned[want] {
			found++
		}
	}
	return found
}

func (n EvalNegatives) record(empty bool) EvalNegatives {
	n.Queries++
	if empty {
		n.Empty++
	}
	return n
}
