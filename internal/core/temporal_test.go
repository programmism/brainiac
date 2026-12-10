package core

import (
	"context"
	"testing"
	"time"
)

func hasEdgeType(det *NodeDetail, typ string) bool {
	if det == nil {
		return false
	}
	for _, e := range det.Edges {
		if e.Edge.Type == typ {
			return true
		}
	}
	return false
}

func TestGetNodeAsOf(t *testing.T) {
	c, pool := newTestCore(t)
	defer pool.Close()
	ctx := context.Background()

	// Writes use the database clock, which can differ from the host clock.
	databaseTime := func() time.Time {
		t.Helper()
		var timestamp time.Time
		if err := pool.QueryRow(ctx, "SELECT clock_timestamp()").Scan(&timestamp); err != nil {
			t.Fatalf("read database time: %v", err)
		}
		return timestamp
	}
	t0 := databaseTime() // before the entity exists

	edge, err := c.Link(ctx, LinkInput{From: "App", Type: "writes_to", To: "Kafka", Why: "event bus"})
	if err != nil {
		t.Fatalf("link: %v", err)
	}
	asOfWhileLive := databaseTime() // edge created, not yet retired

	if err := c.RetireEdge(ctx, edge.ID); err != nil {
		t.Fatalf("retire: %v", err)
	}

	// Before the entity existed → not found.
	if det, err := c.GetNodeAsOf(ctx, "", "App", "", t0); err != nil || det != nil {
		t.Fatalf("as-of before creation must be nil: det=%v err=%v", det, err)
	}
	// While the edge was live → present.
	detLive, err := c.GetNodeAsOf(ctx, "", "App", "", asOfWhileLive)
	if err != nil {
		t.Fatalf("as-of live: %v", err)
	}
	if !hasEdgeType(detLive, "writes_to") {
		t.Fatalf("as-of-while-live should show the edge: %+v", detLive)
	}
	// As of now, after retirement → the edge is gone from the as-of view.
	detNow, err := c.GetNodeAsOf(ctx, "", "App", "", databaseTime())
	if err != nil {
		t.Fatalf("as-of now: %v", err)
	}
	if hasEdgeType(detNow, "writes_to") {
		t.Fatalf("as-of-after-retire should hide the retired edge: %+v", detNow)
	}
	// The live GetNode still shows it (with history), so nothing was lost.
	if det, _ := c.GetNode(ctx, "", "App", ""); !hasEdgeType(det, "writes_to") {
		t.Fatalf("live get_node should still include the retired edge in history")
	}
}
