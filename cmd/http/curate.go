// The background librarian pass: the cleanup scheduler, off unless configured.

package main

import (
	"context"
	"fmt"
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
	log.Print(curateSummary(rep))
}

// curateSummary describes a pass in one line.
//
// The counts come from the report's own sections rather than from Counts: that
// map lives on the embedded *ConsolidationPage, which only the paged entry point
// fills in, and a whole-corpus pass asks for no page. Reading it here dereferenced
// a nil pointer and took the process down on the first tick (#468).
func curateSummary(rep *core.ConsolidationReport) string {
	return fmt.Sprintf("librarian: %d merge group(s), %d conflict(s), %d flagged, %d faded, %d orphan(s), %d split and %d rollup candidate(s) — review with `kb consolidate`",
		len(rep.MergeGroups), len(rep.Conflicts), len(rep.Stale),
		len(rep.Aging), len(rep.Orphans), len(rep.Splits), len(rep.Rollups))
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
