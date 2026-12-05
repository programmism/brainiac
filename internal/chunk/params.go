// Chunking parameters: the defaults, the named presets and how a partial set is filled in.

// Package chunk splits text with content-defined chunking (a Gear/FastCDC-style
// rolling hash) so chunk boundaries are determined by local content, not
// absolute position. An edit therefore only changes the chunk(s) it touches:
// downstream boundaries re-synchronize on the same content, keeping their text
// (and content hash) identical — so re-ingest re-embeds only the edited region,
// not the whole tail (SYSTEM.md §8, issue #99). Boundaries are snapped to the
// nearest line/word break so chunks never split mid-word or mid-rune.
//
// Each chunk after the first also carries a bounded, sentence-aligned overlap of
// the preceding chunk's tail (#214), so a fact spanning a boundary lands wholly
// in at least one chunk instead of being halved with neither side winning
// retrieval. The overlap is itself a function of local content (the previous
// core's tail), so the self-healing property holds — an edit's blast radius just
// grows by one: the chunk whose overlap it changed. Near-duplicate results the
// overlap can produce are collapsed at retrieval time (#217).
//
// Chunking is also structure-aware (#242): a boundary is never placed inside a
// fenced code block or a Markdown table when the block fits within maxSize, so
// code and tables aren't halved mid-structure (which mangles both the rendering
// and the embedding). A block larger than maxSize instead begins its own chunk; a
// block that both starts a chunk and still exceeds maxSize is split at a
// *structured* boundary — a blank line, else a top-level line start (a symbol
// boundary, and every row start of a pipe table) — rather than an arbitrary
// rolling-hash cut, so a big code file or table breaks into coherent pieces
// (#350). Atomic regions are a pure function of content, so self-healing holds.
package chunk

// Tuning (in bytes; ~chars for ASCII).
const (
	minSize    = 400  // no cut before this — bounds tiny chunks
	targetLen  = 1024 // switch masks here to center sizes
	maxSize    = 1600 // forced cut — bounds huge chunks
	snapWindow = 64   // look-back window to align a cut to a word/line break
	overlapMax = 256  // max bytes of the previous chunk's tail carried into the next
)

// Params tunes the chunker's size bounds in bytes (#401), so a source can pick a
// strategy — e.g. larger chunks for prose, smaller for code — without changing the
// algorithm or its structure-awareness. Zero fields fall back to the package
// defaults, and any set that violates 0 < MinSize < TargetLen <= MaxSize (or a
// non-positive OverlapMax) is rejected wholesale back to the defaults, so a
// misconfiguration can never break the size invariant. The default reproduces the
// original constants exactly, so SplitWithProvenance is byte-for-byte unchanged.
type Params struct {
	MinSize    int
	TargetLen  int
	MaxSize    int
	OverlapMax int
}

// DefaultParams is the built-in tuning (the original constants).
func DefaultParams() Params {
	return Params{MinSize: minSize, TargetLen: targetLen, MaxSize: maxSize, OverlapMax: overlapMax}
}

// Preset maps a named chunking strategy to its Params (#401): "prose" for larger
// chunks over narrative docs, "code" for tighter chunks over source/config files.
// An empty or unknown name returns the default tuning, so a misconfigured preset is
// harmless.
func Preset(name string) Params {
	switch name {
	case "prose":
		return Params{MinSize: 600, TargetLen: 1600, MaxSize: 2600, OverlapMax: 320}
	case "code":
		return Params{MinSize: 300, TargetLen: 768, MaxSize: 1200, OverlapMax: 200}
	default:
		return DefaultParams()
	}
}

// withDefaults fills zero fields from the defaults and, if the result is not a
// valid ordering, falls back to the defaults entirely — the invariant safety net.
func (p Params) withDefaults() Params {
	if p.MinSize <= 0 {
		p.MinSize = minSize
	}
	if p.TargetLen <= 0 {
		p.TargetLen = targetLen
	}
	if p.MaxSize <= 0 {
		p.MaxSize = maxSize
	}
	if p.OverlapMax <= 0 {
		p.OverlapMax = overlapMax
	}
	if p.MinSize >= p.TargetLen || p.TargetLen > p.MaxSize {
		return DefaultParams()
	}
	return p
}
