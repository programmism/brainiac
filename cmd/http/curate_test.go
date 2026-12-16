package main

import (
	"strings"
	"testing"

	"github.com/programmism/brainiac/internal/core"
	"github.com/programmism/brainiac/internal/model"
	"github.com/programmism/brainiac/internal/store"
)

// A whole-corpus pass asks for no page, so the report's embedded
// *ConsolidationPage is nil. Summarising it must still work: reading Counts
// through that nil pointer crashed the process on the first tick (#468).
func TestCurateSummaryOfUnpagedReport(t *testing.T) {
	rep := &core.ConsolidationReport{
		MergeGroups: [][]model.Node{{{}, {}}, {{}, {}}},
		Conflicts:   make([]core.Conflict, 3),
		Stale:       make([]model.Edge, 4),
		Aging:       make([]store.EdgeFreshness, 5),
		Orphans:     make([]model.Node, 6),
		Splits:      make([]core.SplitCandidate, 7),
		Rollups:     make([]store.RollupCandidate, 8),
	}
	if rep.ConsolidationPage != nil {
		t.Fatal("the test no longer models an unpaged report")
	}

	got := curateSummary(rep)
	for _, want := range []string{
		"2 merge group(s)", "3 conflict(s)", "4 flagged",
		"5 faded", "6 orphan(s)", "7 split", "8 rollup candidate(s)",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("summary %q is missing %q", got, want)
		}
	}
}

// An empty corpus reports zeros rather than nothing at all.
func TestCurateSummaryOfEmptyReport(t *testing.T) {
	if got := curateSummary(&core.ConsolidationReport{}); !strings.Contains(got, "0 merge group(s)") {
		t.Errorf("summary of an empty report = %q", got)
	}
}
