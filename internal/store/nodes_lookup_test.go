// Regression coverage for the ordering and limit of lexical node lookup.

package store

import (
	"context"
	"fmt"
	"os"
	"slices"
	"testing"

	"github.com/programmism/brainiac/internal/model"
)

func TestFindNodesByMentionRanksBeforeLimit(t *testing.T) {
	dsn := os.Getenv("DATABASE_URL")
	if dsn == "" {
		t.Skip("DATABASE_URL not set; skipping DB-backed mention ranking test")
	}
	ctx := context.Background()
	pool, err := Connect(ctx, dsn)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	defer pool.Close()
	if err := Migrate(ctx, pool); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatalf("begin: %v", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	insert := func(name string, aliases ...string) string {
		t.Helper()
		n := &model.Node{CanonicalName: name, Aliases: aliases}
		if err := InsertNode(ctx, tx, n); err != nil {
			t.Fatalf("insert %q: %v", name, err)
		}
		return n.ID
	}

	// Insert more than 32 weaker matches before the strongest matches.
	var tied []string
	for i := 0; i < 40; i++ {
		tied = append(tied, insert(fmt.Sprintf("Fixture %02d", i), "ZX", "Unmentioned fixture label"))
	}
	slices.Sort(tied)
	short := insert("Relay")
	alias := insert("Zorbnax", "ZORBNAX--RELAY", "Zorbnax Relay")
	canonical := insert("Zorbnax Relay")
	insert("orbnax-relay") // substring inside a word
	insert("q")            // whole word below minLen

	hits, err := FindNodesByMention(ctx, tx, "ZX, q, and the zorbnax-relay", 2, ExactScope(""), NoWall())
	if err != nil {
		t.Fatalf("find mentions: %v", err)
	}
	want := append([]string{canonical, alias, short}, tied[:29]...)
	var got []string
	for _, hit := range hits {
		got = append(got, hit.ID)
	}
	if !slices.Equal(got, want) {
		t.Fatalf("ranked node IDs:\n got %v\nwant %v", got, want)
	}
}
