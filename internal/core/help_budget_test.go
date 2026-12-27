package core

import (
	"fmt"
	"os"
	"strings"
	"testing"
)

// The Help section tells a reader how large an answer can get. Those numbers
// live here, so a change to the budget has to pass this test before it can
// leave the help page saying something that is no longer true (#501).
//
// It reads the page rather than importing it: internal/webui is a client, and
// the dependency may only point this way.
func TestHelpStatesTheRecallBudget(t *testing.T) {
	const page = "../webui/static/help/reading.html"
	body, err := os.ReadFile(page)
	if err != nil {
		t.Fatalf("read the help page: %v", err)
	}
	text := string(body)

	for _, want := range []struct{ claim, value string }{
		{"entities", fmt.Sprintf("<td>%d at most</td>", maxRecallNodes)},
		{"relationships", fmt.Sprintf("<td>%d at most", maxRecallEdges)},
		{"passages", fmt.Sprintf("<td>%d by default</td>", DefaultRecallChunks)},
		{"per-entity fetch limit", fmt.Sprintf("up to %d of them", maxEdgesPerNode)},
	} {
		if !strings.Contains(text, want.value) {
			t.Errorf("%s: %s no longer says %q — update the help in this PR", page, want.claim, want.value)
		}
	}
}

// The half-lives the Help section quotes, in the units a reader meets them in.
func TestHelpStatesTheHalfLives(t *testing.T) {
	const page = "../webui/static/help/time.html"
	body, err := os.ReadFile(page)
	if err != nil {
		t.Fatalf("read the help page: %v", err)
	}
	text := string(body)

	for _, want := range []struct {
		claim string
		days  float64
		shown string
	}{
		{"decisions", HalfLifeDecision.Hours() / 24, "2 years"},
		{"structure", HalfLifeStructure.Hours() / 24, "1 year"},
		{"observations", HalfLifeObservation.Hours() / 24, "180 days"},
	} {
		if !strings.Contains(text, want.shown) {
			t.Errorf("%s: %s is %.0f days, and the page no longer says %q — update the help in this PR",
				page, want.claim, want.days, want.shown)
		}
	}
	if !strings.Contains(text, "1 + log2(1 + confirmations)") {
		t.Errorf("%s: the confirmation stretch is no longer stated as it is computed", page)
	}
	if !strings.Contains(text, "Below half freshness") {
		t.Errorf("%s: the review threshold (%.2f) is no longer stated", page, StaleFreshness)
	}
}
