// The ingest loop over a connector, plus pruning and delete propagation for documents the source no longer has.

package core

import (
	"context"
	"fmt"
	"strings"

	"github.com/programmism/brainiac/internal/plugins"
	"github.com/programmism/brainiac/internal/store"
)

// Ingest runs the Layer-1 pipeline for a connector: fetch → chunk → select →
// embed → store, reconciling per document (SYSTEM.md §8, PRD §8). Each document
// is actualized: unchanged chunks are kept, chunks whose content was edited away
// or removed are deleted, and new chunks are inserted — all in one transaction
// per document. A document that fails (e.g. the embedder is down) is counted and
// skipped; the run continues.
func (c *Core) Ingest(ctx context.Context, conn plugins.SourceConnector, opts IngestOptions) (IngestStats, error) {
	if c.selector == nil {
		return IngestStats{}, fmt.Errorf("ingest requires a selector")
	}

	var stats IngestStats
	// For opt-in deletion propagation (#247/#323): the set of documents the source
	// still has this run, and the URI schemes they belong to. A document present at
	// the source — even one that failed to ingest — is NOT a deletion, so it's
	// recorded as seen regardless of ingestDoc's outcome.
	seen := map[string]bool{}
	schemes := map[string]bool{}
	for doc, err := range conn.Fetch(ctx) {
		if err != nil {
			// A single fetch/pagination error must not abort the whole backfill
			// (#241): count it and keep consuming whatever the connector yields
			// next, so one bad page doesn't lose a large import. Only a cancelled
			// context is terminal. (Resuming an interrupted backfill rides on the
			// per-source mtime skip, #236; persisted connector cursors are #323.)
			if ctx.Err() != nil {
				return stats, ctx.Err()
			}
			stats.FetchErrors++
			continue
		}
		stats.Docs++
		if doc.SourceURI != "" {
			seen[doc.SourceURI] = true
			if s := sourceScheme(doc.SourceURI); s != "" {
				schemes[s] = true
			}
		}
		if err := c.ingestDoc(ctx, doc, opts, &stats); err != nil {
			stats.Failed++ // skip this doc, keep going
			continue
		}
	}

	// Propagate source-side deletions only on an explicit opt-in and a CLEAN sweep:
	// any fetch or document error means we can't tell "deleted" from "temporarily
	// unavailable", so we keep everything (fail-safe — never delete on doubt).
	if opts.PruneMissing && !opts.DryRun && stats.FetchErrors == 0 && stats.Failed == 0 {
		if err := c.pruneMissingDocs(ctx, seen, schemes, &stats); err != nil {
			return stats, err
		}
	}
	if !opts.DryRun {
		c.auditScopedWrite(ctx, "ingest", "", opts.Project)
	}
	return stats, nil
}

// sourceScheme returns the "scheme://" prefix of a source URI (e.g.
// "markdown://docs/a.md" -> "markdown://"), or "" if it has none. Deletion
// propagation is scoped by this prefix so one connector's sweep never removes
// another connector's documents (#323).
func sourceScheme(uri string) string {
	if i := strings.Index(uri, "://"); i > 0 {
		return uri[:i+len("://")]
	}
	return ""
}

// pruneMissingDocs removes documents that were previously synced under one of the
// swept schemes but are absent from this run — the opt-in deletion-propagation
// path (#247/#323). Deletion is membership-based (#387): a document's chunks are
// removed only when this source was their last claim, so content another source
// still vouches for survives; the document's source_sync row is deleted so a
// later run doesn't resurrect the skip. Each document is its own transaction.
func (c *Core) pruneMissingDocs(ctx context.Context, seen, schemes map[string]bool, stats *IngestStats) error {
	for scheme := range schemes {
		uris, err := store.SourceSyncURIsWithScheme(ctx, c.pool, scheme)
		if err != nil {
			return err
		}
		for _, uri := range uris {
			if seen[uri] {
				continue
			}
			deleted, err := c.propagateDelete(ctx, uri)
			if err != nil {
				return err
			}
			stats.Deleted += int(deleted)
			stats.DeletedDocs++
		}
	}
	return nil
}

// propagateDelete removes one document that no longer exists at its source: drop
// this source's chunk memberships, prune chunks whose last source is now gone
// (#387), and delete its source_sync row so a later run doesn't resurrect the skip.
// One transaction. Returns how many chunks were actually deleted (0 if every chunk
// is still vouched for by another source). Shared by the full-sweep prune
// (#247) and the Watch()-driven delete stream (#323).
func (c *Core) propagateDelete(ctx context.Context, uri string) (int64, error) {
	var deleted int64
	err := store.WithTx(ctx, c.pool, func(db store.DBTX) error {
		if _, err := store.DropChunkSourceMembershipNotIn(ctx, db, uri, nil); err != nil {
			return err
		}
		d, err := store.PruneOrphanChunks(ctx, db)
		if err != nil {
			return err
		}
		deleted = d
		return store.DeleteSourceSync(ctx, db, uri)
	})
	return deleted, err
}
