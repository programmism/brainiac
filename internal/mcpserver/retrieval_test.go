// Regression tests for recall provenance and the direct lookup response contract.

package mcpserver

import (
	"context"
	"encoding/json"
	"os"
	"slices"
	"testing"

	"github.com/programmism/brainiac/internal/core"
	"github.com/programmism/brainiac/internal/model"
	"github.com/programmism/brainiac/internal/plugins/density"
	"github.com/programmism/brainiac/internal/store"
)

func TestRetrievalOutputSchema(t *testing.T) {
	ctx := context.Background()
	cs := connect(ctx, t, nil, Options{})
	res, err := cs.ListTools(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	type property struct {
		Type       json.RawMessage     `json:"type"`
		Properties map[string]property `json:"properties"`
		Items      *property           `json:"items"`
		Required   []string            `json:"required"`
	}
	hasType := func(p property, typ string) bool {
		if string(p.Type) == `"`+typ+`"` {
			return true
		}
		var types []string
		return json.Unmarshal(p.Type, &types) == nil && slices.Contains(types, typ)
	}
	schemas := make(map[string]property)
	for _, tool := range res.Tools {
		if tool.Name != "get_node" && tool.Name != "recall" {
			continue
		}
		data, err := json.Marshal(tool.OutputSchema)
		if err != nil {
			t.Fatal(err)
		}
		var schema property
		if err := json.Unmarshal(data, &schema); err != nil {
			t.Fatal(err)
		}
		schemas[tool.Name] = schema
	}
	lookup := schemas["get_node"].Properties
	if !hasType(lookup["node"], "object") || hasType(lookup["node"], "array") ||
		!hasType(lookup["candidates"], "array") || lookup["candidates"].Items == nil ||
		!hasType(*lookup["candidates"].Items, "object") || slices.Contains(schemas["get_node"].Required, "candidates") {
		t.Fatalf("get_node must have a single node object and a separate candidates array: %v", lookup)
	}
	recalled := schemas["recall"].Properties["nodes"].Items
	if recalled == nil || !hasType(recalled.Properties["canonical_name"], "string") ||
		!hasType(recalled.Properties["reason"], "string") || !hasType(recalled.Properties["distance"], "number") {
		t.Fatalf("recall node schema missing name or match provenance: %v", recalled)
	}
	for _, name := range []string{"recall", "get_node"} {
		edge := schemas[name].Properties["edges"].Items
		for _, field := range []string{"from", "from_project", "from_status", "to", "to_project", "to_status", "status"} {
			if edge == nil || !hasType(edge.Properties[field], "string") {
				t.Errorf("%s edge schema missing string field %s", name, field)
			}
		}
	}
}

func TestMCPRetrievalGraphMetadata(t *testing.T) {
	dsn := os.Getenv("DATABASE_URL")
	if dsn == "" {
		t.Skip("DATABASE_URL not set; skipping MCP retrieval integration test")
	}
	ctx := context.Background()
	pool, err := store.Connect(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	if err := store.Migrate(ctx, pool); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, "TRUNCATE edges, nodes, chunks, namespace_usage CASCADE"); err != nil {
		t.Fatal(err)
	}
	c := core.New(pool, fakeEmbedder{}, density.New())
	cs := connect(ctx, t, c, Options{})
	remember := func(name string, fields map[string]any) string {
		t.Helper()
		fields["canonical_name"] = name
		return callTool[rememberOut](ctx, t, cs, "remember", fields).NodeID
	}
	const query = "transport bridge"
	global := remember("Relay", map[string]any{})
	project := remember("Relay", map[string]any{"project": "amber", "aliases": []string{query}, "summary": query})
	variant := remember("Relay", map[string]any{"project": "amber", "discriminators": map[string]string{"env": "test"}})
	other := remember("Relay", map[string]any{"project": "cobalt"})
	semantic := remember("Index", map[string]any{"summary": query})
	retired := remember("Queue", map[string]any{"project": "cobalt"})
	if err := store.UpdateNodeStatus(ctx, pool, retired, model.StatusHistorical); err != nil {
		t.Fatal(err)
	}
	remember("Queue", map[string]any{"project": "cobalt"})
	if err := store.InsertEdge(ctx, pool, &model.Edge{FromID: project, ToID: retired, Type: "feeds", Why: "buffers messages"}); err != nil {
		t.Fatal(err)
	}

	rec := callTool[recallOut](ctx, t, cs, "recall", map[string]any{"query": query})
	if len(rec.Nodes) != 2 || rec.Nodes[0].ID != project || rec.Nodes[0].Reason != "mention" || rec.Nodes[0].Distance != nil ||
		rec.Nodes[1].ID != semantic || rec.Nodes[1].Reason != "semantic" || rec.Nodes[1].Distance == nil || *rec.Nodes[1].Distance != 0 {
		t.Fatalf("unexpected recall matches: %+v", rec.Nodes)
	}
	checkEdge := func(edges []edgeDTO) {
		t.Helper()
		if len(edges) != 1 {
			t.Fatalf("expected one edge, got %+v", edges)
		}
		e := edges[0]
		if e.From != "Relay" || e.FromProject != "amber" || e.FromStatus != "current" ||
			e.To != "Queue" || e.ToProject != "cobalt" || e.ToStatus != "historical" || e.Status != "current" {
			t.Fatalf("unexpected edge metadata: %+v", e)
		}
	}
	checkEdge(rec.Edges)
	byID := callTool[getNodeOut](ctx, t, cs, "get_node", map[string]any{"id": project})
	checkEdge(byID.Edges)
	if byID.Node == nil || byID.Node.ID != project || len(byID.Candidates) != 0 {
		t.Fatalf("unexpected ID lookup: %+v", byID)
	}

	checkCandidates := func(out getNodeOut, primary string, ids ...string) {
		t.Helper()
		if !out.Found || out.Node == nil || out.Node.ID != primary ||
			len(out.Candidates) != len(ids) || out.Candidates[0].ID != primary {
			t.Fatalf("unexpected name lookup: %+v", out)
		}
		got := make(map[string]bool)
		for _, candidate := range out.Candidates {
			got[candidate.ID] = true
		}
		for _, id := range ids {
			if !got[id] {
				t.Errorf("missing candidate %s in %+v", id, out.Candidates)
			}
		}
	}
	checkCandidates(callTool[getNodeOut](ctx, t, cs, "get_node", map[string]any{"name": "Relay"}), global, global, project, variant, other)
	checkCandidates(callTool[getNodeOut](ctx, t, cs, "get_node", map[string]any{"name": "Relay", "project": "amber"}), project, global, project, variant)

	walled := connect(ctx, t, c, Options{Principal: &core.Principal{Read: []string{"amber"}}})
	out := callTool[getNodeOut](ctx, t, walled, "get_node", map[string]any{"name": "Relay"})
	if out.Node == nil {
		t.Fatal("expected a visible primary match")
	}
	checkCandidates(out, out.Node.ID, project, variant)
	visible := callTool[getNodeOut](ctx, t, walled, "get_node", map[string]any{"id": project})
	if len(visible.Edges) != 0 {
		t.Fatalf("cross-project edge leaked: %+v", visible.Edges)
	}
}
