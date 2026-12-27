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
	"split":           "repair.html",
	"dismiss_split":   "repair.html",
	"edge_status":     "repair.html",
	"consolidate":     "curation.html",
	"review_pair":     "curation.html",
	"review_proposal": "curation.html",
}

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
