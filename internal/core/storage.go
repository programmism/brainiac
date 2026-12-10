package core

import (
	"context"
	"fmt"
	"time"

	"github.com/programmism/brainiac/internal/model"
	"github.com/programmism/brainiac/internal/plugins"
	"github.com/programmism/brainiac/internal/store"
)

// reembedBatch is how many texts are embedded per round when the embedder
// supports batching — dozens of round-trips instead of one per chunk (#219).
const reembedBatch = 128

// Reembed recomputes every chunk's embedding from its stored raw text using the
// current embedder — the migration path for an embedding-model upgrade, with no
// source re-read (SYSTEM.md §13.5). Embeds in batches via the batch embedder when
// available, and commits each batch, so a failure mid-run keeps the batches
// already done (re-running is idempotent — #219). Returns the count re-embedded.
func (c *Core) Reembed(ctx context.Context) (int, error) {
	chunks, err := store.AllChunkTexts(ctx, c.pool)
	if err != nil {
		return 0, err
	}
	batcher, canBatch := c.embedder.(plugins.BatchEmbedder)
	updated := 0
	defer func() {
		if updated > 0 {
			c.audit(ctx, "reembed", "", "")
		}
	}()
	for start := 0; start < len(chunks); start += reembedBatch {
		end := start + reembedBatch
		if end > len(chunks) {
			end = len(chunks)
		}
		batch := chunks[start:end]

		var embs [][]float32
		if canBatch {
			texts := make([]string, len(batch))
			for i, ck := range batch {
				texts[i] = ck.Text
			}
			embs, err = batcher.EmbedBatch(ctx, texts)
			if err != nil {
				return updated, fmt.Errorf("embed batch: %w", err)
			}
		} else {
			embs = make([][]float32, len(batch))
			for i, ck := range batch {
				if embs[i], err = c.embedder.Embed(ctx, ck.Text); err != nil {
					return updated, fmt.Errorf("embed chunk %s: %w", ck.ID, err)
				}
			}
		}
		for i, ck := range batch {
			if err := store.UpdateChunkEmbedding(ctx, c.pool, ck.ID, embs[i]); err != nil {
				return updated, err
			}
			updated++
		}
	}
	return updated, nil
}

// ReembedNodes rebuilds node vectors from stored summaries using the current
// document embedder. It returns the number of vectors successfully written,
// including on a partial failure. Nodes without a summary are skipped.
func (c *Core) ReembedNodes(ctx context.Context) (int, error) {
	if c.embedder == nil {
		return 0, fmt.Errorf("re-embed nodes: no embedder configured")
	}

	updated := 0
	for after := ""; ; {
		batch, err := store.NodeSummariesForReembed(ctx, c.pool, after, reembedBatch)
		if err != nil {
			return updated, fmt.Errorf("read node summaries: %w", err)
		}
		if len(batch) == 0 {
			return updated, nil
		}

		texts := make([]string, len(batch))
		for i, node := range batch {
			texts[i] = node.Text
		}
		embs, err := c.embedTexts(ctx, texts)
		if err != nil {
			return updated, fmt.Errorf("embed node summaries: %w", err)
		}
		for i, node := range batch {
			if len(embs[i]) == 0 {
				return updated, fmt.Errorf("embed node %s: empty embedding", node.ID)
			}
			written, err := store.UpdateNodeEmbedding(ctx, c.pool, node, embs[i])
			if err != nil {
				return updated, fmt.Errorf("update node %s embedding: %w", node.ID, err)
			}
			if written {
				updated++
			}
		}
		if len(batch) < reembedBatch {
			return updated, nil
		}
		after = batch[len(batch)-1].ID
	}
}

// SetChunkTier moves a chunk between the hot index and the cold archive (§13.4).
func (c *Core) SetChunkTier(ctx context.Context, chunkID string, tier model.Tier) error {
	if tier != model.TierHot && tier != model.TierCold {
		return fmt.Errorf("invalid tier %q", tier)
	}
	updated, err := store.SetChunkTier(ctx, c.pool, chunkID, tier)
	if err == nil && updated > 0 {
		c.audit(ctx, "set_chunk_tier", chunkID, "")
	}
	return err
}

// SweepColdTier demotes every hot chunk older than maxHotAge to the cold archive
// (#231) — the automated hot→cold policy that bounds the hot vector index so it
// stays within RAM (SYSTEM.md §9 ★ ratio). Cold chunks keep their text + embedding
// and can be re-promoted; they just leave the default hot search path. maxHotAge
// must be > 0 (the caller decides whether tiering is enabled). Audited. Returns
// how many chunks were demoted.
func (c *Core) SweepColdTier(ctx context.Context, maxHotAge time.Duration) (int, error) {
	if maxHotAge <= 0 {
		return 0, fmt.Errorf("sweep cold tier: max_hot_age must be > 0")
	}
	n, err := store.DemoteStaleHotChunks(ctx, c.pool, time.Now().Add(-maxHotAge))
	if err != nil {
		return 0, err
	}
	c.audit(ctx, "sweep_cold_tier", maxHotAge.String(), "")
	return int(n), nil
}
