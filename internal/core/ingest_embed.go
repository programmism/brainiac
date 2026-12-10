// Embedding during ingest: batched calls with progress reporting, and the content hash.

package core

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"

	"github.com/programmism/brainiac/internal/plugins"
)

// embedWithProgress embeds texts, emitting a running snapshot between batches
// when opts.OnProgress is set (#139). Without a callback it defers to embedTexts
// (the single fast path — the batch embedder still batches internally), so the
// common case is unchanged.
func (c *Core) embedWithProgress(ctx context.Context, sourceURI string, texts []string, opts IngestOptions, stats *IngestStats) ([][]float32, error) {
	if opts.OnProgress == nil || len(texts) == 0 {
		return c.embedTexts(ctx, texts)
	}
	opts.OnProgress(IngestProgress{Doc: sourceURI, ToEmbed: len(texts), Stats: *stats})
	embs := make([][]float32, 0, len(texts))
	for start := 0; start < len(texts); start += ingestProgressStep {
		end := min(start+ingestProgressStep, len(texts))
		part, err := c.embedTexts(ctx, texts[start:end])
		if err != nil {
			return nil, err
		}
		embs = append(embs, part...)
		opts.OnProgress(IngestProgress{Doc: sourceURI, Embedded: len(embs), ToEmbed: len(texts), Stats: *stats})
	}
	return embs, nil
}

// embedTexts embeds document texts, using the embedder's batch path when it exposes
// one (far fewer round-trips on bulk ingest — #140) and falling back to one call
// per text otherwise. The result is aligned 1:1 with texts.
func (c *Core) embedTexts(ctx context.Context, texts []string) ([][]float32, error) {
	if len(texts) == 0 {
		return nil, nil
	}
	if be, ok := c.embedder.(plugins.BatchEmbedder); ok {
		embs, err := be.EmbedBatch(ctx, texts)
		if err != nil {
			return nil, err
		}
		if len(embs) != len(texts) {
			return nil, fmt.Errorf("batch embed returned %d vectors for %d texts", len(embs), len(texts))
		}
		return embs, nil
	}
	embs := make([][]float32, len(texts))
	for i, t := range texts {
		v, err := c.embedder.Embed(ctx, t)
		if err != nil {
			return nil, err
		}
		embs[i] = v
	}
	return embs, nil
}

func hashText(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}
