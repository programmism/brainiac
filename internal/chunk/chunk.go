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

import (
	"strings"
	"unicode/utf8"
)

// Two masks (normalized chunking): a stricter one below the target length makes
// cuts rare (chunks grow toward the target); a looser one above makes them
// likely (chunks cut soon after). This centers the size distribution.
const (
	maskStrict uint64 = (1 << 12) - 1
	maskLoose  uint64 = (1 << 8) - 1
)

// gear is a fixed, deterministic byte→hash table (splitmix64 of the index).
var gear [256]uint64

func init() {
	x := uint64(0)
	for i := range gear {
		x += 0x9E3779B97F4A7C15
		z := x
		z = (z ^ (z >> 30)) * 0xBF58476D1CE4E5B9
		z = (z ^ (z >> 27)) * 0x94D049BB133111EB
		gear[i] = z ^ (z >> 31)
	}
}

// Split breaks text into content-defined chunks (trimmed, non-empty). Every chunk
// after the first is prefixed with a bounded, sentence-aligned overlap of the
// previous chunk's tail (#214).
func Split(text string) []string {
	p := DefaultParams()
	cores := splitCores([]byte(text), p)
	if len(cores) <= 1 {
		return cores
	}
	out := make([]string, 0, len(cores))
	out = append(out, cores[0])
	for i := 1; i < len(cores); i++ {
		if ov := overlapTail(cores[i-1], p); ov != "" {
			out = append(out, ov+"\n"+cores[i])
		} else {
			out = append(out, cores[i])
		}
	}
	return out
}

// splitCores produces the non-overlapping content-defined pieces (trimmed,
// non-empty) that the overlap is then layered onto.
func splitCores(b []byte, p Params) []string {
	cores, _ := splitCoresWithOffsets(b, p)
	return cores
}

// splitCoresWithOffsets is splitCores that also returns each core's byte offset in
// b (the untrimmed start), for passage-level provenance (#243).
func splitCoresWithOffsets(b []byte, p Params) (cores []string, offsets []int) {
	regions := atomicRegions(b) // structure that must not be split mid-block (#242)
	for start := 0; start < len(b); {
		end := nextCut(b, start, regions, p)
		if piece := strings.TrimSpace(string(b[start:end])); piece != "" {
			cores = append(cores, piece)
			offsets = append(offsets, start)
		}
		start = end
	}
	return cores, offsets
}

// Piece is a chunk plus its passage-level provenance (#243): the byte Offset of
// its content-defined core in the source text, and the nearest preceding Markdown
// Heading (empty if none), so a citation can point at a passage/section, not just
// the whole document.
type Piece struct {
	Text    string
	Offset  int
	Heading string
}

// SplitWithProvenance is Split, but each chunk carries its core's byte offset and
// the nearest preceding Markdown heading. Text matches Split's output 1:1 (same
// overlap), so the content hash / reconcile behavior is unchanged. Uses the default
// tuning; SplitWithProvenanceParams takes a per-source override (#401).
func SplitWithProvenance(text string) []Piece {
	return SplitWithProvenanceParams(text, DefaultParams())
}

// SplitWithProvenanceParams is SplitWithProvenance with an explicit size tuning
// (#401). Invalid params fall back to the defaults (see Params.withDefaults), so
// the size invariant always holds.
func SplitWithProvenanceParams(text string, p Params) []Piece {
	p = p.withDefaults()
	b := []byte(text)
	cores, offsets := splitCoresWithOffsets(b, p)
	if len(cores) == 0 {
		return nil
	}
	regions := atomicRegions(b)
	pieces := make([]Piece, 0, len(cores))
	for i, core := range cores {
		txt := core
		if i > 0 {
			// When a chunk begins inside a table body (a big table split across
			// chunks), carry the table's header + separator rows as the overlap so
			// each fragment is self-describing for embedding/retrieval (#369) —
			// instead of the generic previous-tail overlap. Capped to OverlapMax
			// inside tableHeaderOverlap, so the size invariant is unchanged.
			if hdr := tableHeaderOverlap(b, offsets[i], regions, p); hdr != "" {
				txt = hdr + "\n" + core
			} else if ov := overlapTail(cores[i-1], p); ov != "" {
				txt = ov + "\n" + core
			}
		}
		pieces = append(pieces, Piece{Text: txt, Offset: offsets[i], Heading: precedingHeading(b, offsets[i])})
	}
	return pieces
}

// overlapTail returns the trailing context of prev to carry into the next chunk:
// the last whole sentence(s) within the final overlapMax bytes, falling back to a
// word boundary so it never begins mid-word or mid-rune. Empty if prev has no
// usable tail.
func overlapTail(prev string, p Params) string {
	b := []byte(prev)
	from := len(b) - p.OverlapMax
	if from < 0 {
		from = 0
	}
	for from < len(b) && !utf8.RuneStart(b[from]) {
		from++
	}
	w := b[from:]
	return strings.TrimSpace(string(w[overlapStart(w):]))
}

// overlapStart finds where the tail window should begin so it starts at a clean
// boundary: just after the first sentence terminator (. ! ? or newline) if one
// exists, else after the first word break, else the window start.
func overlapStart(w []byte) int {
	for i := 0; i < len(w); i++ {
		switch {
		case w[i] == '\n':
			return i + 1
		case (w[i] == '.' || w[i] == '!' || w[i] == '?') && i+1 < len(w):
			j := i + 1
			for j < len(w) && (w[j] == ' ' || w[j] == '\t' || w[j] == '\n') {
				j++
			}
			if j < len(w) {
				return j
			}
		}
	}
	for i := 0; i < len(w); i++ {
		if w[i] == ' ' || w[i] == '\t' || w[i] == '\n' {
			return i + 1
		}
	}
	return 0
}
