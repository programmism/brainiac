// Consolidation page bounds and totals, shared across operator clients.

package core

import (
	"context"
	"errors"
	"fmt"
)

const (
	defaultConsolidationLimit = 10
	maxConsolidationLimit     = 100
)

// ErrConsolidationPage denotes invalid consolidation pagination parameters.
var ErrConsolidationPage = errors.New("invalid consolidation page")

// ConsolidationPage describes the window applied to each ranked section.
type ConsolidationPage struct {
	Counts     map[string]int `json:"counts"`
	Limit      int            `json:"limit"`
	Offset     int            `json:"offset"`
	NextOffset int            `json:"next_offset,omitempty"`
}

// ConsolidatePage runs the same pass as Consolidate and returns a window of each
// ranked section with full totals. A zero limit selects the default page size.
func (c *Core) ConsolidatePage(ctx context.Context, refresh bool, limit, offset int) (*ConsolidationReport, error) {
	if limit < 0 || limit > maxConsolidationLimit || offset < 0 {
		return nil, fmt.Errorf("%w: limit must be 0–%d and offset must be non-negative", ErrConsolidationPage, maxConsolidationLimit)
	}
	if limit == 0 {
		limit = defaultConsolidationLimit
	}
	return c.consolidate(ctx, refresh, &ConsolidationPage{Limit: limit, Offset: offset})
}

func (p *ConsolidationPage) setCounts(counts map[string]int) {
	p.Counts = counts
	for _, count := range counts {
		if count-p.Offset > p.Limit {
			p.NextOffset = p.Offset + p.Limit
			return
		}
	}
}

func pageItems[T any](p *ConsolidationPage, items []T) []T {
	start := min(p.Offset, len(items))
	end := start + min(p.Limit, len(items)-start)
	return items[start:end]
}
