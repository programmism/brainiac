package mcpserver

import (
	"context"
	"os"
	"strings"
	"testing"

	"github.com/programmism/brainiac/internal/core"
)

// Every verb the Help section teaches has to be a tool that exists. Rename or
// drop one and the page keeps telling readers to use it, which is the failure
// a help page is most likely to have and least likely to be noticed (#501).
//
// Add a line here when the help starts naming another verb.
var helpVerbs = map[string]string{
	"remember":        "writing.html",
	"link":            "writing.html",
	"capture":         "writing.html",
	"add_document":    "writing.html",
	"search":          "reading.html",
	"recall":          "reading.html",
	"get_node":        "reading.html",
	"supersede":       "repair.html",
	"merge":           "repair.html",
	"disambiguate":    "repair.html",
	"move_node":       "repair.html",
	"split":           "repair.html",
	"dismiss_split":   "repair.html",
	"edge_status":     "repair.html",
	"consolidate":     "curation.html",
	"review_pair":     "curation.html",
	"review_proposal": "curation.html",
}

// helpSilent lists the tools the Help section deliberately does not teach, each
// with the reason. Together the two maps must name every registered tool, so a
// tool cannot be added without somebody deciding whether a reader needs it —
// the gap the verb check alone left open, since it only catches renames.
var helpSilent = map[string]string{
	"health":            "a check on the stand, not a memory verb",
	"system_status":     "operator telemetry, shown on its own tab",
	"logs":              "the process log ring, an operator surface",
	"graph":             "a whole-corpus dump for operators; the Browse tab is the reader's way in",
	"ingest":            "the connector import; writing.html names the connectors, not the verb",
	"proposals":         "the fetch half of review_proposal, which curation.html does explain",
	"cross_scope_queue": "curation.html explains the queue; fetching it is an operator call",
	"neighbor_queue":    "likewise",
	"rollup":            "curation.html says what a rollup is; the verb that writes one is not taught yet",
}

// Every registered tool is either taught or deliberately silent, and nothing is
// listed that no longer exists.
func TestEveryToolIsTaughtOrDeliberatelySilent(t *testing.T) {
	ctx := context.Background()
	registered := toolNames(ctx, t, connect(ctx, t, core.New(nil, nil, nil), Options{
		Import: func(context.Context, string, string, string) (core.IngestStats, error) {
			return core.IngestStats{}, nil
		},
		Logs: silentLogs{},
	}))
	for name := range registered {
		_, taught := helpVerbs[name]
		_, silent := helpSilent[name]
		if taught == silent {
			t.Errorf("tool %q must appear in exactly one of helpVerbs / helpSilent: "+
				"either the help explains it, or say here why it does not", name)
		}
	}
	for name := range helpSilent {
		if !registered[name] {
			t.Errorf("helpSilent names %q, which is no longer a tool", name)
		}
	}
}

type silentLogs struct{}

func (silentLogs) Lines(int) []string { return nil }

func TestHelpVerbsAreRegisteredTools(t *testing.T) {
	ctx := context.Background()
	registered := toolNames(ctx, t, connect(ctx, t, core.New(nil, nil, nil), Options{}))

	for verb, page := range helpVerbs {
		if !registered[verb] {
			t.Errorf("the help (%s) names %q, which is not a registered tool — rename it there too", page, verb)
		}
	}
}

// And the other direction, loosely: a verb the help page writes about must
// still appear on the page the table claims, so a rewrite cannot quietly drop
// the explanation while this list keeps vouching for it.
func TestHelpVerbsAppearOnTheirPage(t *testing.T) {
	for verb, page := range helpVerbs {
		body, err := os.ReadFile("../webui/static/help/" + page)
		if err != nil {
			t.Fatalf("read the help page: %v", err)
		}
		if !strings.Contains(string(body), verb) {
			t.Errorf("%s no longer mentions %q — either explain it or drop it from helpVerbs", page, verb)
		}
	}
}
