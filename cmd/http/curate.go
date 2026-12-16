// The background librarian pass: the cleanup scheduler, off unless configured.

package main

import (
	"context"
	"log"
	"time"

	"github.com/programmism/brainiac/internal/core"
)

// curatePass runs one librarian pass and logs the queue it found.
//
// It proposes and logs; it applies nothing. A merge, a retirement or a split
// changes what the memory claims, and a timer has no basis for any of those —
// the only write here is re-flagging edges whose source has changed, which
// records a fact about the source rather than a judgement about the claim.
func curatePass(ctx context.Context, c *core.Core) {
	rep, err := c.Consolidate(ctx, true)
	if err != nil {
		log.Printf("librarian: %v", err)
		return
	}
	log.Printf("librarian: %d merge group(s), %d conflict(s), %d flagged, %d faded, %d orphan(s), %d split and %d rollup candidate(s) — review with `kb consolidate`",
		rep.Counts["merge_groups"], rep.Counts["conflicts"], rep.Counts["stale"],
		rep.Counts["aging"], rep.Counts["orphans"], rep.Counts["splits"], rep.Counts["rollups"])
}

// autoCurate runs the librarian pass on a timer.
//
// Switched on by CURATE_INTERVAL and off otherwise. Turning it on was held back
// until freshness replaced the age cutoff: under a boolean "older than N" rule
// the first automatic pass would have emptied the whole accumulated backlog into
// one unranked queue, and "stale" would have stopped meaning anything.
//
// The first pass of a corpus that has never been swept is still long. Read it as
// a backlog to work through, not as a list of faults introduced that day.
func autoCurate(ctx context.Context, c *core.Core, every time.Duration) {
	log.Printf("librarian pass enabled every %s (proposals only — nothing is applied)", every)
	curatePass(ctx, c)
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			curatePass(ctx, c)
		}
	}
}
