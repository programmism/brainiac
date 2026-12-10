// Exercise the audit trail through registered tools and principal middleware.

package mcpserver

import (
	"context"
	"os"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/programmism/brainiac/internal/core"
	"github.com/programmism/brainiac/internal/plugins/density"
	"github.com/programmism/brainiac/internal/store"
)

func TestAuditToolCalls(t *testing.T) {
	dsn := os.Getenv("DATABASE_URL")
	if dsn == "" {
		t.Skip("DATABASE_URL not set; skipping MCP audit test")
	}
	ctx := context.Background()
	pool, err := store.Connect(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	if err := store.Migrate(ctx, pool); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, "TRUNCATE audit_log, edges, nodes, chunks, namespace_usage CASCADE"); err != nil {
		t.Fatal(err)
	}
	c := core.New(pool, fakeEmbedder{}, density.New())
	actor := &core.Principal{Name: "fixture-actor", Read: []string{"fixture-project"}, Write: "fixture-project"}
	scoped := connect(ctx, t, c, Options{Principal: actor})
	ops := connect(ctx, t, c, Options{Logs: fakeLogs{lines: []string{"fixture log line"}}})

	capture := callTool[captureOut](ctx, t, scoped, "capture", map[string]any{
		"subject": "Fixture Service", "relation": "uses", "object": "Fixture Queue",
		"why": "buffers fixture events",
	})
	callTool[recallOut](ctx, t, scoped, "recall", map[string]any{"query": "fixture query"})
	callTool[consolidateOut](ctx, t, ops, "consolidate", map[string]any{})
	callTool[consolidateOut](ctx, t, ops, "consolidate", map[string]any{"refresh": true})
	for _, action := range []string{"flag_stale", "confirm", "retire"} {
		callTool[okOut](ctx, t, ops, "edge_status", map[string]any{"edge_id": capture.EdgeID, "action": action})
	}
	// A valid ID with no matching row preserves the old result without logging a write.
	callTool[okOut](ctx, t, ops, "edge_status", map[string]any{
		"edge_id": "00000000-0000-0000-0000-000000000001", "action": "confirm",
	})
	res, err := ops.CallTool(ctx, &mcp.CallToolParams{
		Name: "edge_status", Arguments: map[string]any{"edge_id": capture.EdgeID, "action": "invalid"},
	})
	if err == nil && !res.IsError {
		t.Fatal("invalid edge status action succeeded")
	}
	callTool[logsOut](ctx, t, ops, "logs", map[string]any{})

	want := []store.AuditEntry{
		{Operation: "logs", Principal: "operator"},
		{Operation: "retire_edge", Principal: "operator", Target: capture.EdgeID},
		{Operation: "confirm", Principal: "operator", Target: capture.EdgeID},
		{Operation: "flag_stale", Principal: "operator", Target: capture.EdgeID},
		{Operation: "consolidate", Principal: "operator", Target: "refresh"},
		{Operation: "consolidate", Principal: "operator", Target: "report"},
		{Operation: "recall", Principal: actor.Name},
		{Operation: "capture", Principal: actor.Name, Target: capture.EdgeID, Namespace: actor.Write},
		{Operation: "link", Principal: actor.Name, Target: "Fixture Service -uses-> Fixture Queue", Namespace: actor.Write},
	}
	got, err := c.AuditLog(ctx, 20)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != len(want) {
		t.Fatalf("audit entries = %+v, want %d rows", got, len(want))
	}
	for i := range want {
		want[i].At = got[i].At
		want[i].SchemaVersion = 2
		if got[i] != want[i] {
			t.Errorf("entry %d = %+v, want %+v", i, got[i], want[i])
		}
	}
}
