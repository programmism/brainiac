// Measures and records recall outcomes in core, shared by every adapter.

package core

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"log/slog"
	"time"

	"github.com/programmism/brainiac/internal/store"
)

func (c *Core) logRecall(ctx context.Context, query, project string, elapsed time.Duration, res *RecallResult) {
	if c.pool == nil {
		return
	}
	entry, err := recallLogEntry(query, project, elapsed, res)
	if err != nil {
		slog.WarnContext(ctx, "could not measure recall bundle size")
	}
	// Attempt the insert even after a request cancellation. Cap the wait so
	// an unavailable audit log cannot hold the response indefinitely.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Second)
	defer cancel()
	if err := store.InsertRecallLogEntry(ctx, c.pool, entry); err != nil {
		slog.WarnContext(ctx, "could not insert recall log entry")
	}
}

func recallLogEntry(query, project string, elapsed time.Duration, res *RecallResult) (store.RecallLogEntry, error) {
	entry := store.RecallLogEntry{
		QueryHash: sha256.Sum256([]byte(query)),
		Project:   project,
		LatencyUS: elapsed.Microseconds(),
		Succeeded: res != nil,
	}
	if res == nil {
		return entry, nil
	}
	entry.ChunkCount = len(res.Chunks)
	entry.NodeCount = len(res.Nodes)
	entry.EdgeCount = len(res.Edges)
	entry.EvidenceCount = len(res.EvidenceChunks)
	for _, hit := range res.Chunks {
		distance := hit.Distance
		if hit.HasDistance && distance >= 0 && distance <= 2 &&
			(entry.BestDistance == nil || distance < *entry.BestDistance) {
			entry.BestDistance = &distance
		}
	}
	bundle, err := json.Marshal(res)
	if err == nil {
		bytes := int64(len(bundle))
		entry.BundleBytes = &bytes
	}
	return entry, err
}
