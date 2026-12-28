// Reading the relation registry: spelling lookup and the queries the core and
// its adapters ask of the vocabulary. The registry itself lives in relations.go.

package core

import (
	"strings"
	"time"
)

// relationIndex resolves any accepted spelling — canonical or alias — to its
// entry. Built once; the registry is immutable after init.
var relationIndex = buildRelationIndex()

func buildRelationIndex() map[string]Relation {
	idx := make(map[string]Relation, len(relationRegistry)*2)
	for _, r := range relationRegistry {
		idx[r.Canonical] = r
		for _, a := range r.Aliases {
			idx[normalizeType(a)] = r
		}
	}
	return idx
}

// LookupRelation resolves a type string — in any case or separator spelling,
// canonical or alias — to its registry entry. The second result is false for a
// type the vocabulary does not declare, which is not an error: unknown types
// are valid and simply carry no inverse.
func LookupRelation(t string) (Relation, bool) {
	r, ok := relationIndex[normalizeType(t)]
	return r, ok
}

// CanonicalRelation folds a type to its canonical spelling. An unknown type is
// returned normalized but otherwise unchanged, so callers never lose it.
func CanonicalRelation(t string) string {
	if r, ok := LookupRelation(t); ok {
		return r.Canonical
	}
	return normalizeType(t)
}

// RelationInverse returns the declared inverse of a type, or "" when the
// vocabulary does not declare one. A symmetric relation returns itself.
func RelationInverse(t string) string {
	if r, ok := LookupRelation(t); ok {
		return r.Inverse
	}
	return ""
}

// RelationIsSymmetric reports whether a type is its own inverse.
func RelationIsSymmetric(t string) bool {
	r, ok := LookupRelation(t)
	return ok && r.Inverse == r.Canonical
}

// RelationIsSingleValued reports whether a type holds at most one current
// target per source. An undeclared type is never single-valued: without a
// declaration we cannot tell a contradiction from a second fact.
func RelationIsSingleValued(t string) bool {
	r, ok := LookupRelation(t)
	return ok && r.SingleValued
}

// ReservedRelationOp returns the operation that records a reserved verb, and
// whether the verb is reserved at all.
func ReservedRelationOp(t string) (string, bool) {
	op, ok := reservedVerbs[normalizeType(t)]
	return op, ok
}

// KnownRelations returns the registry in declaration order, for clients that
// render the vocabulary.
func KnownRelations() []Relation {
	out := make([]Relation, len(relationRegistry))
	copy(out, relationRegistry)
	return out
}

// RelationVocabulary renders the canonical types as one comma-separated line,
// so tool schemas, CLI help and docs quote the registry instead of repeating a
// list that drifts away from it.
func RelationVocabulary() string {
	names := make([]string, 0, len(relationRegistry))
	for _, r := range relationRegistry {
		names = append(names, r.Canonical)
	}
	return strings.Join(names, ", ")
}

// RelationSpellings returns every accepted spelling of the types matching keep,
// paired with the canonical type each folds to. The two slices line up by
// index, so a query can fold spellings without the vocabulary leaving the core.
func RelationSpellings(keep func(Relation) bool) (spellings, canonical []string) {
	for _, r := range relationRegistry {
		if !keep(r) {
			continue
		}
		spellings = append(spellings, r.Canonical)
		canonical = append(canonical, r.Canonical)
		for _, a := range r.Aliases {
			spellings = append(spellings, normalizeType(a))
			canonical = append(canonical, r.Canonical)
		}
	}
	return spellings, canonical
}

// SingleValuedSpellings covers the types that hold one target per source — the
// only ones where a second, different target is a contradiction.
func SingleValuedSpellings() (spellings, canonical []string) {
	return RelationSpellings(func(r Relation) bool { return r.SingleValued })
}

// ManyValuedSpellings covers the declared types that hold many targets per
// source. Declaring a type many-valued is the statement that a second target is
// a second fact, so a node repeating one is not a candidate for splitting: it
// is a hub doing its job (#480). An undeclared type is absent from this list,
// because nothing has been said about it either way.
func ManyValuedSpellings() []string {
	spellings, _ := RelationSpellings(func(r Relation) bool { return !r.SingleValued })
	return spellings
}

// AssertedConflictSpellings covers the types that state a disagreement outright.
func AssertedConflictSpellings() (spellings, canonical []string) {
	return RelationSpellings(func(r Relation) bool { return r.AssertsConflict })
}

// RelationHalfLives returns every accepted spelling that declares a half-life,
// with that half-life in days, for a query that needs the vocabulary without
// the vocabulary leaving the core.
func RelationHalfLives() (spellings []string, days []float64) {
	for _, r := range relationRegistry {
		if r.HalfLife <= 0 {
			continue
		}
		d := r.HalfLife.Hours() / 24
		spellings = append(spellings, r.Canonical)
		days = append(days, d)
		for _, a := range r.Aliases {
			spellings = append(spellings, normalizeType(a))
			days = append(days, d)
		}
	}
	// The edges a reserved verb's operation wrote age too, and nothing else
	// would give them a half-life.
	for verb, hl := range reservedHalfLives {
		spellings = append(spellings, verb)
		days = append(days, hl.Hours()/24)
	}
	return spellings, days
}

// HalfLifeOf reports the half-life a type ages by: its declared one, the one a
// reserved verb's edges carry, or the observation default. It is the single
// answer to "how long before this claim deserves a second look", so a reader —
// the help page's guard included — never has to assemble it from two tables.
func HalfLifeOf(t string) time.Duration {
	if r, ok := LookupRelation(t); ok && r.HalfLife > 0 {
		return r.HalfLife
	}
	if hl, ok := reservedHalfLives[normalizeType(t)]; ok {
		return hl
	}
	return HalfLifeObservation
}
