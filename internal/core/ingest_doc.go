// Ingesting one document: chunk selection, extraction, dedupe and the writes that follow.

package core

import (
	"context"
	"fmt"

	"github.com/programmism/brainiac/internal/chunk"
	"github.com/programmism/brainiac/internal/model"
	"github.com/programmism/brainiac/internal/plugins"
	"github.com/programmism/brainiac/internal/store"
)

// ingestDoc actualizes a single document. Embeddings are computed outside the
// transaction (no network held open); the reconcile (delete stale + insert new)
// runs in one short transaction.
func (c *Core) ingestDoc(ctx context.Context, doc plugins.RawDoc, opts IngestOptions, stats *IngestStats) error {
	// Incremental sync (#236): skip a document whose source modification time has
	// not advanced since it was last synced — no chunking, hashing, or embedding.
	// Never skips on a DryRun (which must report the true reconcile) or when the
	// source's mtime is unknown.
	if opts.Incremental && doc.ModifiedAt != nil && !opts.DryRun {
		if prev, ok, serr := store.SourceSyncModifiedAt(ctx, c.pool, doc.SourceURI); serr == nil && ok && !doc.ModifiedAt.After(prev) {
			stats.SkippedDocs++
			return nil
		}
	}

	disc, err := c.pinWrite(ctx, discFromProject(opts.Project))
	if err != nil {
		return err
	}
	// Trust posture for this document (#273): empty defaults to untrusted, so any
	// path that forgets to set it fails closed. Untrusted forces extraction review.
	trust := opts.Trust
	if trust == "" {
		trust = model.TrustUntrusted
	}
	pieces := chunk.SplitWithProvenanceParams(normalizeText(doc.Text), opts.ChunkParams)
	chunks := make([]string, len(pieces))
	locators := make([]map[string]any, len(pieces))
	hashes := make([]string, len(pieces))
	for i, p := range pieces {
		chunks[i] = p.Text
		locators[i] = chunkLocator(doc.SourceLocator, p) // per-chunk passage anchor (#243)
		hashes[i] = hashText(p.Text)
	}

	// Membership-based "already have it" set (#389): hashes this source vouches
	// for, including chunks it shares (deduped) with other sources — so a re-ingest
	// skips them. For a single-source chunk this equals the old per-source hash set.
	existing, err := store.SourceMemberHashes(ctx, c.pool, doc.SourceURI)
	if err != nil {
		return err
	}

	// Pass 1: decide skip/link/drop/keep per chunk and collect the ones that need
	// embedding, so they can be embedded in one batch instead of one round-trip
	// each (embedding dominates bulk-ingest cost — #140).
	type pending struct {
		text    string
		hash    string
		tier    model.Tier
		quality float64
		locator map[string]any
	}
	var toEmbed []pending
	var toLink []string // ids of existing chunks this source should also vouch for (#389)
	skipped, dropped, kept, queued, deduped := 0, 0, 0, 0, 0
	for i, ck := range chunks {
		if existing[hashes[i]] {
			skipped++ // unchanged — this source already vouches for this content
			continue
		}
		// Global content dedup (#389): identical content already stored in the SAME
		// scope and trust level is reused — record this source's membership and skip
		// re-embedding and re-storing it. Scoping by scope_key keeps content inside
		// the per-project isolation wall (#120); scoping by trust keeps untrusted
		// content from inheriting a trusted chunk (#273). The chunk survives until
		// its LAST source drops it.
		if id, ok, err := store.ChunkIDByHashScoped(ctx, c.pool, hashes[i], model.ScopeKey(disc), trust); err != nil {
			return err
		} else if ok {
			toLink = append(toLink, id)
			deduped++
			continue
		}
		score := c.selector.Score(ck)
		if score.Decision == plugins.Drop {
			dropped++
			continue
		}
		tier := model.TierHot
		if score.Decision == plugins.Queue {
			tier = model.TierCold
			queued++
		} else {
			kept++
		}
		toEmbed = append(toEmbed, pending{text: ck, hash: hashes[i], tier: tier, quality: score.Quality, locator: locators[i]})
	}

	// Dry run: report what would happen — including how many stale chunks would be
	// deleted (stored hashes no longer present) — without embedding or writing (#142).
	if opts.DryRun {
		have := make(map[string]bool, len(hashes))
		for _, h := range hashes {
			have[h] = true
		}
		wouldDelete := 0
		for h := range existing {
			if !have[h] {
				wouldDelete++
			}
		}
		stats.Chunks += len(chunks)
		stats.Skipped += skipped
		stats.Deduped += deduped
		stats.Dropped += dropped
		stats.Kept += kept
		stats.Queued += queued
		stats.Deleted += wouldDelete
		return nil
	}

	// Pass 2: embed all pending chunks (batched when the embedder supports it),
	// before the tx so no network is held open across the reconcile.
	texts := make([]string, len(toEmbed))
	for i, p := range toEmbed {
		texts[i] = p.text
	}
	embs, err := c.embedWithProgress(ctx, doc.SourceURI, texts, opts, stats)
	if err != nil {
		return fmt.Errorf("embed chunks: %w", err)
	}
	inserts := make([]*model.Chunk, 0, len(toEmbed))
	for i, p := range toEmbed {
		emb := embs[i]
		if len(emb) != model.SchemaEmbeddingDims {
			return fmt.Errorf("embedding has %d dims, schema expects %d (wrong embedding model?)", len(emb), model.SchemaEmbeddingDims)
		}
		inserts = append(inserts, &model.Chunk{
			Text: p.text, Embedding: emb, SourceURI: doc.SourceURI, SourceLocator: p.locator,
			QualityScore: p.quality, Tier: p.tier, ContentHash: p.hash, SourceModifiedAt: doc.ModifiedAt,
			Discriminators: disc, Trust: trust,
		})
	}

	var deleted int64
	err = store.WithTx(ctx, c.pool, func(db store.DBTX) error {
		// Membership-based reconcile (#244/#387): drop this source's claim on the
		// content it no longer carries, then delete only the chunks whose LAST
		// source is now gone. For a single-source chunk this is identical to the old
		// per-source delete (its sole membership drops → it's orphaned → pruned); for
		// content another source still vouches for, the chunk survives.
		if _, err := store.DropChunkSourceMembershipNotIn(ctx, db, doc.SourceURI, hashes); err != nil {
			return err
		}
		d, err := store.PruneOrphanChunks(ctx, db)
		if err != nil {
			return err
		}
		deleted = d
		// Enforce the namespace chunk quota after the stale-chunk delete, so a
		// re-ingest that replaces content isn't wrongly rejected (#186).
		if err := checkChunkQuota(ctx, db, len(inserts)); err != nil {
			return err
		}
		for _, ch := range inserts {
			if err := store.InsertChunk(ctx, db, ch); err != nil {
				return err
			}
		}
		// Global dedup (#389): this source also vouches for content already stored
		// under another source — record membership without re-storing the chunk.
		for _, id := range toLink {
			if err := store.RecordChunkSource(ctx, db, id, doc.SourceURI); err != nil {
				return err
			}
		}
		// Record the sync point so a later incremental run can skip this document
		// if its source hasn't advanced (#236). Atomic with the reconcile above.
		return store.UpsertSourceSync(ctx, db, doc.SourceURI, doc.ModifiedAt)
	})
	if err != nil {
		return err
	}

	stats.Chunks += len(chunks)
	stats.Skipped += skipped
	stats.Deduped += deduped
	stats.Dropped += dropped
	stats.Kept += kept
	stats.Queued += queued
	stats.Deleted += int(deleted)
	c.ingestedChunks.Add(uint64(len(inserts))) // process-lifetime throughput counter (#319)

	// Optional Layer-2 extraction: derive nodes/edges from the freshly-stored
	// hot chunks. Runs after the chunk reconcile (chunks are provenance and must
	// persist even if extraction fails), best-effort so one bad chunk never fails
	// the whole document. Untrusted content always forces review (#273).
	forceReview := trust == model.TrustUntrusted
	switch {
	case c.batchExtractor != nil:
		// Async batch path (#420/#430): submit this document's hot chunks as one
		// Message Batch instead of extracting synchronously; `kb poll-batches`
		// applies the results later. custom_id is the content hash (stable, deduped).
		seen := map[string]bool{}
		var items []BatchWorkItem
		for _, p := range toEmbed {
			if p.tier != model.TierHot || seen[p.hash] {
				continue
			}
			seen[p.hash] = true
			items = append(items, BatchWorkItem{
				CustomID: p.hash, Text: p.text, SourceURI: doc.SourceURI,
				Discriminators: disc, ForceReview: forceReview,
			})
		}
		if len(items) > 0 {
			if _, err := c.SubmitExtractionBatch(ctx, items); err != nil {
				stats.ExtractFailed += len(items)
				c.extractFailures.Add(uint64(len(items)))
			} else {
				stats.BatchesSubmitted++
			}
		}
	case c.extractor != nil:
		for _, p := range toEmbed {
			if p.tier != model.TierHot {
				continue // extract from kept knowledge only, not the cold queue
			}
			n, e, err := c.extractChunk(ctx, p.text, doc.SourceURI, disc, forceReview)
			if err != nil {
				stats.ExtractFailed++
				c.extractFailures.Add(1) // process-lifetime extraction-failure counter (#319)
				continue
			}
			stats.ExtractedNodes += n
			stats.ExtractedEdges += e
		}
	}
	return nil
}
