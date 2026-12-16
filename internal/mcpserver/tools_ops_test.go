package mcpserver

import (
	"context"
	"os"
	"slices"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/programmism/brainiac/internal/core"
	"github.com/programmism/brainiac/internal/plugins/density"
	"github.com/programmism/brainiac/internal/store"
)

// fakeLogs is a LogSource that returns a fixed tail.
type fakeLogs struct{ lines []string }

func (f fakeLogs) Lines(limit int) []string {
	if limit > 0 && limit < len(f.lines) {
		return f.lines[len(f.lines)-limit:]
	}
	return f.lines
}

// connect wires an in-memory client to a server built from opts.
func connect(ctx context.Context, t *testing.T, c *core.Core, opts Options) *mcp.ClientSession {
	t.Helper()
	server := New(c, opts)
	serverT, clientT := mcp.NewInMemoryTransports()
	if _, err := server.Connect(ctx, serverT, nil); err != nil {
		t.Fatalf("server connect: %v", err)
	}
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "t", Version: "0"}, nil).Connect(ctx, clientT, nil)
	if err != nil {
		t.Fatalf("client connect: %v", err)
	}
	t.Cleanup(func() { _ = cs.Close() })
	return cs
}

func toolNames(ctx context.Context, t *testing.T, cs *mcp.ClientSession) map[string]bool {
	t.Helper()
	res, err := cs.ListTools(ctx, nil)
	if err != nil {
		t.Fatalf("list tools: %v", err)
	}
	names := map[string]bool{}
	for _, tool := range res.Tools {
		names[tool.Name] = true
	}
	return names
}

// The operator surface is Layer 1 only: a principal-bound process must not see
// whole-corpus reports, cross-namespace curation, or other tenants' log lines.
func TestOperatorToolsAreLayer1Only(t *testing.T) {
	ctx := context.Background()
	operator := []string{"health", "system_status", "graph", "consolidate", "merge", "split", "edge_status",
		"neighbor_queue", "review_pair", "cross_scope_queue", "dismiss_split"}

	layer1 := toolNames(ctx, t, connect(ctx, t, nil, Options{}))
	for _, name := range operator {
		if !layer1[name] {
			t.Errorf("Layer 1 should expose %q", name)
		}
	}
	if layer1["logs"] {
		t.Error("logs must not be registered without a log source")
	}

	walled := toolNames(ctx, t, connect(ctx, t, nil, Options{
		Principal: &core.Principal{Name: "tenant", Read: []string{"tenant"}, Write: "tenant"},
		Logs:      fakeLogs{lines: []string{"secret"}},
	}))
	for _, name := range append(operator, "logs") {
		if walled[name] {
			t.Errorf("hard isolation must not expose %q", name)
		}
	}
	// The memory verbs stay available under a principal.
	for _, name := range []string{"remember", "link", "recall", "search"} {
		if !walled[name] {
			t.Errorf("hard isolation should still expose %q", name)
		}
	}
}

func TestLogsTool(t *testing.T) {
	ctx := context.Background()
	cs := connect(ctx, t, nil, Options{Logs: fakeLogs{lines: []string{"a", "b", "c"}}})
	if !toolNames(ctx, t, cs)["logs"] {
		t.Fatal("logs tool should be registered when a log source is set")
	}
	out := callTool[logsOut](ctx, t, cs, "logs", map[string]any{"limit": 2})
	if len(out.Lines) != 2 || out.Lines[0] != "b" || out.Lines[1] != "c" {
		t.Fatalf("logs out = %+v", out)
	}
}

// Round-trip of the curation tools against a real database: the librarian pass
// reports what needs attention, and the apply verbs change it.
func TestOperatorToolsRoundTrip(t *testing.T) {
	dsn := os.Getenv("DATABASE_URL")
	if dsn == "" {
		t.Skip("DATABASE_URL not set; skipping operator tools round-trip")
	}
	ctx := context.Background()
	pool, err := store.Connect(ctx, dsn)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	defer pool.Close()
	if err := store.Migrate(ctx, pool); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	if _, err := pool.Exec(ctx, "TRUNCATE edges, nodes, chunks, namespace_usage CASCADE"); err != nil {
		t.Fatalf("truncate: %v", err)
	}
	c := core.New(pool, fakeEmbedder{}, density.New())
	cs := connect(ctx, t, c, Options{})

	edge := callTool[linkOut](ctx, t, cs, "link", map[string]any{
		"from": "Checkout", "type": "depends_on", "to": "PaymentGateway",
		"why": "card capture happens there", "source_uri": "doc://checkout",
	})

	health := callTool[healthOut](ctx, t, cs, "health", map[string]any{})
	if health.Nodes != 2 || health.Edges != 1 {
		t.Fatalf("health = %+v, want 2 nodes / 1 edge", health)
	}

	graph := callTool[graphOut](ctx, t, cs, "graph", map[string]any{})
	if len(graph.Nodes) != 2 || len(graph.Edges) != 1 {
		t.Fatalf("graph = %d node(s), %d edge(s)", len(graph.Nodes), len(graph.Edges))
	}

	// Flag → the pass reports it as stale → confirm clears it.
	callTool[okOut](ctx, t, cs, "edge_status", map[string]any{"edge_id": edge.EdgeID, "action": "flag_stale"})
	rep := callTool[consolidateOut](ctx, t, cs, "consolidate", map[string]any{})
	if rep.Counts["stale"] != 1 || len(rep.Stale) != 1 || rep.Stale[0].ID != edge.EdgeID {
		t.Fatalf("consolidate after flag = %+v", rep)
	}
	// Endpoints come back named: an id alone can't tell a reviewer whether to
	// confirm or retire the relationship.
	if got := rep.Stale[0]; got.From != "Checkout" || got.To != "PaymentGateway" || got.SourceURI != "doc://checkout" {
		t.Fatalf("stale edge should name its endpoints and source: %+v", got)
	}
	tail := callTool[consolidateOut](ctx, t, cs, "consolidate", map[string]any{"limit": 1, "offset": 1})
	if tail.ConsolidationPage == nil || tail.Counts["stale"] != 1 || tail.Limit != 1 || tail.Offset != 1 || tail.NextOffset != 0 || len(tail.Stale) != 0 {
		t.Fatalf("past the stale section: %+v, edges: %v", tail.ConsolidationPage, tail.Stale)
	}
	callTool[okOut](ctx, t, cs, "edge_status", map[string]any{"edge_id": edge.EdgeID, "action": "confirm"})
	if rep := callTool[consolidateOut](ctx, t, cs, "consolidate", map[string]any{}); rep.Counts["stale"] != 0 {
		t.Fatalf("confirm should clear the stale flag, got %+v", rep.Counts)
	}

	// An unknown action is rejected rather than silently ignored.
	res, err := cs.CallTool(ctx, &mcp.CallToolParams{
		Name: "edge_status", Arguments: map[string]any{"edge_id": edge.EdgeID, "action": "delete"},
	})
	if err == nil && !res.IsError {
		t.Fatal("edge_status should reject an unknown action")
	}

	// Unrelated Cyrillic names and names with empty keys must not collide.
	remember := func(name string) rememberOut {
		return callTool[rememberOut](ctx, t, cs, "remember", map[string]any{"canonical_name": name})
	}
	keep := remember("СинийШар")
	for _, name := range []string{"Зелёный куб", "!!!", "???"} {
		if got := remember(name); len(got.Duplicates) != 0 {
			t.Fatalf("remember %q: unexpected duplicates %+v", name, got.Duplicates)
		}
	}
	dup := callTool[struct {
		NodeID     string `json:"node_id"`
		Duplicates []struct {
			NodeID string `json:"node_id"`
			Reason string `json:"reason"`
		} `json:"duplicates"`
	}](ctx, t, cs, "remember", map[string]any{"canonical_name": "СИНИЙ-ШАР"})
	if len(dup.Duplicates) != 1 || dup.Duplicates[0].NodeID != keep.NodeID || dup.Duplicates[0].Reason != "normalized-name" {
		t.Fatalf("remember reported %+v, want a normalized-name duplicate with ID %s", dup.Duplicates, keep.NodeID)
	}
	groups := callTool[consolidateOut](ctx, t, cs, "consolidate", map[string]any{}).MergeGroups
	if len(groups) != 1 || len(groups[0]) != 2 ||
		!slices.ContainsFunc(groups[0], func(n nodeRefDTO) bool { return n.ID == keep.NodeID }) ||
		!slices.ContainsFunc(groups[0], func(n nodeRefDTO) bool { return n.ID == dup.NodeID }) {
		t.Fatalf("consolidate groups = %+v, want one group with %s and %s", groups, keep.NodeID, dup.NodeID)
	}
	// The warning supplies both IDs needed to merge in one call.
	callTool[okOut](ctx, t, cs, "merge", map[string]any{"keep_id": dup.Duplicates[0].NodeID, "drop_id": dup.NodeID})
	after := callTool[healthOut](ctx, t, cs, "health", map[string]any{})
	if after.Nodes != 6 {
		t.Fatalf("after merge: %d current node(s), want 6", after.Nodes)
	}

	// Retire keeps the edge as history rather than deleting it.
	callTool[okOut](ctx, t, cs, "edge_status", map[string]any{"edge_id": edge.EdgeID, "action": "retire"})
	retired := callTool[healthOut](ctx, t, cs, "health", map[string]any{})
	if retired.Edges != 0 || retired.EdgesHistorical != 1 {
		t.Fatalf("after retire: %d current / %d historical edge(s)", retired.Edges, retired.EdgesHistorical)
	}

	for _, name := range []string{"Checkout", "PaymentGateway"} {
		callTool[rememberOut](ctx, t, cs, "remember", map[string]any{"canonical_name": name, "project": "alpha"})
	}
	report := callTool[consolidateOut](ctx, t, cs, "consolidate", map[string]any{"limit": 1})
	if report.Counts["cross_scope_duplicates"] != 2 || len(report.CrossScopeDuplicates) != 1 || len(report.MergeGroups) != 0 {
		t.Fatalf("expected one sampled cross-scope group, two total, and no merge proposals: %+v", report)
	}
	group := report.CrossScopeDuplicates[0]
	if group.Reason != "cross-scope" || len(group.Nodes) != 2 || group.Nodes[0].Scope != "" || group.Nodes[1].Scope != "project=alpha" {
		t.Fatalf("unexpected cross-scope group: %+v", group)
	}
}
