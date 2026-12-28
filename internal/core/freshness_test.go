// Tests for freshness: age from the last confirmation, a half-life per kind of
// claim, and restatements that stretch it.

package core

import (
	"context"
	"testing"
	"time"

	"github.com/programmism/brainiac/internal/store"
)

// backdateEdge moves an edge's assertion into the past, which is the only way
// to age one inside a test.
func backdateEdge(ctx context.Context, t *testing.T, pool store.DBTX, id string, d time.Duration) {
	t.Helper()
	if _, err := pool.Exec(ctx, `UPDATE edges SET asserted_at = now() - $2::interval WHERE id = $1`,
		id, d.String()); err != nil {
		t.Fatalf("backdate edge: %v", err)
	}
}

func TestFreshnessDependsOnTheKindOfClaim(t *testing.T) {
	c, pool := newTestCore(t)
	defer pool.Close()
	ctx := context.Background()

	// Same age, different claims: an observation fades, a decision does not.
	obs, err := c.Link(ctx, LinkInput{From: "Scheduler", Type: "depends_on", To: "Queue", Why: "x"})
	if err != nil {
		t.Fatalf("link observation: %v", err)
	}
	dec, err := c.Link(ctx, LinkInput{From: "Team", Type: "chose", To: "Postgres", Why: "x"})
	if err != nil {
		t.Fatalf("link decision: %v", err)
	}
	year := 365 * 24 * time.Hour
	backdateEdge(ctx, t, pool, obs.ID, year)
	backdateEdge(ctx, t, pool, dec.ID, year)

	stale, err := c.staleByFreshness(ctx)
	if err != nil {
		t.Fatalf("freshness: %v", err)
	}
	seen := map[string]float64{}
	for _, e := range stale {
		seen[e.ID] = e.Freshness
	}
	if _, ok := seen[obs.ID]; !ok {
		t.Error("an observation unconfirmed for a year should be up for review")
	}
	if f, ok := seen[dec.ID]; ok {
		t.Errorf("a decision a year old is not stale yet (freshness %.2f)", f)
	}
}

func TestRestatementStretchesTheHalfLife(t *testing.T) {
	c, pool := newTestCore(t)
	defer pool.Close()
	ctx := context.Background()

	quiet, err := c.Link(ctx, LinkInput{From: "A", Type: "depends_on", To: "B", Why: "x"})
	if err != nil {
		t.Fatalf("link: %v", err)
	}
	repeated, err := c.Link(ctx, LinkInput{From: "C", Type: "depends_on", To: "D", Why: "x"})
	if err != nil {
		t.Fatalf("link: %v", err)
	}
	// Restating it three times, then both edges aged the same amount.
	for i := 0; i < 3; i++ {
		if _, err := c.Link(ctx, LinkInput{From: "C", Type: "depends_on", To: "D", Why: "still true"}); err != nil {
			t.Fatalf("re-link: %v", err)
		}
	}
	year := 365 * 24 * time.Hour
	if _, err := pool.Exec(ctx, `UPDATE edges SET asserted_at = now() - $1::interval,
		last_confirmed_at = now() - $1::interval WHERE id = ANY($2::uuid[])`,
		year.String(), []string{quiet.ID, repeated.ID}); err != nil {
		t.Fatalf("backdate: %v", err)
	}

	stale, err := c.staleByFreshness(ctx)
	if err != nil {
		t.Fatalf("freshness: %v", err)
	}
	seen := map[string]float64{}
	for _, e := range stale {
		seen[e.ID] = e.Freshness
	}
	if _, ok := seen[quiet.ID]; !ok {
		t.Error("an unrestated observation of that age should be up for review")
	}
	if f, ok := seen[repeated.ID]; ok {
		t.Errorf("three restatements should outlast one half-life (freshness %.2f)", f)
	}
}

// Least fresh first: the queue is ordered by how far gone a claim is, not by
// when the row happened to be written.
func TestStaleIsRankedByFreshness(t *testing.T) {
	c, pool := newTestCore(t)
	defer pool.Close()
	ctx := context.Background()

	recent, err := c.Link(ctx, LinkInput{From: "A", Type: "depends_on", To: "B", Why: "x"})
	if err != nil {
		t.Fatalf("link: %v", err)
	}
	ancient, err := c.Link(ctx, LinkInput{From: "C", Type: "depends_on", To: "D", Why: "x"})
	if err != nil {
		t.Fatalf("link: %v", err)
	}
	backdateEdge(ctx, t, pool, recent.ID, 200*24*time.Hour)
	backdateEdge(ctx, t, pool, ancient.ID, 1000*24*time.Hour)

	stale, err := c.staleByFreshness(ctx)
	if err != nil {
		t.Fatalf("freshness: %v", err)
	}
	if len(stale) < 2 {
		t.Fatalf("expected both edges, got %d", len(stale))
	}
	if stale[0].ID != ancient.ID {
		t.Errorf("least fresh must come first, got %s", stale[0].ID)
	}
	if stale[0].Freshness >= stale[1].Freshness {
		t.Errorf("freshness must increase down the list: %.3f then %.3f", stale[0].Freshness, stale[1].Freshness)
	}
}

// The queue reads the vocabulary through RelationHalfLives, not HalfLifeOf, so
// the two must agree or the help page's guard pins a number the SQL never sees
// (#510).
func TestTheQueryVocabularyAgreesWithHalfLifeOf(t *testing.T) {
	spellings, days := RelationHalfLives()
	if len(spellings) != len(days) {
		t.Fatalf("RelationHalfLives returned %d spellings and %d days", len(spellings), len(days))
	}
	for i, s := range spellings {
		if want := HalfLifeOf(s).Hours() / 24; days[i] != want {
			t.Errorf("RelationHalfLives says %q ages in %.0f days; HalfLifeOf says %.0f", s, days[i], want)
		}
	}
	for _, must := range []string{"supersedes", "constrains", "implements"} {
		found := false
		for _, s := range spellings {
			if s == must {
				found = true
			}
		}
		if !found {
			t.Errorf("the query vocabulary omits %q, so its edges would age at the default", must)
		}
	}
}

// And the classification has to reach the queue itself: an edge backdated past
// the observation threshold stays out if its claim is a decision. Without this
// the registry could be right and the SQL still blind to it.
func TestTheNewClassificationReachesTheQueue(t *testing.T) {
	c, pool := newTestCore(t)
	defer pool.Close()
	ctx := context.Background()

	vague, err := c.Link(ctx, LinkInput{From: "A", Type: "related_to", To: "B", Why: "x"})
	if err != nil {
		t.Fatalf("link the undeclared type: %v", err)
	}
	rule, err := c.Link(ctx, LinkInput{From: "Budget", Type: "constrains", To: "Scope", Why: "x"})
	if err != nil {
		t.Fatalf("link the rule: %v", err)
	}
	// A reserved verb's edge can only be written by its operation.
	old, err := c.Remember(ctx, RememberInput{CanonicalName: "Old plan", Type: "decision", Summary: "s"})
	if err != nil {
		t.Fatalf("remember: %v", err)
	}
	fresh, err := c.Remember(ctx, RememberInput{CanonicalName: "New plan", Type: "decision", Summary: "s"})
	if err != nil {
		t.Fatalf("remember: %v", err)
	}
	if err := c.Supersede(ctx, old.Node.ID, fresh.Node.ID, "replaced", ""); err != nil {
		t.Fatalf("supersede: %v", err)
	}
	var supersedesID string
	if err := pool.QueryRow(ctx,
		`SELECT id FROM edges WHERE type = 'supersedes' AND status = 'current'`).Scan(&supersedesID); err != nil {
		t.Fatalf("find the supersedes edge: %v", err)
	}

	// Well past the 180-day observation threshold, well short of 730.
	const aged = 300 * 24 * time.Hour
	for _, id := range []string{vague.ID, rule.ID, supersedesID} {
		backdateEdge(ctx, t, pool, id, aged)
	}

	stale, err := c.staleByFreshness(ctx)
	if err != nil {
		t.Fatalf("freshness: %v", err)
	}
	seen := map[string]bool{}
	for _, e := range stale {
		seen[e.ID] = true
	}
	if !seen[vague.ID] {
		t.Error("an undeclared type keeps the observation half-life, so it is up for review at 300 days")
	}
	if seen[rule.ID] {
		t.Error("constrains is a decision now: a rule somebody set is not stale at 300 days")
	}
	if seen[supersedesID] {
		t.Error("a supersedes edge records what happened; it should not be up for review at 300 days")
	}
}
