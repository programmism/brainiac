// Entity tools: get_node, rollup, supersede, disambiguate.

package mcpserver

import (
	"context"
	"fmt"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/programmism/brainiac/internal/core"
	"github.com/programmism/brainiac/internal/model"
)

type getNodeIn struct {
	Name    string `json:"name,omitempty" jsonschema:"the entity's canonical name (optionally scoped by project); or pass id instead"`
	ID      string `json:"id,omitempty" jsonschema:"the entity's node id (alternative to name)"`
	Project string `json:"project,omitempty" jsonschema:"scope a name lookup to this project, then fall back to global"`
	AsOf    string `json:"as_of,omitempty" jsonschema:"answer as of a past instant (RFC3339 or YYYY-MM-DD): only relationships live at that time — 'what did we think about X on date Y'"`
}
type getNodeOut struct {
	Found      bool      `json:"found"`
	Node       *nodeDTO  `json:"node,omitempty"`
	Candidates []nodeDTO `json:"candidates,omitempty" jsonschema:"all visible matches for an ambiguous name, including the selected node"`
	// Trust is "untrusted" when this entity is known only through untrusted content
	// (#375) — treat its attributes as claims to weigh; omitted when trusted.
	Trust string    `json:"trust,omitempty"`
	Edges []edgeDTO `json:"edges"`
}

func getNodeTool(c *core.Core) mcp.ToolHandlerFor[getNodeIn, getNodeOut] {
	return func(ctx context.Context, _ *mcp.CallToolRequest, in getNodeIn) (*mcp.CallToolResult, getNodeOut, error) {
		var det *core.NodeDetail
		var err error
		if in.AsOf != "" {
			asOf, perr := parseAsOf(in.AsOf)
			if perr != nil {
				return nil, getNodeOut{}, perr
			}
			det, err = c.GetNodeAsOf(ctx, in.ID, in.Name, in.Project, asOf)
		} else {
			det, err = c.GetNode(ctx, in.ID, in.Name, in.Project)
		}
		if err != nil {
			return nil, getNodeOut{}, err
		}
		if det == nil {
			ref := in.Name
			if ref == "" {
				ref = in.ID
			}
			return text(fmt.Sprintf("no entity found for %q", ref)), getNodeOut{Found: false, Edges: []edgeDTO{}}, nil
		}
		n := det.Node
		dto := toNodeDTO(n)
		out := getNodeOut{
			Found: true,
			Node:  &dto,
			Trust: untrustedTag(det.Trust),
			Edges: make([]edgeDTO, 0, len(det.Edges)),
		}
		for _, candidate := range det.Candidates {
			out.Candidates = append(out.Candidates, toNodeDTO(candidate))
		}
		for _, e := range det.Edges {
			out.Edges = append(out.Edges, toEdgeDTO(e))
		}
		return text(fmt.Sprintf("%s [%s]: %d alias(es), %d edge(s)", n.CanonicalName, n.Type, len(n.Aliases), len(out.Edges))), out, nil
	}
}

type rollupIn struct {
	NodeID string `json:"node_id" jsonschema:"the hub entity's node id (from recall/get_node)"`
	Text   string `json:"text" jsonschema:"the 'current state of X' synthesis to record"`
}
type rollupOut struct {
	NodeID        string `json:"node_id"`
	CanonicalName string `json:"canonical_name"`
	Rollup        string `json:"rollup"`
}

func rollupTool(c *core.Core) mcp.ToolHandlerFor[rollupIn, rollupOut] {
	return func(ctx context.Context, _ *mcp.CallToolRequest, in rollupIn) (*mcp.CallToolResult, rollupOut, error) {
		node, err := c.Rollup(ctx, in.NodeID, in.Text)
		if err != nil {
			return nil, rollupOut{}, err
		}
		return text(fmt.Sprintf("rolled up %s", node.CanonicalName)),
			rollupOut{NodeID: node.ID, CanonicalName: node.CanonicalName, Rollup: node.Rollup}, nil
	}
}

func supersedeTool(c *core.Core) mcp.ToolHandlerFor[supersedeIn, supersedeOut] {
	return func(ctx context.Context, _ *mcp.CallToolRequest, in supersedeIn) (*mcp.CallToolResult, supersedeOut, error) {
		if err := c.Supersede(ctx, in.OldID, in.NewID, in.Why, in.Author); err != nil {
			return nil, supersedeOut{}, err
		}
		return text("superseded"), supersedeOut{OK: true}, nil
	}
}

func disambiguateTool(c *core.Core) mcp.ToolHandlerFor[disambiguateIn, disambiguateOut] {
	return func(ctx context.Context, _ *mcp.CallToolRequest, in disambiguateIn) (*mcp.CallToolResult, disambiguateOut, error) {
		node, err := c.Disambiguate(ctx, in.NodeID, core.Discriminators(in.Project, in.Discriminators))
		if err != nil {
			return nil, disambiguateOut{}, err
		}
		scope := model.ScopeKey(node.Discriminators)
		return text(fmt.Sprintf("re-scoped %q to %q", node.CanonicalName, scope)), disambiguateOut{NodeID: node.ID, ScopeKey: scope}, nil
	}
}

func moveNodeTool(c *core.Core) mcp.ToolHandlerFor[moveNodeIn, moveNodeOut] {
	return func(ctx context.Context, _ *mcp.CallToolRequest, in moveNodeIn) (*mcp.CallToolResult, moveNodeOut, error) {
		res, err := c.MoveNode(ctx, in.NodeID, core.MoveTarget{Project: in.ToProject, Global: in.ToGlobal})
		if err != nil {
			return nil, moveNodeOut{}, err
		}
		return text(moveSummary(res)), moveNodeOut{
			NodeID:            res.Node.ID,
			ScopeKey:          model.ScopeKey(res.Node.Discriminators),
			Moved:             res.Moved,
			CrossingEdges:     res.CrossingEdges,
			SameNameElsewhere: res.SameNameElsewhere,
		}, nil
	}
}

// moveSummary is the sentence a client reads: what moved, plus the two things
// the move may have left behind that nothing else would tell them about.
func moveSummary(res *core.MoveResult) string {
	if !res.Moved {
		return fmt.Sprintf("%q is already in %s — nothing moved", res.Node.CanonicalName, core.Where(res.To))
	}
	out := fmt.Sprintf("moved %q from %s to %s", res.Node.CanonicalName, core.Where(res.From), core.Where(res.To))
	if res.CrossingEdges > 0 {
		out += fmt.Sprintf("; %d relationship(s) now join two different projects", res.CrossingEdges)
	}
	if len(res.SameNameElsewhere) > 0 {
		out += fmt.Sprintf("; the same name also lives in %d other scope(s)", len(res.SameNameElsewhere))
	}
	return out
}
