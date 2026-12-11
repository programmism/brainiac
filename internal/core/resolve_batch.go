package core

import (
	"context"
	"strings"
	"unicode"

	"github.com/programmism/brainiac/internal/model"
	"github.com/programmism/brainiac/internal/store"
)

// normIdent is the Go counterpart to SQL normExpr (store/consolidation.go):
// lowercase and keep Unicode letters and digits, so "Order Service", "order-service", and
// "OrderService" collapse to one identity key. Kept in sync with normExpr so the
// batch resolver and the review-time merge proposer agree on identity.
func normIdent(s string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(s) {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			b.WriteRune(r)
		}
	}
	return b.String()
}

// resolveBatchDuplicates collapses proposed nodes in the given identity scopes that
// refer to the same entity — same normalized canonical name, or one node's name
// matching another's alias — into a single proposal, folding aliases and repointing
// edges onto the survivor (#431). It runs after a batch of extractions is applied,
// when a whole document set's mentions are visible at once, catching cross-document
// duplicates that per-chunk resolution (exact canonical name only) leaves as
// separate proposals.
//
// Conservative by construction:
//   - it merges only on exact *normalized* string identity (name/alias) — never
//     fuzzy or embedding similarity, which stays a review-time proposal (Consolidate);
//   - it only touches PROPOSED nodes, so nothing live is altered and a human still
//     reviews the merged proposal;
//   - scope is part of the identity key, so same-named entities in different projects
//     never merge (the identity model, #117/#118).
//
// The semantic half — near-synonyms and typos the normalizer cannot see
// ("Postgres"/"PostgreSQL", "k8s"/"Kubernetes") — runs after this exact pass, over
// whatever proposals it left, in resolveBatchSemanticDuplicates (#437).
//
// Returns how many duplicate proposals were retired into a survivor.
func (c *Core) resolveBatchDuplicates(ctx context.Context, scopeKeys []string) (merged int, err error) {
	nodes, err := store.ListProposedNodesInScopes(ctx, c.pool, scopeKeys)
	if err != nil {
		return 0, err
	}
	if len(nodes) < 2 {
		return 0, nil
	}

	uf := newUnionFind(len(nodes))
	keyOwner := make(map[string]int) // scope\x00normIdent -> first node index seen
	for i, n := range nodes {
		scope := model.ScopeKey(n.Discriminators)
		idents := make([]string, 0, 1+len(n.Aliases))
		idents = append(idents, n.CanonicalName)
		idents = append(idents, n.Aliases...)
		for _, id := range idents {
			ni := normIdent(id)
			if ni == "" {
				continue
			}
			k := scope + "\x00" + ni
			if j, ok := keyOwner[k]; ok {
				uf.union(j, i)
			} else {
				keyOwner[k] = i
			}
		}
	}

	merged, err = c.mergeProposalGroups(ctx, nodes, uf.groups())
	if err != nil {
		return 0, err
	}

	// Semantic pass over what the exact pass left (#437). It re-reads the
	// proposals, so the nodes just retired here are already out of the picture.
	semantic, err := c.resolveBatchSemanticDuplicates(ctx, scopeKeys)
	if err != nil {
		return merged, err
	}
	return merged + semantic, nil
}

// unionFind is the disjoint-set over an ordered node slice both resolution passes
// share. Callers pass nodes ordered (created_at, id), so the smallest index in a
// set is the oldest node — kept as the root, and therefore the survivor.
type unionFind struct{ parent []int }

func newUnionFind(n int) *unionFind {
	parent := make([]int, n)
	for i := range parent {
		parent[i] = i
	}
	return &unionFind{parent: parent}
}

func (u *unionFind) find(i int) int {
	for u.parent[i] != i {
		u.parent[i] = u.parent[u.parent[i]]
		i = u.parent[i]
	}
	return i
}

func (u *unionFind) union(a, b int) {
	ra, rb := u.find(a), u.find(b)
	if ra == rb {
		return
	}
	if ra < rb { // keep the smaller (older) index as the root
		u.parent[rb] = ra
	} else {
		u.parent[ra] = rb
	}
}

// groups maps each survivor index to the indices merged into it. Singletons are
// omitted, so an empty result means nothing to merge.
func (u *unionFind) groups() map[int][]int {
	groups := make(map[int][]int)
	for i := range u.parent {
		if r := u.find(i); r != i {
			groups[r] = append(groups[r], i)
		}
	}
	return groups
}

// mergeProposalGroups collapses each group into its survivor in one transaction:
// the dropped proposals' names and aliases fold into the survivor's alias list,
// their proposed edges repoint onto it, and they retire to historical. Returns how
// many proposals were retired.
func (c *Core) mergeProposalGroups(ctx context.Context, nodes []model.Node, groups map[int][]int) (merged int, err error) {
	if len(groups) == 0 {
		return 0, nil
	}
	survivors := make([]model.Node, 0, len(groups))
	err = store.WithTx(ctx, c.pool, func(db store.DBTX) error {
		for rep, drops := range groups {
			survivor := nodes[rep]
			aliases := survivor.Aliases
			for _, m := range drops {
				drop := nodes[m]
				aliases = mergeAliases(aliases, append([]string{drop.CanonicalName}, drop.Aliases...))
			}
			if err := store.UpdateNodeAliases(ctx, db, survivor, aliases); err != nil {
				return err
			}
			survivor.Aliases = aliases
			survivors = append(survivors, survivor)
			for _, m := range drops {
				drop := nodes[m]
				if err := store.RepointProposedEdges(ctx, db, drop.ID, survivor.ID); err != nil {
					return err
				}
				if err := store.UpdateNodeStatus(ctx, db, drop.ID, model.StatusHistorical); err != nil {
					return err
				}
				merged++
			}
		}
		return nil
	})
	if err != nil {
		return 0, err
	}
	c.refreshNodeNames(ctx, survivors...)
	return merged, nil
}
