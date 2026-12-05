// Tests for the pipeline settings: ingest intervals, retention, tiering, index, retrieval, OCR and logging.

package config

import (
	"path/filepath"
	"testing"
	"time"
)

func TestIngestPruneDeletedDefaultsOffAndEnv(t *testing.T) {
	t.Setenv("DATABASE_URL", "postgres://env-dsn")
	// Default: OFF — the retention default keeps deleted content (#107), so the
	// minimal single-user config never propagates deletions.
	c, err := Load(filepath.Join(t.TempDir(), "none.yaml"))
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if c.Ingest.PruneDeleted {
		t.Fatal("PruneDeleted must default to false (opt-in)")
	}
	// Env opts in.
	t.Setenv("INGEST_PRUNE_DELETED", "true")
	c, err = Load(filepath.Join(t.TempDir(), "none.yaml"))
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if !c.Ingest.PruneDeleted {
		t.Fatal("INGEST_PRUNE_DELETED=true did not enable prune")
	}
}

func TestLoggingConfigDefaultsAndEnv(t *testing.T) {
	t.Setenv("DATABASE_URL", "postgres://env-dsn")
	// Default: JSON at info (#258).
	c, err := Load(filepath.Join(t.TempDir(), "none.yaml"))
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if c.Logging.Format != "json" || c.Logging.Level != "info" {
		t.Fatalf("default logging = %q/%q, want json/info", c.Logging.Format, c.Logging.Level)
	}
	// Env overrides both.
	t.Setenv("LOG_FORMAT", "text")
	t.Setenv("LOG_LEVEL", "debug")
	c, err = Load(filepath.Join(t.TempDir(), "none.yaml"))
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if c.Logging.Format != "text" || c.Logging.Level != "debug" {
		t.Fatalf("env not applied: %q/%q", c.Logging.Format, c.Logging.Level)
	}
	// Invalid values are rejected by Validate (via Load).
	t.Setenv("LOG_FORMAT", "xml")
	if _, err := Load(filepath.Join(t.TempDir(), "none.yaml")); err == nil {
		t.Fatal("expected error for logging.format=xml")
	}
	t.Setenv("LOG_FORMAT", "json")
	t.Setenv("LOG_LEVEL", "loud")
	if _, err := Load(filepath.Join(t.TempDir(), "none.yaml")); err == nil {
		t.Fatal("expected error for logging.level=loud")
	}
}

func TestRetentionMaxAgeEnvAndValidation(t *testing.T) {
	t.Setenv("DATABASE_URL", "postgres://x")
	c, err := Load(filepath.Join(t.TempDir(), "none.yaml"))
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if c.MaxAgeDuration() != 0 {
		t.Fatalf("default retention.max_age should be 0 (disabled), got %v", c.MaxAgeDuration())
	}
	t.Setenv("RETENTION_MAX_AGE", "8760h")
	c, err = Load(filepath.Join(t.TempDir(), "none.yaml"))
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if c.MaxAgeDuration() != 8760*time.Hour {
		t.Fatalf("retention.max_age env not applied: %v", c.MaxAgeDuration())
	}
	t.Setenv("RETENTION_MAX_AGE", "forever")
	if _, err := Load(filepath.Join(t.TempDir(), "none.yaml")); err == nil {
		t.Fatal("expected error for unparseable retention.max_age")
	}
}

func TestTieringMaxHotAgeEnvAndValidation(t *testing.T) {
	t.Setenv("DATABASE_URL", "postgres://x")
	// Default: unset → disabled (0).
	c, err := Load(filepath.Join(t.TempDir(), "none.yaml"))
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if c.MaxHotAgeDuration() != 0 {
		t.Fatalf("default max_hot_age should be 0 (disabled), got %v", c.MaxHotAgeDuration())
	}
	// Env sets a parseable duration.
	t.Setenv("TIERING_MAX_HOT_AGE", "4320h")
	c, err = Load(filepath.Join(t.TempDir(), "none.yaml"))
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if c.MaxHotAgeDuration() != 4320*time.Hour {
		t.Fatalf("max_hot_age env not applied: %v", c.MaxHotAgeDuration())
	}
	// A malformed / non-positive duration is rejected.
	t.Setenv("TIERING_MAX_HOT_AGE", "later")
	if _, err := Load(filepath.Join(t.TempDir(), "none.yaml")); err == nil {
		t.Fatal("expected error for unparseable max_hot_age")
	}
}

func TestHNSWIndexParamsEnvAndValidation(t *testing.T) {
	t.Setenv("DATABASE_URL", "postgres://x")
	// Defaults match pgvector.
	c, err := Load(filepath.Join(t.TempDir(), "none.yaml"))
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if c.Index.HNSWM != 16 || c.Index.HNSWEfConstruction != 64 {
		t.Fatalf("default HNSW params = %d/%d, want 16/64", c.Index.HNSWM, c.Index.HNSWEfConstruction)
	}
	// Env overrides.
	t.Setenv("HNSW_M", "32")
	t.Setenv("HNSW_EF_CONSTRUCTION", "128")
	c, err = Load(filepath.Join(t.TempDir(), "none.yaml"))
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if c.Index.HNSWM != 32 || c.Index.HNSWEfConstruction != 128 {
		t.Fatalf("HNSW env not applied: %d/%d", c.Index.HNSWM, c.Index.HNSWEfConstruction)
	}
	// Out-of-range m is rejected.
	t.Setenv("HNSW_M", "200")
	t.Setenv("HNSW_EF_CONSTRUCTION", "128")
	if _, err := Load(filepath.Join(t.TempDir(), "none.yaml")); err == nil {
		t.Fatal("expected error for hnsw_m > 100")
	}
	// ef_construction < 2*m is rejected.
	t.Setenv("HNSW_M", "32")
	t.Setenv("HNSW_EF_CONSTRUCTION", "40")
	if _, err := Load(filepath.Join(t.TempDir(), "none.yaml")); err == nil {
		t.Fatal("expected error for ef_construction < 2*m")
	}
}

func TestRetrievalThresholdsEnvAndValidation(t *testing.T) {
	t.Setenv("DATABASE_URL", "postgres://x")
	// Default: unset (zero) → core applies its built-in defaults.
	c, err := Load(filepath.Join(t.TempDir(), "none.yaml"))
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if c.Retrieval != (RetrievalConfig{}) {
		t.Fatalf("retrieval should default to zero (use core defaults), got %+v", c.Retrieval)
	}
	// Env overrides parse into the fields.
	t.Setenv("RETRIEVAL_MAX_CHUNK_DISTANCE", "0.80")
	t.Setenv("RETRIEVAL_NODE_DISTANCE_GAP", "0.05")
	c, err = Load(filepath.Join(t.TempDir(), "none.yaml"))
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if c.Retrieval.MaxChunkDistance != 0.80 || c.Retrieval.NodeDistanceGap != 0.05 {
		t.Fatalf("retrieval env not applied: %+v", c.Retrieval)
	}
	// Out-of-range distance is rejected.
	t.Setenv("RETRIEVAL_MAX_CHUNK_DISTANCE", "2.5")
	if _, err := Load(filepath.Join(t.TempDir(), "none.yaml")); err == nil {
		t.Fatal("expected error for max_chunk_distance > 2")
	}
	t.Setenv("RETRIEVAL_MAX_CHUNK_DISTANCE", "0.80")
	t.Setenv("RETRIEVAL_NODE_DISTANCE_GAP", "-0.1")
	if _, err := Load(filepath.Join(t.TempDir(), "none.yaml")); err == nil {
		t.Fatal("expected error for negative node_distance_gap")
	}
}

func TestOCRConfigEnvAndValidation(t *testing.T) {
	t.Setenv("DATABASE_URL", "postgres://x")
	// Default: OFF (pluggability — no OCR without explicit opt-in).
	c, err := Load(filepath.Join(t.TempDir(), "none.yaml"))
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if c.OCR.Enabled {
		t.Fatal("OCR must be OFF by default")
	}
	// Enabled + command → applied.
	t.Setenv("OCR_ENABLED", "true")
	t.Setenv("OCR_COMMAND", "tesseract")
	c, err = Load(filepath.Join(t.TempDir(), "none.yaml"))
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if !c.OCR.Enabled || c.OCR.Command != "tesseract" {
		t.Fatalf("OCR env not applied: %+v", c.OCR)
	}
	// Enabled without a command is rejected.
	t.Setenv("OCR_COMMAND", "")
	if _, err := Load(filepath.Join(t.TempDir(), "none.yaml")); err == nil {
		t.Fatal("expected error for ocr.enabled without ocr.command")
	}
}

func TestAutoImportInterval(t *testing.T) {
	c := Default()
	if c.AutoImportInterval() != 0 {
		t.Error("empty interval should be 0 (disabled)")
	}
	c.Ingest.Interval = "45s"
	if c.AutoImportInterval() != 45*time.Second {
		t.Errorf("got %v, want 45s", c.AutoImportInterval())
	}
	c.Ingest.Interval = "garbage"
	if c.AutoImportInterval() != 0 {
		t.Error("invalid interval should be 0")
	}
}

func TestSyncInterval(t *testing.T) {
	c := Default()
	if c.SyncInterval() != 0 {
		t.Error("empty sync interval should be 0 (disabled by default)")
	}
	c.Ingest.SyncInterval = "15m"
	if c.SyncInterval() != 15*time.Minute {
		t.Errorf("got %v, want 15m", c.SyncInterval())
	}
	c.Ingest.SyncInterval = "garbage"
	if c.SyncInterval() != 0 {
		t.Error("invalid sync interval should be 0")
	}
}

func TestSyncIntervalFromEnv(t *testing.T) {
	t.Setenv("DATABASE_URL", "postgres://env-dsn")
	t.Setenv("SYNC_INTERVAL", "30m")
	c, err := Load(filepath.Join(t.TempDir(), "none.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if c.SyncInterval() != 30*time.Minute {
		t.Errorf("SYNC_INTERVAL env: got %v, want 30m", c.SyncInterval())
	}
}
