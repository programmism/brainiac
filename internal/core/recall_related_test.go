// Tests for the related-entities section: off by default, and never mixed in
// with the recorded edges.

package core

import (
	"context"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/programmism/brainiac/internal/plugins/density"
)

// relatedCore rebuilds the test core with the hint section switched on.
func relatedCore(t *testing.T, pool *pgxpool.Pool, maxDist float64) *Core {
	t.Helper()
	return New(pool, hashEmbedder{}, density.New(), WithRetrievalThresholds(RetrievalThresholds{
		RelatedEntities: true, RelatedMaxDistance: maxDist,
	}))
}

func TestRelatedEntitiesAreOffByDefault(t *testing.T) {
	c, pool := newTestCore(t)
	defer pool.Close()
	ctx := context.Background()

	mustLink(ctx, t, c, "Scheduler", "depends_on", "Queue")
	if _, err := c.Remember(ctx, RememberInput{CanonicalName: "Scheduler notes", Summary: "about the scheduler"}); err != nil {
		t.Fatalf("remember: %v", err)
	}
	res, err := c.Recall(ctx, "Scheduler", "")
	if err != nil {
		t.Fatalf("recall: %v", err)
	}
	if res.RelatedEntities != nil {
		t.Errorf("hints must stay off unless a deployment opts in: %+v", res.RelatedEntities)
	}
}

func TestRelatedEntitiesStayOutOfTheEdges(t *testing.T) {
	c, pool := newTestCore(t)
	defer pool.Close()
	ctx := context.Background()

	mustLink(ctx, t, c, "Scheduler", "depends_on", "Queue")
	for _, name := range []string{"Scheduler notes", "Queue notes", "Retry policy"} {
		if _, err := c.Remember(ctx, RememberInput{CanonicalName: name, Summary: "a note about " + name}); err != nil {
			t.Fatalf("remember %s: %v", name, err)
		}
	}

	on := relatedCore(t, pool, 1.0)
	res, err := on.Recall(ctx, "Scheduler", "")
	if err != nil {
		t.Fatalf("recall: %v", err)
	}
	if len(res.Nodes) == 0 {
		t.Skip("no nodes admitted by the test embedder; nothing to hint about")
	}

	inBundle := map[string]bool{}
	for _, n := range res.Nodes {
		inBundle[n.ID] = true
	}
	for _, e := range res.Edges {
		inBundle[e.Edge.FromID], inBundle[e.Edge.ToID] = true, true
	}
	for _, r := range res.RelatedEntities {
		if inBundle[r.NodeID] {
			t.Errorf("hint %q repeats something the bundle already carries", r.Name)
		}
		if r.Name == "" || r.NearNodeID == "" {
			t.Errorf("a hint must name itself and what it sits near: %+v", r)
		}
		if r.Distance <= 0 {
			t.Errorf("a hint must carry its distance: %+v", r)
		}
	}
	if len(res.RelatedEntities) > maxRelatedEntities {
		t.Errorf("hints = %d; the section is bounded at %d", len(res.RelatedEntities), maxRelatedEntities)
	}

	// The section is separate from the edges, in both directions.
	for _, e := range res.Edges {
		for _, r := range res.RelatedEntities {
			if e.Edge.ToID == r.NodeID || e.Edge.FromID == r.NodeID {
				t.Errorf("a recorded edge and a hint name the same entity %q", r.Name)
			}
		}
	}
}
