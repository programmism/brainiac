// Tests for piece provenance and for the atomic regions (fences, tables) a chunk must not cut through.

package chunk

import (
	"fmt"
	"strings"
	"testing"
)

func TestSplitWithProvenance(t *testing.T) {
	// Provenance Text matches Split 1:1 (same overlap).
	text := longText()
	pieces := SplitWithProvenance(text)
	split := Split(text)
	if len(pieces) != len(split) {
		t.Fatalf("provenance/split count mismatch: %d vs %d", len(pieces), len(split))
	}
	for i := range pieces {
		if pieces[i].Text != split[i] {
			t.Fatalf("piece %d text differs from Split", i)
		}
		if i > 0 && pieces[i].Offset <= pieces[i-1].Offset {
			t.Errorf("offsets not increasing at %d: %d <= %d", i, pieces[i].Offset, pieces[i-1].Offset)
		}
	}

	// Headings: a chunk after a heading carries the nearest preceding one.
	var sb strings.Builder
	sb.WriteString("# Architecture\n\n")
	for i := 0; i < 60; i++ {
		fmt.Fprintf(&sb, "OrderService writes orders to Kafka for durability during peak load, decision %d. ", i)
	}
	sb.WriteString("\n\n## Retention policy\n\n")
	for i := 0; i < 60; i++ {
		fmt.Fprintf(&sb, "Events are retained for ninety days then archived to cold storage, note %d. ", i)
	}
	ps := SplitWithProvenance(sb.String())
	seen := map[string]bool{}
	for _, p := range ps {
		if p.Heading != "" {
			seen[p.Heading] = true
		}
	}
	if !seen["Architecture"] && !seen["Retention policy"] {
		t.Errorf("expected a heading anchor among chunks, got %v", seen)
	}
}

// prose returns n paragraphs of filler so a fenced block placed between them
// straddles what would otherwise be a natural chunk boundary.
func prose(n int) string {
	var sb strings.Builder
	for i := 0; i < n; i++ {
		fmt.Fprintf(&sb, "Paragraph %d: the quick brown fox jumps over the lazy dog by the river. ", i)
		if i%4 == 3 {
			sb.WriteString("\n\n")
		}
	}
	return sb.String()
}

func TestAtomicRegionsDetection(t *testing.T) {
	text := "before\n```go\nfunc f() {}\nx := 1\n```\nafter\n"
	regs := atomicRegions([]byte(text))
	if len(regs) != 1 {
		t.Fatalf("want 1 region, got %d: %+v", len(regs), regs)
	}
	got := text[regs[0].lo:regs[0].hi]
	want := "```go\nfunc f() {}\nx := 1\n```\n"
	if got != want {
		t.Fatalf("region = %q, want %q", got, want)
	}
	// A lone pipe line is not a table; two consecutive rows are.
	if r := atomicRegions([]byte("a | b is prose\nmore\n")); len(r) != 0 {
		t.Fatalf("lone pipe line should not be atomic: %+v", r)
	}
	tbl := "| a | b |\n|---|---|\n| 1 | 2 |\n"
	if r := atomicRegions([]byte(tbl)); len(r) != 1 || tbl[r[0].lo:r[0].hi] != tbl {
		t.Fatalf("table not detected as one region: %+v", r)
	}
	// An unterminated fence runs to EOF so a half-open block still isn't split.
	if r := atomicRegions([]byte("x\n```\nunclosed\n")); len(r) != 1 || r[0].hi != len("x\n```\nunclosed\n") {
		t.Fatalf("unterminated fence should extend to EOF: %+v", r)
	}
}

// A fenced code block that fits within maxSize must land whole inside a single
// chunk even when surrounded by enough prose to force several chunks (#242).
func TestFencedBlockNotSplit(t *testing.T) {
	fence := "```go\n"
	for i := 0; i < 12; i++ {
		fence += fmt.Sprintf("line%02d := compute(%d) // keep this whole\n", i, i)
	}
	fence += "```"
	text := prose(30) + "\n\n" + fence + "\n\n" + prose(30)

	chunks := Split(text)
	if len(chunks) < 3 {
		t.Fatalf("expected several chunks, got %d", len(chunks))
	}
	whole := false
	for _, c := range chunks {
		if strings.Contains(c, fence) {
			whole = true
		}
		// No chunk should contain an opening fence without its close (a mid-split).
		if n := strings.Count(c, "```"); n%2 != 0 {
			t.Errorf("chunk splits a code fence (odd ``` count): %q", c)
		}
	}
	if !whole {
		t.Fatalf("fenced block was not kept whole in any chunk")
	}
}

// A Markdown table that fits within maxSize is likewise kept intact.
func TestTableNotSplit(t *testing.T) {
	var tb strings.Builder
	tb.WriteString("| id | name | note |\n|----|------|------|\n")
	for i := 0; i < 12; i++ {
		fmt.Fprintf(&tb, "| %d | row-%02d | keep this row intact |\n", i, i)
	}
	table := strings.TrimRight(tb.String(), "\n")
	text := prose(30) + "\n\n" + table + "\n\n" + prose(30)

	for _, c := range Split(text) {
		if strings.Contains(c, "| id | name | note |") && !strings.Contains(c, "row-11") {
			t.Fatalf("table header separated from its last row — split mid-table:\n%q", c)
		}
	}
}

// A table too large to fit one chunk splits across chunks, and every continuation
// fragment repeats the header + separator so each is a self-describing table (#369).
func TestTableHeaderRepeatedOnSplit(t *testing.T) {
	const header = "| id | owner | service |"
	const sep = "|----|-------|---------|"
	var tb strings.Builder
	tb.WriteString(header + "\n" + sep + "\n")
	for i := 0; i < 120; i++ { // large enough to exceed maxSize and split
		fmt.Fprintf(&tb, "| %03d | owner-%03d | service-payments-team-%03d |\n", i, i, i)
	}
	text := strings.TrimRight(tb.String(), "\n")

	pieces := SplitWithProvenance(text)
	if len(pieces) < 2 {
		t.Fatalf("a >maxSize table should split into >=2 chunks, got %d", len(pieces))
	}
	bound := maxSize + overlapMax + 1
	fragments := 0
	for _, p := range pieces {
		if len(p.Text) > bound {
			t.Fatalf("chunk exceeds size bound %d: got %d", bound, len(p.Text))
		}
		if !strings.Contains(p.Text, "owner-") {
			continue // not a body-bearing fragment
		}
		fragments++
		if !strings.Contains(p.Text, header) {
			t.Fatalf("table fragment missing repeated header:\n%q", p.Text)
		}
	}
	if fragments < 2 {
		t.Fatalf("expected the header carried across >=2 table fragments, got %d", fragments)
	}
}
