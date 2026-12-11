package core

import (
	"context"
	"fmt"
	"time"

	"github.com/programmism/brainiac/internal/model"
	"github.com/programmism/brainiac/internal/store"
)

// RollupMinEdges is the edge count at which a node becomes a rollup candidate.
const RollupMinEdges = 5

// Conflict is a contradiction with endpoint names resolved for review. EdgeA/
// EdgeB are the two edge ids (to ToA / ToB) so a client can retire the losing
// side (#148).
type Conflict struct {
	From  string `json:"from"`
	Type  string `json:"type"`
	ToA   string `json:"to_a"`
	ToB   string `json:"to_b"`
	EdgeA string `json:"edge_a"`
	EdgeB string `json:"edge_b"`
}

// SplitCandidate is a node whose edges contradict — a possible conflation of two
// entities that should be split by a discriminator (§8, #127). Its current edges
// are included so a reviewer can route them.
type SplitCandidate struct {
	Node  model.Node `json:"node"`
	Edges []EdgeView `json:"edges"`
}

// ConsolidationReport is the librarian pass output — all human-reviewable, none
// applied automatically (§11).
type ConsolidationReport struct {
	*ConsolidationPage
	MergeGroups          [][]model.Node          `json:"merge_groups"`
	Splits               []SplitCandidate        `json:"splits"`
	Conflicts            []Conflict              `json:"conflicts"`
	Stale                []model.Edge            `json:"stale"`
	Rollups              []store.RollupCandidate `json:"rollups"`
	CrossScopeDuplicates []CrossScopeDuplicate   `json:"cross_scope_duplicates,omitempty"`
	// Aging edges: current, unflagged edges not confirmed within EdgeStaleAge — the
	// time-based staleness sweep that catches chat/vanished-source edges the
	// source-change path never ages out (#263). Orphans: current nodes with no
	// current edge, candidates for cleanup or a fresh link.
	Aging   []model.Edge `json:"aging"`
	Orphans []model.Node `json:"orphans"`
	// EndpointNames maps a node id to its canonical name for every endpoint of the
	// edges in Stale, Aging and the split candidates. Edges carry ids only,
	// and a reviewer — human or agent — cannot judge "confirm or retire?" from an
	// id, so the lookup belongs here rather than in each client.
	EndpointNames map[string]string `json:"endpoint_names,omitempty"`
}

// EdgeStaleAge is how long an edge may go without confirmation before the
// time-based sweep flags it for review (#263). A decision unrevisited for this
// long is worth a human glance even if its source never changed. Review-only.
const EdgeStaleAge = 180 * 24 * time.Hour

// Consolidate runs the librarian pass over the graph (small, not the corpus):
// merge candidates, conflicts, staleness flags, split, and rollup candidates. It
// only proposes; ApplyMerge/Supersede/Confirm apply a reviewer's decisions (§11).
// With refresh=true it first re-flags edges whose source changed — the one WRITE
// (§8.3, #147, review-only, reversible via Confirm) — so the read-only WebUI GET
// passes false and only the operator path (CLI / scheduled pass) refreshes; the
// report itself never mutates the graph (#262).
func (c *Core) Consolidate(ctx context.Context, refresh bool) (*ConsolidationReport, error) {
	return c.consolidate(ctx, refresh, nil)
}

func (c *Core) consolidate(ctx context.Context, refresh bool, page *ConsolidationPage) (*ConsolidationReport, error) {
	if refresh {
		// Auto-flag edges whose source changed since we last recorded/confirmed
		// them (§8.3, #147) so they surface in the Stale list alongside manual
		// flags. Flags for review only — never mutates the edge's meaning.
		if _, err := store.FlagStaleBySource(ctx, c.pool); err != nil {
			return nil, fmt.Errorf("flag stale by source: %w", err)
		}
		c.audit(ctx, "consolidate", "refresh", "")
	}
	merges, err := store.ProposeNodeMerges(ctx, c.pool)
	if err != nil {
		return nil, fmt.Errorf("propose merges: %w", err)
	}
	semantic, err := store.ProposeSemanticMergeCandidates(ctx, c.pool, SemanticDupThreshold)
	if err != nil {
		return nil, fmt.Errorf("propose semantic merges: %w", err)
	}
	merges = rankMergeGroups(merges, semantic)
	crossScope, err := c.crossScopeDuplicates(ctx)
	if err != nil {
		return nil, fmt.Errorf("find cross-scope duplicates: %w", err)
	}
	conflictRows, err := store.FindConflicts(ctx, c.pool)
	if err != nil {
		return nil, fmt.Errorf("find conflicts: %w", err)
	}
	stale, err := store.FindStaleEdges(ctx, c.pool)
	if err != nil {
		return nil, fmt.Errorf("find stale: %w", err)
	}
	rollups, err := store.FindRollupCandidates(ctx, c.pool, RollupMinEdges)
	if err != nil {
		return nil, fmt.Errorf("find rollups: %w", err)
	}
	aging, err := store.FindAgingEdges(ctx, c.pool, time.Now().Add(-EdgeStaleAge))
	if err != nil {
		return nil, fmt.Errorf("find aging edges: %w", err)
	}
	orphans, err := store.FindOrphanNodes(ctx, c.pool)
	if err != nil {
		return nil, fmt.Errorf("find orphan nodes: %w", err)
	}
	splitIDs, err := store.ProposeNodeSplits(ctx, c.pool)
	if err != nil {
		return nil, fmt.Errorf("propose splits: %w", err)
	}
	rankConflictsAndSplits(conflictRows, splitIDs)
	rankStaleEdges(stale)
	rankStaleEdges(aging)
	rankOrphans(orphans)
	rankRollups(rollups)

	if page != nil {
		page.setCounts(map[string]int{
			"cross_scope_duplicates": len(crossScope),
			"merge_groups":           len(merges), "splits": len(splitIDs), "conflicts": len(conflictRows),
			"stale": len(stale), "aging": len(aging), "orphans": len(orphans), "rollups": len(rollups),
		})
		merges = pageItems(page, merges)
		crossScope = pageItems(page, crossScope)
		splitIDs = pageItems(page, splitIDs)
		conflictRows = pageItems(page, conflictRows)
		stale = pageItems(page, stale)
		aging = pageItems(page, aging)
		orphans = pageItems(page, orphans)
		rollups = pageItems(page, rollups)
	}

	names := make(map[string]string)
	conflicts := make([]Conflict, 0, len(conflictRows))
	for _, r := range conflictRows {
		conflicts = append(conflicts, Conflict{
			From:  c.nodeName(ctx, names, r.FromID),
			Type:  r.Type,
			ToA:   c.nodeName(ctx, names, r.ToA),
			ToB:   c.nodeName(ctx, names, r.ToB),
			EdgeA: r.EdgeA,
			EdgeB: r.EdgeB,
		})
	}

	splits := make([]SplitCandidate, 0, len(splitIDs))
	for _, id := range splitIDs {
		node, err := store.GetNodeByID(ctx, c.pool, id)
		if err != nil {
			return nil, fmt.Errorf("load split candidate: %w", err)
		}
		if node == nil {
			continue
		}
		edges, err := store.EdgesForNode(ctx, c.pool, id, false, maxEdgesPerNode, store.NoWall())
		if err != nil {
			return nil, fmt.Errorf("load split edges: %w", err)
		}
		evs := make([]EdgeView, 0, len(edges))
		for _, e := range edges {
			evs = append(evs, EdgeView{
				Edge:     e,
				FromName: c.nodeName(ctx, names, e.FromID),
				ToName:   c.nodeName(ctx, names, e.ToID),
			})
		}
		splits = append(splits, SplitCandidate{Node: *node, Edges: evs})
	}

	// Resolve the endpoints of the flagged edges in one round-trip (the per-id
	// cache above already holds the conflict and split endpoints).
	missing := make([]string, 0, 2*(len(stale)+len(aging)))
	for _, e := range append(append([]model.Edge{}, stale...), aging...) {
		for _, id := range []string{e.FromID, e.ToID} {
			if _, ok := names[id]; !ok {
				names[id] = ""
				missing = append(missing, id)
			}
		}
	}
	if len(missing) > 0 {
		resolved, err := store.NodeNamesByIDs(ctx, c.pool, missing)
		if err != nil {
			return nil, fmt.Errorf("resolve edge endpoints: %w", err)
		}
		for id, name := range resolved {
			names[id] = name
		}
	}

	if !refresh {
		c.audit(ctx, "consolidate", "report", "")
	}
	return &ConsolidationReport{
		ConsolidationPage: page,
		MergeGroups:       merges, Splits: splits, Conflicts: conflicts, Stale: stale,
		CrossScopeDuplicates: crossScope,
		Rollups:              rollups, Aging: aging, Orphans: orphans, EndpointNames: names,
	}, nil
}

// nodeName resolves a node id to its canonical name, caching lookups.
func (c *Core) nodeName(ctx context.Context, cache map[string]string, id string) string {
	if name, ok := cache[id]; ok {
		return name
	}
	node, err := store.GetNodeByID(ctx, c.pool, id)
	if err != nil || node == nil {
		return ""
	}
	cache[id] = node.CanonicalName
	return node.CanonicalName
}

// ApplyMerge merges the drop node into the keep node: its edges are repointed,
// its name/aliases folded into keep, and it is marked historical (reversible,
// alias history kept — §11.1). Atomic.
func (c *Core) ApplyMerge(ctx context.Context, keepID, dropID string) error {
	if keepID == "" || dropID == "" {
		return fmt.Errorf("merge requires both keep and drop ids")
	}
	if keepID == dropID {
		return fmt.Errorf("cannot merge a node into itself")
	}
	var survivor *model.Node
	err := store.WithTx(ctx, c.pool, func(db store.DBTX) error {
		// Both nodes must be in the caller's own namespace (#265).
		keep, err := c.assertNodeWritable(ctx, db, keepID)
		if err != nil {
			return err
		}
		drop, err := c.assertNodeWritable(ctx, db, dropID)
		if err != nil {
			return err
		}
		merged := mergeAliases(keep.Aliases, append([]string{drop.CanonicalName}, drop.Aliases...))
		if err := store.UpdateNodeAliases(ctx, db, *keep, merged); err != nil {
			return err
		}
		keep.Aliases = merged
		survivor = keep
		if err := store.RepointEdges(ctx, db, drop.ID, keep.ID); err != nil {
			return err
		}
		return store.UpdateNodeStatus(ctx, db, drop.ID, model.StatusHistorical)
	})
	if err == nil {
		c.refreshNodeNames(ctx, *survivor)
		c.audit(ctx, "merge", dropID+" into "+keepID, "")
	}
	return err
}
