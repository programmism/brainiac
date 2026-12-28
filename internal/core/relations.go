// relations.go owns the canonical relationship vocabulary itself: each type's
// declared inverse, which types hold at most one current target, how long a
// claim of that kind holds, and the verbs that name an operation rather than an
// edge. Reading it is relations_lookup.go.

package core

import "time"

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

	// Below: types the memory has been written with, declared so they age by
	// what they claim rather than by the observation default (#510). They carry
	// no inverse on purpose — an inverse is a second statement, and reading one
	// off how a type happens to be used would put words in the writer's mouth.
	//
	// A record of something that happened does not drift: the replacement, the
	// finding, the evidence either stand or are corrected outright.
	{Canonical: "has_finding", HalfLife: HalfLifeDecision},
	{Canonical: "has_decision", HalfLife: HalfLifeDecision},
	{Canonical: "evidence_for", HalfLife: HalfLifeDecision},
	{Canonical: "confirms", HalfLife: HalfLifeDecision},
	{Canonical: "resolves", HalfLife: HalfLifeDecision},
	{Canonical: "explains", HalfLife: HalfLifeDecision},
	// A rule somebody decided. It changes by another decision, not by drift.
	{Canonical: "constrains", HalfLife: HalfLifeDecision},
	{Canonical: "constrained_by", HalfLife: HalfLifeDecision},
	{Canonical: "has_constraint", HalfLife: HalfLifeDecision},
	// What is built from what. It changes, but slowly, and the change is work
	// somebody does and writes down.
	{Canonical: "implements", HalfLife: HalfLifeStructure},
	{Canonical: "extends", HalfLife: HalfLifeStructure},
	{Canonical: "refines", HalfLife: HalfLifeStructure},
	{Canonical: "complements", HalfLife: HalfLifeStructure},
	{Canonical: "has_reference", HalfLife: HalfLifeStructure},
	// Deliberately absent: `related_to` and its kind. Nothing has been said
	// about what they claim, so nothing can be said about how long it holds —
	// they keep the observation default, which is the honest answer.
}

// reservedHalfLives gives the edges a reserved verb leaves behind a half-life
// of their own. A reserved verb is not a relationship type and must stay out of
// relationRegistry, but the operation that records it does write an edge, and
// that edge ages. A replacement that happened does not stop having happened, so
// it ages like a decision rather than like an observation (#510).
var reservedHalfLives = map[string]time.Duration{
	"supersedes": HalfLifeDecision,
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
