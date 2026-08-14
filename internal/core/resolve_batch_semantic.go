package core

import (
	"context"
	"math"
	"strings"

	"github.com/programmism/brainiac/internal/model"
	"github.com/programmism/brainiac/internal/store"
)

// BatchSemanticMergeThreshold is the max cosine distance at which two *proposed*
// nodes from one extraction batch are treated as the same entity (#437).
//
// Deliberately tighter than SemanticDupThreshold (0.15, the review-time proposer):
// that one only *suggests* a merge to a human, while this one performs it — so it
// buys the precision with recall. Pairs between this and SemanticDupThreshold are
// not lost, they simply stay separate proposals and surface in Consolidate.
const BatchSemanticMergeThreshold = 0.08

// maxSemanticMergeNodes caps the O(n²) nearest-neighbour scan. The proposals from
// one batch's document set are normally dozens to low hundreds; past this the pass
// is skipped rather than run for minutes on a pathological backfill. Nothing is
// lost when it skips: the exact pass has already run, and every remaining
// duplicate is still a reviewable proposal in Consolidate.
const maxSemanticMergeNodes = 2000

// resolveBatchSemanticDuplicates is the semantic half of cross-document entity
// resolution (#437): it catches same-entity mentions that normalized-string
// identity cannot — near-synonyms and typos like "Postgres"/"PostgreSQL",
// "k8s"/"Kubernetes", "OrderSvc"/"OrderService".
//
// Fresh extraction proposals carry no summary_embedding (resolveOrProposeNode
// writes a name and aliases; the summary — and its vector — come later), so the
// store's review-time semantic proposer finds nothing among them. This pass
// therefore embeds each proposal's *identity text* (canonical name + aliases) on
// the fly and clusters on that, rather than reading a column.
//
// Three guards keep an inherently fuzzy signal from merging distinct entities:
//
//   - a conservative distance threshold (BatchSemanticMergeThreshold, tighter than
//     the review-time SemanticDupThreshold);
//   - type agreement — a "service" never merges into a "person"; an untyped
//     proposal may merge, since extraction often omits the type;
//   - mutual nearest neighbour — each node must be the other's closest proposal in
//     scope, so a hub-like name cannot pull a crowd of loosely-similar nodes into
//     one blob.
//
// As in the exact pass, only PROPOSED nodes are touched, scope is part of the key,
// and a human still reviews the merged proposal.
func (c *Core) resolveBatchSemanticDuplicates(ctx context.Context, scopeKeys []string) (merged int, err error) {
	nodes, err := store.ListProposedNodesInScopes(ctx, c.pool, scopeKeys)
	if err != nil {
		return 0, err
	}
	if len(nodes) < 2 || len(nodes) > maxSemanticMergeNodes {
		return 0, nil
	}

	texts := make([]string, len(nodes))
	for i, n := range nodes {
		texts[i] = identityText(n)
	}
	embs, err := c.embedTexts(ctx, texts)
	if err != nil {
		return 0, err
	}

	// Nearest same-scope neighbour per node, by cosine distance.
	scopes := make([]string, len(nodes))
	for i, n := range nodes {
		scopes[i] = model.ScopeKey(n.Discriminators)
	}
	nearest := make([]int, len(nodes))
	nearestDist := make([]float64, len(nodes))
	for i := range nodes {
		nearest[i] = -1
		nearestDist[i] = math.Inf(1)
	}
	for i := range nodes {
		for j := i + 1; j < len(nodes); j++ {
			if scopes[i] != scopes[j] {
				continue // same-named entities in different projects are different entities
			}
			d, ok := cosineDistance(embs[i], embs[j])
			if !ok {
				continue
			}
			if d < nearestDist[i] {
				nearestDist[i], nearest[i] = d, j
			}
			if d < nearestDist[j] {
				nearestDist[j], nearest[j] = d, i
			}
		}
	}

	uf := newUnionFind(len(nodes))
	for i := range nodes {
		j := nearest[i]
		if j < 0 || nearest[j] != i { // mutual nearest neighbour only
			continue
		}
		if nearestDist[i] > BatchSemanticMergeThreshold {
			continue
		}
		if !typesAgree(nodes[i].Type, nodes[j].Type) {
			continue
		}
		uf.union(i, j)
	}
	return c.mergeProposalGroups(ctx, nodes, uf.groups())
}

// identityText is what a proposal's identity embedding is computed from: the
// canonical name plus any aliases. Deliberately not the summary — a fresh proposal
// has none, and the question here is "is this the same *entity*", not "is this the
// same description".
func identityText(n model.Node) string {
	parts := append([]string{n.CanonicalName}, n.Aliases...)
	return strings.Join(parts, " ")
}

// typesAgree reports whether two proposals' types allow a merge. Equal types agree;
// an empty type agrees with anything, because extraction frequently omits it and
// refusing those would neuter the pass. Two different non-empty types never merge.
func typesAgree(a, b string) bool {
	ta := strings.ToLower(strings.TrimSpace(a))
	tb := strings.ToLower(strings.TrimSpace(b))
	return ta == "" || tb == "" || ta == tb
}

// cosineDistance returns 1 - cosine similarity, and false when the vectors are not
// comparable (length mismatch or a zero vector) so the caller can skip the pair
// instead of merging on a meaningless 0 distance.
func cosineDistance(a, b []float32) (float64, bool) {
	if len(a) == 0 || len(a) != len(b) {
		return 0, false
	}
	var dot, na, nb float64
	for i := range a {
		x, y := float64(a[i]), float64(b[i])
		dot += x * y
		na += x * x
		nb += y * y
	}
	if na == 0 || nb == 0 {
		return 0, false
	}
	return 1 - dot/(math.Sqrt(na)*math.Sqrt(nb)), true
}
