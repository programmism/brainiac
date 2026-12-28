// Keeps the relationship types named in the tool schemas tied to the core's
// registry, so the two cannot drift into separate vocabularies.

package mcpserver

import (
	"reflect"
	"regexp"
	"strings"
	"testing"

	"github.com/programmism/brainiac/internal/core"
)

// The schema SUGGESTS types; the registry DECLARES them, and it is wider — a
// type may be declared for its half-life alone without being offered to a
// writer (#510). So this checks one direction: everything suggested is real.
var suggestedTypesRE = regexp.MustCompile(`Suggested types: ([^.]+)\.`)

func TestToolSchemasQuoteTheRelationRegistry(t *testing.T) {
	cases := []struct {
		name  string
		typ   reflect.Type
		field string
	}{
		{"link.type", reflect.TypeOf(linkIn{}), "Type"},
		{"capture.relation", reflect.TypeOf(captureIn{}), "Relation"},
	}

	for _, tc := range cases {
		f, ok := tc.typ.FieldByName(tc.field)
		if !ok {
			t.Fatalf("%s: field %s is gone", tc.name, tc.field)
		}
		m := suggestedTypesRE.FindStringSubmatch(f.Tag.Get("jsonschema"))
		if m == nil {
			t.Fatalf("%s: schema no longer lists 'Suggested types: …' — update it with the registry", tc.name)
		}
		names := strings.Split(m[1], ", ")
		if len(names) < 2 {
			t.Fatalf("%s: parsed %d types from the schema; the format changed", tc.name, len(names))
		}
		for _, n := range names {
			n = strings.TrimSpace(n)
			if _, reserved := core.ReservedRelationOp(n); reserved {
				t.Errorf("%s: schema offers %q, which names an operation, not an edge type", tc.name, n)
			}
			if r, known := core.LookupRelation(n); !known || r.Canonical != n {
				t.Errorf("%s: schema names %q, which is not a canonical relation type", tc.name, n)
			}
		}
	}
}
