// Context carried into a chunk from the text above it: the enclosing heading and a repeated table header.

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
)

// tableHeaderOverlap returns a Markdown table's header + separator rows when
// offset falls inside that table's *body* (i.e. a chunk boundary split the table
// and this chunk starts past the header) — so the continuation fragment repeats the
// header and reads as a table on its own (#369). Returns "" when offset isn't in a
// table body, or when the header wouldn't fit the overlap budget (falls back to the
// generic overlap, preserving the size bound).
func tableHeaderOverlap(b []byte, offset int, regions []region, p Params) string {
	for _, r := range regions {
		if offset <= r.lo || offset >= r.hi {
			continue
		}
		if !isTableRow(b[r.lo:min(r.lo+lineLen(b, r.lo), r.hi)]) {
			continue // a fenced-code region, not a table
		}
		// The header is the first two rows (header + separator); find where the
		// separator row ends. If this chunk already starts at/before the header,
		// there is nothing to repeat.
		sepEnd := secondRowEnd(b, r.lo, r.hi)
		if sepEnd == 0 || offset < sepEnd {
			return ""
		}
		hdr := strings.TrimSpace(string(b[r.lo:sepEnd]))
		if len(hdr) == 0 || len(hdr) > p.OverlapMax {
			return ""
		}
		return hdr
	}
	return ""
}

// lineLen returns the length of the line beginning at start (through its newline).
func lineLen(b []byte, start int) int {
	for i := start; i < len(b); i++ {
		if b[i] == '\n' {
			return i - start + 1
		}
	}
	return len(b) - start
}

// secondRowEnd returns the offset just past the second line (the table separator
// row) within [lo, hi), or 0 if there is no second line.
func secondRowEnd(b []byte, lo, hi int) int {
	firstEnd := lo + lineLen(b, lo)
	if firstEnd >= hi {
		return 0
	}
	return min(firstEnd+lineLen(b, firstEnd), hi)
}

// precedingHeading returns the text of the last Markdown ATX heading (`#`..`######`
// followed by a space) that starts at or before offset, or "" if none.
func precedingHeading(b []byte, offset int) string {
	if offset > len(b) {
		offset = len(b)
	}
	heading := ""
	lineStart := 0
	for i := 0; i <= offset; i++ {
		if i == offset || (i < len(b) && b[i] == '\n') {
			if h, ok := atxHeading(b[lineStart:i]); ok {
				heading = h
			}
			lineStart = i + 1
		}
	}
	return heading
}

// atxHeading returns the heading text if line is a Markdown ATX heading.
func atxHeading(line []byte) (string, bool) {
	s := strings.TrimLeft(string(line), " ")
	n := 0
	for n < len(s) && s[n] == '#' {
		n++
	}
	if n == 0 || n > 6 || n >= len(s) || s[n] != ' ' {
		return "", false
	}
	// Strip the leading #s and any trailing closing #s / spaces.
	return strings.TrimSpace(strings.Trim(strings.TrimSpace(s[n:]), "#")), true
}
