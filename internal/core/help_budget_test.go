package core

import (
	"fmt"
	"os"
	"strings"
	"testing"
	"time"
)

// The Help section tells a reader how large an answer can get and how fast a
// claim fades. Those numbers live here, so a change to them has to pass this
// test before it can leave the help page saying something untrue (#501).
//
// Each expectation is BUILT from the constant, never written out beside it: a
// literal would keep passing after the constant moved, which is the one failure
// a drift test may not have.
//
// It reads the page rather than importing it: internal/webui is a client, and
// the dependency may only point this way.
func helpPage(t *testing.T, name string) string {
	t.Helper()
	body, err := os.ReadFile("../webui/static/help/" + name)
	if err != nil {
		t.Fatalf("read the help page: %v", err)
	}
	return string(body)
}

func TestHelpStatesTheRecallBudget(t *testing.T) {
	const name = "reading.html"
	text := helpPage(t, name)

	for _, want := range []struct{ claim, phrase string }{
		{"the entity budget", fmt.Sprintf("<td>%d at most</td>", maxRecallNodes)},
		{"the relationship budget", fmt.Sprintf("<td>%d at most", maxRecallEdges)},
		{"the relationship budget, in prose", fmt.Sprintf("Those %d relationships", maxRecallEdges)},
		{"the passage default", fmt.Sprintf("<td>%d by default</td>", DefaultRecallChunks)},
		{"the per-entity fetch limit", fmt.Sprintf("the %d relationships an answer looks at", maxEdgesPerNode)},
		{"the whole-entity fetch limit", fmt.Sprintf("up to %d of them", maxEdgesPerNode)},
		{"the byte budget", fmt.Sprintf("<td>%d KB at most</td>", MaxRecallBytes/1024)},
	} {
		if !strings.Contains(text, want.phrase) {
			t.Errorf("%s: %s is no longer stated as %q — update the help in this PR", name, want.claim, want.phrase)
		}
	}
}

// years renders a half-life the way a reader meets it, so the expected text
// follows the constant instead of sitting next to it.
func years(d time.Duration) string {
	y := d.Hours() / 24 / 365
	if y == 1 {
		return "1 year"
	}
	return fmt.Sprintf("%.0f years", y)
}

func days(d time.Duration) string { return fmt.Sprintf("%.0f days", d.Hours()/24) }

func TestHelpStatesTheHalfLives(t *testing.T) {
	const name = "time.html"
	text := helpPage(t, name)

	for _, want := range []struct{ claim, phrase string }{
		{"decisions", "<td>" + years(HalfLifeDecision)},
		{"structure", "<td>" + years(HalfLifeStructure)},
		{"observations", "<td>" + days(HalfLifeObservation)},
		{"how long an unconfirmed observation lasts", "fades in " + months(HalfLifeObservation)},
	} {
		if !strings.Contains(text, want.phrase) {
			t.Errorf("%s: %s is no longer stated as %q — update the help in this PR", name, want.claim, want.phrase)
		}
	}

	// Every type the table names must actually age that way. The page lists
	// examples by hand, so without this a reclassification leaves it lying —
	// and the expectation is read out of the registry, not written beside it.
	for _, row := range []struct {
		label string
		want  time.Duration
	}{
		{"decisions", HalfLifeDecision},
		{"structure", HalfLifeStructure},
		{"observations", HalfLifeObservation},
	} {
		named := typesNamedInRow(text, row.label)
		if len(named) == 0 {
			t.Fatalf("%s: the %s row names no relationship types — did the table change shape?", name, row.label)
		}
		for _, typ := range named {
			if got := HalfLifeOf(typ); got != row.want {
				t.Errorf("%s lists %q under %s (%s), but it ages in %s",
					name, typ, row.label, days(row.want), days(got))
			}
		}
	}

	// The review threshold is quoted as a fraction in prose, so the page only
	// stays right while it is a half.
	if StaleFreshness != 0.5 {
		t.Errorf("%s says a relationship is reviewed below HALF freshness, but StaleFreshness is now %.2f", name, StaleFreshness)
	}
	if !strings.Contains(text, "Below half freshness") {
		t.Errorf("%s: the review threshold is no longer stated", name)
	}
}

func months(d time.Duration) string { return fmt.Sprintf("%.0f months", d.Hours()/24/30) }

// typesNamedInRow pulls the <code>type</code> names out of the table row whose
// first cell is label. It is deliberately literal about the markup: if the page
// is restructured the row goes missing, and a row with no types fails loudly
// rather than passing on an empty list.
func typesNamedInRow(text, label string) []string {
	row := "<tr><td>" + label + "</td>"
	i := strings.Index(text, row)
	if i < 0 {
		return nil
	}
	end := strings.Index(text[i:], "</tr>")
	if end < 0 {
		return nil
	}
	var out []string
	for _, part := range strings.Split(text[i:i+end], "<code>")[1:] {
		if j := strings.Index(part, "</code>"); j > 0 {
			out = append(out, part[:j])
		}
	}
	return out
}
