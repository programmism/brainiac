// Tests for the canonical relationship vocabulary: registry integrity, lookup
// across spellings, and the boundary with the reserved operation verbs.

package core

import (
	"strings"
	"testing"
	"time"
)

// The registry is consulted on every conflict check, so an entry that is not
// itself normalized, or an inverse that is not declared, would be unreachable
// rather than merely wrong.
func TestRelationRegistryIsWellFormed(t *testing.T) {
	seen := map[string]string{}
	for _, r := range relationRegistry {
		if n := normalizeType(r.Canonical); n != r.Canonical {
			t.Errorf("canonical %q is not normalized (want %q)", r.Canonical, n)
		}
		if prev, dup := seen[r.Canonical]; dup {
			t.Errorf("type %q declared twice (also as %s)", r.Canonical, prev)
		}
		seen[r.Canonical] = "canonical"

		if r.Inverse == "" {
			// No inverse declared, which RelationInverse already reports as "".
			// A type may be declared for its half-life alone (#510): naming an
			// inverse is a second statement, and guessing one would put words
			// in the writer's mouth.
			continue
		}
		inv, ok := LookupRelation(r.Inverse)
		if !ok {
			t.Errorf("%q declares inverse %q, which is not in the registry", r.Canonical, r.Inverse)
			continue
		}
		if inv.Inverse != r.Canonical {
			t.Errorf("inverse of %q is %q, whose inverse is %q, not %q",
				r.Canonical, r.Inverse, inv.Inverse, r.Canonical)
		}
	}

	for _, r := range relationRegistry {
		if r.HalfLife <= 0 {
			t.Errorf("%q declares no half-life; say how long that kind of claim holds, or leave the type out", r.Canonical)
		}
	}

	for _, r := range relationRegistry {
		for _, a := range r.Aliases {
			n := normalizeType(a)
			if prev, dup := seen[n]; dup {
				t.Errorf("alias %q of %q collides with an existing %s entry", a, r.Canonical, prev)
			}
			seen[n] = "alias of " + r.Canonical
		}
	}
}

// A reserved verb that is also a relation type would make the guard advise an
// operation for a type the vocabulary itself blesses.
func TestReservedVerbsAreNotRelationTypes(t *testing.T) {
	for verb, op := range reservedVerbs {
		if n := normalizeType(verb); n != verb {
			t.Errorf("reserved verb %q is not normalized (want %q)", verb, n)
		}
		if _, ok := relationIndex[verb]; ok {
			t.Errorf("reserved verb %q is also a relation type", verb)
		}
		if op == "" {
			t.Errorf("reserved verb %q names no operation", verb)
		}
	}
	if op, ok := ReservedRelationOp("Supersedes"); !ok || op != "supersede" {
		t.Errorf("ReservedRelationOp(Supersedes) = %q, %v; want supersede, true", op, ok)
	}
	if _, ok := ReservedRelationOp("writes_to"); ok {
		t.Error("writes_to must not be reserved")
	}
}

func TestLookupRelationAcceptsSpellings(t *testing.T) {
	for _, in := range []string{"part_of", "Part Of", "partOf", "part-of", "is_part_of", "belongs_to"} {
		r, ok := LookupRelation(in)
		if !ok || r.Canonical != "part_of" {
			t.Errorf("LookupRelation(%q) = %+v, %v; want part_of", in, r, ok)
		}
	}
	if got := CanonicalRelation("BelongsTo"); got != "part_of" {
		t.Errorf("CanonicalRelation(BelongsTo) = %q; want part_of", got)
	}
}

// An unknown type stays a usable edge type: the vocabulary is open, so it is
// returned normalized rather than dropped or replaced.
func TestUnknownRelationPassesThrough(t *testing.T) {
	if got := CanonicalRelation("Publishes To"); got != "publishes_to" {
		t.Errorf("CanonicalRelation = %q; want publishes_to", got)
	}
	if _, ok := LookupRelation("publishes_to"); ok {
		t.Error("publishes_to should not be declared; the shallow fold must not invent synonyms")
	}
	if got := RelationInverse("publishes_to"); got != "" {
		t.Errorf("RelationInverse of an undeclared type = %q; want empty", got)
	}
	if RelationIsSingleValued("publishes_to") {
		t.Error("an undeclared type must never be treated as single-valued")
	}
}

func TestRelationDirectionProperties(t *testing.T) {
	if !RelationIsSingleValued("owned_by") {
		t.Error("owned_by holds one owner")
	}
	if RelationIsSingleValued("owns") {
		t.Error("owns is the many side of the same pair")
	}
	if !RelationIsSymmetric("contradicts") {
		t.Error("contradicts is its own inverse")
	}
	if RelationIsSymmetric("corrects") {
		t.Error("corrects is directional")
	}
	if got := RelationInverse("has_part"); got != "part_of" {
		t.Errorf("RelationInverse(has_part) = %q; want part_of", got)
	}
}

// Clients quote this line instead of keeping their own copy of the list.
func TestRelationVocabularyQuotesTheRegistry(t *testing.T) {
	v := RelationVocabulary()
	for _, r := range relationRegistry {
		if !strings.Contains(v, r.Canonical) {
			t.Errorf("vocabulary omits %q", r.Canonical)
		}
	}
	for verb := range reservedVerbs {
		for _, name := range strings.Split(v, ", ") {
			if name == verb {
				t.Errorf("vocabulary offers reserved verb %q", verb)
			}
		}
	}
	if n := len(KnownRelations()); n != len(relationRegistry) {
		t.Errorf("KnownRelations returned %d entries; want %d", n, len(relationRegistry))
	}
}

// Declaring a type for its half-life also declares it many-valued, which takes
// a hub repeating it out of the split candidates (#480). That is the intended
// reading for every type added in #510 — a second target is a second fact — so
// it is pinned here rather than discovered by someone wondering why the
// librarian went quiet.
func TestHalfLifeOnlyTypesAreManyValuedAndAgeByMeaning(t *testing.T) {
	many := map[string]bool{}
	for _, s := range ManyValuedSpellings() {
		many[s] = true
	}
	for _, c := range []struct {
		typ  string
		want time.Duration
	}{
		{"constrains", HalfLifeDecision},
		{"has_finding", HalfLifeDecision},
		{"evidence_for", HalfLifeDecision},
		{"implements", HalfLifeStructure},
		{"extends", HalfLifeStructure},
	} {
		if got := HalfLifeOf(c.typ); got != c.want {
			t.Errorf("HalfLifeOf(%q) = %v; want %v", c.typ, got, c.want)
		}
		if !many[c.typ] {
			t.Errorf("%q is declared, so it must be many-valued: a second target is a second fact", c.typ)
		}
	}

	// A reserved verb's edges age by what they record, while the verb itself
	// stays out of the registry.
	if _, isType := LookupRelation("supersedes"); isType {
		t.Error("supersedes must not be a relation type; it names an operation")
	}
	if got := HalfLifeOf("supersedes"); got != HalfLifeDecision {
		t.Errorf("HalfLifeOf(supersedes) = %v; want %v — a replacement that happened does not drift", got, HalfLifeDecision)
	}

	// And a type nobody has classified keeps the honest default.
	if got := HalfLifeOf("related_to"); got != HalfLifeObservation {
		t.Errorf("HalfLifeOf(related_to) = %v; want the observation default %v", got, HalfLifeObservation)
	}
}
