// Curation tools: consolidate, merge, split, edge_status — the librarian pass
// and the actions that apply its proposals. These mirror the WebUI's
// Consolidate tab so an agent can tidy the graph it writes into.

package mcpserver

import (
	"context"
	"fmt"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/programmism/brainiac/internal/core"
	"github.com/programmism/brainiac/internal/model"
)

type consolidateIn struct {
	Refresh bool `json:"refresh,omitempty" jsonschema:"also re-flag edges whose source document changed since they were recorded (the one write this makes; reversible with edge_status confirm). Default false — report only."`
	Limit   int  `json:"limit,omitempty" jsonschema:"page size per section (default 10, maximum 100); counts describe the full report"`
	Offset  int  `json:"offset,omitempty" jsonschema:"items to skip in each ranked section (default 0); pass next_offset from the previous page to continue"`
}

type nodeRefDTO struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Type string `json:"type,omitempty"`
}

// edgeRefDTO names both endpoints, not just the edge id: a caller deciding
// between confirm and retire has to know what the relationship connects.
type edgeRefDTO struct {
	ID        string `json:"id"`
	From      string `json:"from"`
	Type      string `json:"type"`
	To        string `json:"to"`
	Why       string `json:"why,omitempty"`
	SourceURI string `json:"source_uri,omitempty"`
}
type conflictDTO struct {
	From   string `json:"from"`
	Type   string `json:"type"`
	ToA    string `json:"to_a"`
	ToB    string `json:"to_b"`
	EdgeA  string `json:"edge_a"`
	EdgeB  string `json:"edge_b"`
	Reason string `json:"reason"`
}
type rollupCandidateDTO struct {
	NodeID    string `json:"node_id"`
	Name      string `json:"name"`
	EdgeCount int    `json:"edge_count"`
}
type splitCandidateDTO struct {
	Node  nodeRefDTO   `json:"node"`
	Edges []edgeRefDTO `json:"edges"`
}

// agingEdgeDTO is an edge with how fresh its claim still is: 1 right after it
// was asserted or confirmed, halving over the half-life for its type.
type agingEdgeDTO struct {
	edgeRefDTO
	Freshness float64 `json:"freshness"`
}

// consolidateOut carries a ranked page and the full totals for each section.
type consolidateOut struct {
	*core.ConsolidationPage
	MergeGroups          [][]nodeRefDTO             `json:"merge_groups,omitempty"`
	Splits               []splitCandidateDTO        `json:"splits,omitempty"`
	Conflicts            []conflictDTO              `json:"conflicts,omitempty"`
	Stale                []edgeRefDTO               `json:"stale,omitempty"`
	Aging                []agingEdgeDTO             `json:"aging,omitempty"`
	Orphans              []nodeRefDTO               `json:"orphans,omitempty"`
	Rollups              []rollupCandidateDTO       `json:"rollups,omitempty"`
	CrossScopeDuplicates []core.CrossScopeDuplicate `json:"cross_scope_duplicates,omitempty"`
}

func nodeRef(n model.Node) nodeRefDTO {
	return nodeRefDTO{ID: n.ID, Name: n.CanonicalName, Type: n.Type}
}

// edgeRef renders an edge with its endpoints resolved through the report's name
// map, falling back to the raw id when a name is missing (a deleted endpoint).
func edgeRef(e model.Edge, names map[string]string) edgeRefDTO {
	name := func(id string) string {
		if n := names[id]; n != "" {
			return n
		}
		return id
	}
	return edgeRefDTO{ID: e.ID, From: name(e.FromID), Type: e.Type, To: name(e.ToID), Why: e.Why, SourceURI: e.SourceURI}
}

func consolidateTool(c *core.Core) mcp.ToolHandlerFor[consolidateIn, consolidateOut] {
	return func(ctx context.Context, _ *mcp.CallToolRequest, in consolidateIn) (*mcp.CallToolResult, consolidateOut, error) {
		r, err := c.ConsolidatePage(ctx, in.Refresh, in.Limit, in.Offset)
		if err != nil {
			return nil, consolidateOut{}, err
		}
		out := consolidateOut{ConsolidationPage: r.ConsolidationPage, CrossScopeDuplicates: r.CrossScopeDuplicates}
		for _, g := range r.MergeGroups {
			group := make([]nodeRefDTO, 0, len(g))
			for _, n := range g {
				group = append(group, nodeRef(n))
			}
			out.MergeGroups = append(out.MergeGroups, group)
		}
		for _, s := range r.Splits {
			sc := splitCandidateDTO{Node: nodeRef(s.Node)}
			for _, e := range s.Edges {
				sc.Edges = append(sc.Edges, edgeRef(e.Edge, r.EndpointNames))
			}
			out.Splits = append(out.Splits, sc)
		}
		for _, cf := range r.Conflicts {
			out.Conflicts = append(out.Conflicts, conflictDTO{From: cf.From, Type: cf.Type, ToA: cf.ToA, ToB: cf.ToB, EdgeA: cf.EdgeA, EdgeB: cf.EdgeB, Reason: cf.Reason})
		}
		for _, e := range r.Stale {
			out.Stale = append(out.Stale, edgeRef(e, r.EndpointNames))
		}
		for _, e := range r.Aging {
			out.Aging = append(out.Aging, agingEdgeDTO{
				edgeRefDTO: edgeRef(e.Edge, r.EndpointNames),
				Freshness:  e.Freshness,
			})
		}
		for _, n := range r.Orphans {
			out.Orphans = append(out.Orphans, nodeRef(n))
		}
		for _, rc := range r.Rollups {
			out.Rollups = append(out.Rollups, rollupCandidateDTO{NodeID: rc.NodeID, Name: rc.Name, EdgeCount: rc.EdgeCount})
		}
		summary := fmt.Sprintf("%d merge group(s), %d cross-scope duplicate group(s), %d conflict(s), %d stale, %d aging, %d orphan(s), %d split and %d rollup candidate(s)",
			r.Counts["merge_groups"], r.Counts["cross_scope_duplicates"], r.Counts["conflicts"], r.Counts["stale"], r.Counts["aging"], r.Counts["orphans"], r.Counts["splits"], r.Counts["rollups"])
		if r.NextOffset != 0 {
			summary += fmt.Sprintf(". Next offset: %d", r.NextOffset)
		}
		return text(summary), out, nil
	}
}

type mergeIn struct {
	KeepID string `json:"keep_id" jsonschema:"id of the entity to keep"`
	DropID string `json:"drop_id" jsonschema:"id of the duplicate to fold into it; its edges and aliases move to the kept entity"`
}
type okOut struct {
	OK bool `json:"ok"`
}

func mergeTool(c *core.Core) mcp.ToolHandlerFor[mergeIn, okOut] {
	return func(ctx context.Context, _ *mcp.CallToolRequest, in mergeIn) (*mcp.CallToolResult, okOut, error) {
		if err := c.ApplyMerge(ctx, in.KeepID, in.DropID); err != nil {
			return nil, okOut{}, err
		}
		return text(fmt.Sprintf("merged %s into %s", in.DropID, in.KeepID)), okOut{OK: true}, nil
	}
}

type splitIn struct {
	NodeID string            `json:"node_id" jsonschema:"id of the conflated entity to split"`
	Axis   string            `json:"axis" jsonschema:"the new identity axis the children differ by, e.g. env"`
	Routes map[string]string `json:"routes" jsonschema:"edge id -> axis value, e.g. {\"<edge-id>\":\"prod\"}; unlisted edges stay on the parent, and a parent left with none is retired"`
}
type splitChildDTO struct {
	NodeID string `json:"node_id"`
	Name   string `json:"name"`
	Value  string `json:"value"`
	Edges  int    `json:"edges"`
}
type splitOut struct {
	Children      []splitChildDTO `json:"children"`
	ParentRetired bool            `json:"parent_retired"`
}

func splitTool(c *core.Core) mcp.ToolHandlerFor[splitIn, splitOut] {
	return func(ctx context.Context, _ *mcp.CallToolRequest, in splitIn) (*mcp.CallToolResult, splitOut, error) {
		res, err := c.Split(ctx, in.NodeID, in.Axis, in.Routes)
		if err != nil {
			return nil, splitOut{}, err
		}
		out := splitOut{ParentRetired: res.ParentRetired}
		for _, ch := range res.Children {
			out.Children = append(out.Children, splitChildDTO{NodeID: ch.Node.ID, Name: ch.Node.CanonicalName, Value: ch.Value, Edges: ch.Edges})
		}
		return text(fmt.Sprintf("split into %d child entity/ies along %q", len(out.Children), in.Axis)), out, nil
	}
}

type edgeStatusIn struct {
	EdgeID string `json:"edge_id" jsonschema:"id of the relationship"`
	Action string `json:"action" jsonschema:"confirm (clear the stale flag and mark it checked today), flag_stale (mark for review), or retire (mark historical — kept, not deleted)"`
}

func edgeStatusTool(c *core.Core) mcp.ToolHandlerFor[edgeStatusIn, okOut] {
	return func(ctx context.Context, _ *mcp.CallToolRequest, in edgeStatusIn) (*mcp.CallToolResult, okOut, error) {
		var err error
		switch in.Action {
		case "confirm":
			err = c.Confirm(ctx, in.EdgeID)
		case "flag_stale":
			err = c.FlagStale(ctx, in.EdgeID)
		case "retire":
			err = c.RetireEdge(ctx, in.EdgeID)
		default:
			return nil, okOut{}, fmt.Errorf("action must be confirm, flag_stale or retire, got %q", in.Action)
		}
		if err != nil {
			return nil, okOut{}, err
		}
		return text(fmt.Sprintf("%s edge %s", in.Action, in.EdgeID)), okOut{OK: true}, nil
	}
}
