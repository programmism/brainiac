package core

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/programmism/brainiac/internal/model"
	"github.com/programmism/brainiac/internal/store"
)

// Recall tuning.
const (
	DefaultRecallChunks = 8
	DefaultRecallNodes  = 3  // vector node top-k (down from 5): a tighter budget so weakly-similar nodes don't dilute the bundle (recall precision fix)
	maxRecallNodes      = 8  // hard ceiling on admitted nodes (lexical mentions + vector neighbors)
	minMentionLen       = 2  // ignore name/alias mentions shorter than this many alphanumeric chars
	maxEdgesPerNode     = 50 // bound hub-node fan-out (#73)
	maxRecallEdges      = 40 // cap the evidence bundle size (#73); collectEdges shares it out among the admitted nodes

	// MaxRecallBytes bounds the answer itself, in the unit the read log
	// measures: the JSON encoding of the bundle. The budgets above count
	// things, and counting bounds nothing when each thing is free to grow —
	// a bundle's measured size can climb while every count stands still,
	// because the entity budget is rarely the binding one. The value holds the
	// ceiling rather than reshaping ordinary answers: read the log's
	// bundle_bytes before moving it (#513).
	MaxRecallBytes = 64 << 10
)

// Node-relevance defaults for the vector candidate lists. The absolute limit
// and gap constrain the number of weak neighbors. The nearest distances for
// available and absent answers can overlap.
const (
	MaxNodeDistance = 0.55
	NodeDistanceGap = 0.10
)

// RecallNode records the retrieval path that admitted an entity to the bundle,
// and how much of that entity's neighbourhood the edge budget had room for.
type RecallNode struct {
	model.Node
	Reason   string   `json:"reason"`
	Distance *float64 `json:"distance,omitempty"` // cosine distance for semantic hits
	// EdgesShown is how many of this entity's relationships are in Edges.
	EdgesShown int `json:"edges_shown"`
	// EdgesOmitted is how many more it has that the budget had no room for.
	// Without this a reader cannot tell a trimmed entity from one that has no
	// relationships at all — both arrive with nothing attached.
	EdgesOmitted int `json:"edges_omitted,omitempty"`
	// EdgesOmittedIsFloor marks an entity whose fan-out reached the per-entity
	// fetch limit, so EdgesOmitted counts only what was looked at: there are at
	// least that many more, possibly more still.
	EdgesOmittedIsFloor bool `json:"edges_omitted_is_floor,omitempty"`
}

// RecallResult is the evidence bundle for Claude to synthesize an answer with
// citations (§10). Graph supplies the "why"; vectors supply breadth; every item
// carries provenance.
type RecallResult struct {
	Query  string
	Chunks []model.ChunkHit // vector evidence
	Nodes  []RecallNode     // relevant entities and their match provenance
	Edges  []EdgeView       // rationale + associations (incl. supersedes history)
	// RelatedEntities are neighbour hints, off unless a deployment turns them
	// on. Kept out of Edges on purpose: a hint is a distance, an edge is a
	// reason somebody wrote down.
	RelatedEntities []RelatedEntity `json:"related_entities,omitempty"`
	EvidenceChunks  []model.Chunk   // legacy REST field, always nil
	// Scope is the requested retrieval scope ("global" or "project:NAME"), and
	// ScopeFallback is true when a scoped query found nothing in its project and
	// every returned result is global — i.e. the results don't belong to the
	// requested project (#143).
	Scope         string `json:"scope"`
	ScopeFallback bool   `json:"scope_fallback"`
	// EdgesTruncated reports that the edge budget bound this answer: at least
	// one admitted entity has relationships that did not fit.
	EdgesTruncated bool `json:"edges_truncated"`
	// BytesTruncated reports that the byte budget bound this answer: whole
	// items were dropped from the bottom of the rank order to fit. A different
	// fact from EdgesTruncated, and both can be true at once.
	BytesTruncated       bool `json:"bytes_truncated"`
	bestChunkDistance    *float64
	bestNameDistance     *float64
	bestSummaryDistance  *float64
	identifierTokens     int
	identifierCandidates int
}

// Recall combines chunk search with graph traversal. The client composes the
// answer and cites each claim using chunk and edge provenance. The project scopes
// both chunks and nodes to project + global. An empty project spans all scopes (#119).
func (c *Core) Recall(ctx context.Context, query, project string) (*RecallResult, error) {
	start := time.Now()
	query = strings.TrimSpace(query)
	res, err := c.recall(ctx, query, project, DefaultRecallChunks)
	c.logRecall(ctx, query, project, time.Since(start), res)
	return res, err
}

func (c *Core) recall(ctx context.Context, query, project string, chunkLimit int) (*RecallResult, error) {
	res := &RecallResult{Query: query, Scope: model.ScopeLabel(discFromProject(project))}
	if query == "" {
		return res, nil
	}

	// Embed the query ONCE and reuse the vector for both chunk and node search — a
	// recall previously paid two Ollama round-trips for the same query (#221).
	emb, err := c.embedQuery(ctx, query)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrEmbed, err)
	}
	scope, wall := c.readScope(ctx, project)
	lens := edgeLens(project)

	// 1. Hybrid search over chunks: dense vector + lexical FTS, fused (scoped to
	//    the lens). Reuses the query embedding computed above (#211, #221).
	chunks, nearestChunk, err := c.hybridSearch(ctx, emb, query, chunkLimit, project, false)
	if err != nil {
		return nil, err
	}
	res.Chunks = chunks
	res.bestChunkDistance = nearestChunk

	// 2. Rank nodes from mentions, identifiers, and the two vector searches.
	mentioned, err := store.FindNodesByMention(ctx, c.pool, query, minMentionLen, scope, wall)
	if err != nil {
		return nil, fmt.Errorf("find nodes by mention: %w", err)
	}
	mentions := lexicalRecallNodes(mentioned, "mention")
	var identifiers []RecallNode
	if tokens := identifierTokens(query); len(tokens) > 0 {
		matches, err := store.FindNodesByIdentifier(ctx, c.pool, tokens, maxRecallNodes, scope, wall)
		if err != nil {
			return nil, fmt.Errorf("find nodes by identifier: %w", err)
		}
		res.identifierTokens = len(tokens)
		res.identifierCandidates = len(matches)
		identifiers = lexicalRecallNodes(matches, "identifier")
	}

	nameHits, err := store.FindSimilarNodeNames(ctx, c.pool, emb, DefaultRecallNodes, scope, wall)
	if err != nil {
		return nil, fmt.Errorf("find nodes by name embedding: %w", err)
	}
	nodeHits, err := store.FindSimilarNodes(ctx, c.pool, emb, DefaultRecallNodes, scope, wall)
	if err != nil {
		return nil, fmt.Errorf("find nodes: %w", err)
	}
	res.bestNameDistance = nearestNodeDistance(nameHits)
	res.bestSummaryDistance = nearestNodeDistance(nodeHits)
	names := c.eligibleNodeHits(nameHits, "name_semantic")
	summaries := c.eligibleNodeHits(nodeHits, "semantic")
	res.Nodes = rrfFuse(maxRecallNodes, func(n RecallNode) string { return n.ID }, nil, mentions, identifiers, names, summaries)

	// 3. Traverse edges (incl. supersedes history) for the admitted nodes and
	//    divide the budget among them (see collectEdges, which replaces the
	//    first-come rule of #73). Endpoint metadata is resolved in one batch
	//    after traversal (#221).
	collected, tallies, err := c.collectEdges(ctx, res.Nodes, wall, lens)
	if err != nil {
		return nil, err
	}
	for i, n := range res.Nodes {
		t := tallies[n.ID]
		res.Nodes[i].EdgesShown = t.shown
		res.Nodes[i].EdgesOmitted = t.omitted
		res.Nodes[i].EdgesOmittedIsFloor = t.atLimit && t.omitted > 0
		if t.omitted > 0 {
			res.EdgesTruncated = true
		}
	}

	res.Edges, err = c.edgeViews(ctx, collected, wall)
	if err != nil {
		return nil, err
	}

	res.RelatedEntities, err = c.relatedEntities(ctx, res)
	if err != nil {
		return nil, err
	}

	// A scoped query that surfaced only global results is a silent fallback: the
	// project had no matching content, so what came back isn't the project's (#143).
	// Computed before the byte trim: the flag reports where the matches came
	// from, which is a fact about retrieval, not about what fit in the answer.
	if project != "" {
		res.ScopeFallback = onlyGlobal(res)
	}

	trimToByteBudget(res)
	return res, nil
}

func lexicalRecallNodes(nodes []model.Node, reason string) []RecallNode {
	hits := make([]RecallNode, len(nodes))
	for i, n := range nodes {
		hits[i] = RecallNode{Node: n, Reason: reason}
	}
	return hits
}

func nearestNodeDistance(hits []store.NodeHit) *float64 {
	if len(hits) > 0 {
		distance := hits[0].Distance
		if distance >= 0 && distance <= 2 {
			return &distance
		}
	}
	return nil
}

// eligibleNodeHits applies the absolute cutoff and the gap from the best hit
// within each nearest-first vector list.
func (c *Core) eligibleNodeHits(hits []store.NodeHit, reason string) []RecallNode {
	var eligible []RecallNode
	for _, hit := range hits {
		if !(hit.Distance <= c.retrieval.MaxNodeDistance && hit.Distance <= hits[0].Distance+c.retrieval.NodeDistanceGap) {
			break
		}
		eligible = append(eligible, RecallNode{Node: hit.Node, Reason: reason, Distance: &hit.Distance})
	}
	return eligible
}

// onlyGlobal reports whether a non-empty result set is entirely global-scoped.
func onlyGlobal(res *RecallResult) bool {
	if len(res.Chunks)+len(res.Nodes) == 0 {
		return false // nothing came back — not a fallback, just empty
	}
	for _, h := range res.Chunks {
		if h.Scope != "global" {
			return false
		}
	}
	for _, n := range res.Nodes {
		if model.ScopeLabel(n.Discriminators) != "global" {
			return false
		}
	}
	return true
}
