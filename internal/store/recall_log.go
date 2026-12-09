// Persists recall telemetry without storing query text or bundle contents.

package store

import "context"

// RecallLogEntry describes one core recall attempt.
type RecallLogEntry struct {
	QueryHash     [32]byte
	Project       string
	LatencyUS     int64
	Succeeded     bool
	ChunkCount    int
	NodeCount     int
	EdgeCount     int
	EvidenceCount int
	BestDistance  *float64
	BundleBytes   *int64
}

// InsertRecallLogEntry appends one row to the recall log.
func InsertRecallLogEntry(ctx context.Context, db DBTX, e RecallLogEntry) error {
	_, err := db.Exec(ctx, `
		INSERT INTO recall_log (
			query_hash, project, latency_us, succeeded, chunk_count, node_count,
			edge_count, evidence_count, best_distance, bundle_bytes
		) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10)`,
		e.QueryHash[:], e.Project, e.LatencyUS, e.Succeeded, e.ChunkCount, e.NodeCount,
		e.EdgeCount, e.EvidenceCount, e.BestDistance, e.BundleBytes)
	return err
}
