// relations.go owns the canonical relationship vocabulary: the declared inverse
// of each type, which types hold at most one current target, and the verbs that
// name an operation rather than an edge.

package core

import (
	"strings"
	"time"
)

// Relation is one directed entry of the canonical relationship vocabulary.
//
// The vocabulary stays open: an unknown type is still a valid edge type, it
// simply has no declared inverse and is never paired as a contradiction. The
// registry is consulted at read time only — `link` keeps writing the type
// string it was given (#156), so nothing stored is ever rewritten and a fold
// recorded here can be revised without a migration.
type Relation struct {
	// Canonical is the preferred spelling, already normalized.
	Canonical string
	// Inverse is the type that expresses the same fact from the other end.
	// Equal to Canonical for a symmetric relation.
	Inverse string
	// SingleValued marks a type that holds at most one current target per
	// source: a second, different target is a contradiction rather than one
	// more fact. Only these types may be paired as conflicts.
	SingleValued bool
	// AssertsConflict marks a type whose whole meaning is that its two ends
	// disagree. Such an edge is a conflict in itself, whatever its arity.
	AssertsConflict bool
	// HalfLife is how long this kind of claim takes to lose half its freshness
	// without being restated. A decision holds until something replaces it; an
	// observation about how a system behaves goes off faster. Zero means the
	// default for an undeclared type.
	HalfLife time.Duration
	// Aliases are other spellings that mean the same thing, beyond the case
	// and separator folding normalizeType already does.
	Aliases []string
}

// Half-lives by kind of claim, the one place they are set.
const (
	// HalfLifeDecision: a decision stands until something replaces it, and a
	// replacement is recorded by supersede rather than by ageing.
	HalfLifeDecision = 730 * 24 * time.Hour
	// HalfLifeStructure: what belongs to what, and who owns it, changes — but
	// slowly, and the change usually gets written down.
	HalfLifeStructure = 365 * 24 * time.Hour
	// HalfLifeObservation: how a system behaves today. The default, and the
	// shortest, because nothing announces when it stops being true.
	HalfLifeObservation = 180 * 24 * time.Hour
)

// relationRegistry is the single source of the vocabulary. Both directions of a
// pair are listed, because SingleValued is a property of a direction: a holder
// owns many things, while a thing has one owner.
var relationRegistry = []Relation{
	{Canonical: "writes_to", Inverse: "written_by", HalfLife: HalfLifeObservation},
	{Canonical: "written_by", Inverse: "writes_to", HalfLife: HalfLifeObservation},
	{Canonical: "reads_from", Inverse: "read_by", HalfLife: HalfLifeObservation},
	{Canonical: "read_by", Inverse: "reads_from", HalfLife: HalfLifeObservation},
	{Canonical: "depends_on", Inverse: "depended_on_by", HalfLife: HalfLifeObservation, Aliases: []string{"requires"}},
	{Canonical: "depended_on_by", Inverse: "depends_on", HalfLife: HalfLifeObservation},
	{Canonical: "owns", Inverse: "owned_by", HalfLife: HalfLifeStructure},
	{Canonical: "owned_by", Inverse: "owns", SingleValued: true, HalfLife: HalfLifeStructure, Aliases: []string{"has_owner"}},
	{Canonical: "part_of", Inverse: "has_part", SingleValued: true, HalfLife: HalfLifeStructure, Aliases: []string{"is_part_of", "belongs_to"}},
	{Canonical: "has_part", Inverse: "part_of", HalfLife: HalfLifeStructure},
	{Canonical: "instance_of", Inverse: "has_instance", SingleValued: true, HalfLife: HalfLifeStructure},
	{Canonical: "has_instance", Inverse: "instance_of", HalfLife: HalfLifeStructure},
	{Canonical: "caused_by", Inverse: "causes", HalfLife: HalfLifeDecision},
	{Canonical: "causes", Inverse: "caused_by", HalfLife: HalfLifeDecision},
	{Canonical: "chose", Inverse: "chosen_by", HalfLife: HalfLifeDecision},
	{Canonical: "chosen_by", Inverse: "chose", HalfLife: HalfLifeDecision},
	{Canonical: "rejected", Inverse: "rejected_by", HalfLife: HalfLifeDecision},
	{Canonical: "rejected_by", Inverse: "rejected", HalfLife: HalfLifeDecision},
	// Explicit disagreement, so a reviewer can say two facts clash without
	// either of them being retired yet. Symmetric: both ends disagree equally.
	{Canonical: "contradicts", Inverse: "contradicts", AssertsConflict: true, HalfLife: HalfLifeDecision},
	// A correction that leaves the corrected statement standing. A replacement
	// is not this — see reservedVerbs.
	{Canonical: "corrects", Inverse: "corrected_by", AssertsConflict: true, HalfLife: HalfLifeDecision},
	{Canonical: "corrected_by", Inverse: "corrects", AssertsConflict: true, HalfLife: HalfLifeDecision},
}

// reservedVerbs maps a verb that reads like a relationship but names an
// operation to the operation that records it properly. Writing one as an edge
// loses what the operation also does — retiring the replaced node, keeping the
// aliases of a merged one — so a caller is told which verb to use instead.
//
// They are deliberately absent from relationRegistry: a reserved verb is not a
// relationship type, and the two sets must not overlap.
var reservedVerbs = map[string]string{
	"supersedes":    "supersede",
	"superseded_by": "supersede",
	"replaces":      "supersede",
	"replaced_by":   "supersede",
	"obsoletes":     "supersede",
	"same_as":       "merge",
	"duplicate_of":  "merge",
	"alias_of":      "merge",
	"retires":       "retire_edge",
	"retired_by":    "retire_edge",
}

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
	return spellings, days
}
