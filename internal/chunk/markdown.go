// Markdown structure the splitter must respect: fenced blocks, tables, line spans.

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

// atomicRegions finds the fenced code blocks and Markdown tables in b, as
// line-aligned [lo,hi) ranges sorted by lo and non-overlapping. A table needs at
// least two consecutive pipe rows (header + separator) to count, so a lone
// pipe-bearing prose line isn't treated as structure.
func atomicRegions(b []byte) []region {
	lines := lineSpans(b)
	var regs []region
	for i := 0; i < len(lines); {
		ls, le := lines[i][0], lines[i][1]
		if fc, ok := fenceChar(b[ls:le]); ok {
			j, hi := i+1, len(b)
			for ; j < len(lines); j++ {
				if isClosingFence(b[lines[j][0]:lines[j][1]], fc) {
					hi = lines[j][1]
					j++ // consume the closing line
					break
				}
			}
			regs = append(regs, region{ls, hi})
			i = j
			continue
		}
		if isTableRow(b[ls:le]) {
			j := i + 1
			for j < len(lines) && isTableRow(b[lines[j][0]:lines[j][1]]) {
				j++
			}
			if j-i >= 2 {
				regs = append(regs, region{ls, lines[j-1][1]})
			}
			i = j
			continue
		}
		i++
	}
	return regs
}

// lineSpans returns each line's [start, end) where end is just past its trailing
// newline (or len(b) for the last line).
func lineSpans(b []byte) [][2]int {
	var spans [][2]int
	start := 0
	for i := 0; i < len(b); i++ {
		if b[i] == '\n' {
			spans = append(spans, [2]int{start, i + 1})
			start = i + 1
		}
	}
	if start < len(b) {
		spans = append(spans, [2]int{start, len(b)})
	}
	return spans
}

// fenceChar reports whether line opens a code fence (>=3 leading '`' or '~',
// after optional indentation) and which char it uses. An info string (```go) is
// allowed after the run.
func fenceChar(line []byte) (byte, bool) {
	s := strings.TrimLeft(string(line), " ")
	for _, fc := range []byte{'`', '~'} {
		n := 0
		for n < len(s) && s[n] == fc {
			n++
		}
		if n >= 3 {
			return fc, true
		}
	}
	return 0, false
}

// isClosingFence reports whether line is a closing fence for char fc: only fc
// repeated >=3 times, with no info string (per CommonMark).
func isClosingFence(line []byte, fc byte) bool {
	s := strings.TrimSpace(string(line))
	if len(s) < 3 {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] != fc {
			return false
		}
	}
	return true
}

// isTableRow reports whether line looks like a Markdown table row: after
// optional indentation it starts with a pipe.
func isTableRow(line []byte) bool {
	s := strings.TrimLeft(string(line), " \t")
	return len(s) > 0 && s[0] == '|'
}

// snap moves a cut back to the nearest line break (preferred) or whitespace
// within the look-back window, and guarantees a rune boundary. It is purely a
// function of local content, so it preserves the self-healing property.
func snap(b []byte, lo, cut int) int {
	if cut >= len(b) {
		return len(b)
	}
	from := cut - snapWindow
	if from < lo {
		from = lo
	}
	space := -1
	for j := cut; j >= from; j-- {
		if b[j] == '\n' {
			return j
		}
		if space < 0 && (b[j] == ' ' || b[j] == '\t') {
			space = j
		}
	}
	if space >= 0 {
		return space
	}
	for cut > lo && !utf8.RuneStart(b[cut]) {
		cut--
	}
	return cut
}
