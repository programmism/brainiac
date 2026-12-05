// Choosing where to cut: the content-defined boundary, and backing off so a cut never lands inside an atomic region.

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

// nextCut returns the byte offset where the chunk beginning at start should end.
func nextCut(b []byte, start int, regions []region, p Params) int {
	n := len(b)
	if n-start <= p.MinSize {
		return n
	}
	limit := start + p.MaxSize
	if limit > n {
		limit = n
	}
	target := start + p.TargetLen

	var hash uint64
	i := start
	for ; i < limit; i++ {
		hash = (hash << 1) + gear[b[i]]
		if i-start < p.MinSize {
			continue
		}
		mask := maskStrict
		if i >= target {
			mask = maskLoose
		}
		if hash&mask == 0 {
			i++ // cut after the boundary byte
			break
		}
	}
	return avoidSplit(b, start, snap(b, start+p.MinSize, i), regions, p)
}

// region is a byte range [lo,hi) covering an atomic structure — a fenced code
// block or a Markdown table — that should not be split mid-block (#242). lo and
// hi are line-aligned (the start of the opening line and the end of the closing
// line), so cutting at either is clean.
type region struct{ lo, hi int }

// avoidSplit moves a proposed cut that lands *inside* an atomic region to a clean
// boundary, so code fences and tables aren't halved. Preference: keep the whole
// block in this chunk when it still fits within maxSize; otherwise cut just
// before the block so it starts the next chunk (where it gets its own shot at
// staying whole). A block that already spans from the chunk's start and exceeds
// maxSize *must* be split — but at a structured boundary (a blank line or a
// top-level line start / table row) rather than an arbitrary rolling-hash cut, so
// a big code file or table breaks into coherent pieces (#350).
func avoidSplit(b []byte, start, cut int, regions []region, p Params) int {
	for _, r := range regions {
		if r.lo >= cut {
			break // regions are sorted; none can contain cut past here
		}
		if cut > r.lo && cut < r.hi { // cut strictly inside this region
			if r.hi-start <= p.MaxSize {
				return r.hi // keep the block whole
			}
			if r.lo > start {
				return r.lo // cut before the block; it begins the next chunk
			}
			return structuredCut(b, start+p.MinSize, cut) // oversized from chunk start
		}
	}
	return cut
}

// structuredCut picks the best split point in (lo, cut] for an oversized code/
// table block (#350): the position just after the last blank line (a natural
// break between functions/paragraphs), else the last top-level line start (a
// newline followed by a non-indented, non-empty line — a symbol boundary, and for
// a pipe table every row start), else cut unchanged. Result is always in [lo, cut]
// so the maxSize bound holds and no line is split mid-way.
func structuredCut(b []byte, lo, cut int) int {
	if cut > len(b) {
		cut = len(b)
	}
	blank, topLevel := -1, -1
	for i := cut - 1; i > lo; i-- {
		if b[i] != '\n' {
			continue
		}
		next := i + 1
		if next >= cut { // the newline is the last byte before the cut — no content after
			continue
		}
		switch {
		case b[next] == '\n':
			// b[i] then an empty line → a blank-line break; split after the empty line.
			if blank < 0 && next+1 <= cut {
				blank = next + 1
			}
		case b[next] != ' ' && b[next] != '\t':
			// a new line starting at column 0 — a likely top-level symbol / table row.
			if topLevel < 0 {
				topLevel = next
			}
		}
	}
	if blank > lo && blank <= cut {
		return blank
	}
	if topLevel > lo && topLevel <= cut {
		return topLevel
	}
	return cut
}
