// Configuration for the pipeline and the server: ingest, OCR, retention, tiering, index, retrieval, logging, HTTP and storage.

package config

import (
	"encoding/base64"
	"fmt"
	"strings"
	"time"
)

// IngestConfig controls optional background auto-import.
type IngestConfig struct {
	// Interval as a Go duration string (e.g. "60s"); empty disables auto-import.
	Interval string `yaml:"interval"`
	// SyncInterval, a Go duration string (e.g. "15m"), enables the opt-in
	// in-process background sync of the configured remote connectors (#428) —
	// notion/slack/github/… are re-ingested on this timer, the same work `kb sync`
	// does by hand. Empty (the default) disables it, so the minimal single-user
	// stack is unchanged; markdown auto-import stays governed by Interval.
	SyncInterval string `yaml:"sync_interval,omitempty"`
	// PruneDeleted propagates source-side deletions on auto-import (#247/#323): a
	// local doc removed from ./data/docs is removed from memory on the next sweep.
	// Off by default — the retention default (#107) keeps deleted content — so it's
	// strictly opt-in via INGEST_PRUNE_DELETED=true.
	PruneDeleted bool `yaml:"prune_deleted,omitempty"`
	// WatchMarkdown ingests markdown dirs on filesystem change instead of waiting
	// for the next Interval tick (#436) — a dropped file appears in seconds. Off by
	// default (WATCH_MARKDOWN=true), so the minimal stack keeps the timer behavior.
	// Complements Interval rather than replacing it; both may run.
	WatchMarkdown bool `yaml:"watch_markdown,omitempty"`
}

// AutoImportInterval returns the parsed interval, or 0 if unset/invalid.
func (c *Config) AutoImportInterval() time.Duration {
	d, err := time.ParseDuration(c.Ingest.Interval)
	if err != nil {
		return 0
	}
	return d
}

// SyncInterval returns the parsed background connector-sync interval (#428), or 0
// if unset/invalid — 0 keeps the in-process scheduler off (opt-in).
func (c *Config) SyncInterval() time.Duration {
	d, err := time.ParseDuration(c.Ingest.SyncInterval)
	if err != nil {
		return 0
	}
	return d
}

// CurateConfig controls the background librarian pass (the cleanup scheduler).
//
// Off unless Interval is set, deliberately and by default. A pass is read-only
// apart from re-flagging edges whose source changed: it proposes and logs, and
// it applies nothing. Deciding what to merge, retire or split stays a person's
// job, so nothing destructive ever runs on a timer.
type CurateConfig struct {
	// Interval as a Go duration string (e.g. "24h"); empty keeps it off.
	Interval string `yaml:"interval,omitempty"`
}

// CurateInterval returns the parsed librarian-pass interval, or 0 — which keeps
// the scheduler off — when it is unset or unparseable.
func (c *Config) CurateInterval() time.Duration {
	d, err := time.ParseDuration(c.Curate.Interval)
	if err != nil {
		return 0
	}
	return d
}

// OCRConfig enables the opt-in OCR fallback for scanned/image-only PDFs (#356).
// Off by default (pluggability): only when Enabled and an external Command is set
// does an image-only PDF get OCR'd. Command is invoked as `<command> <pdf-file>
// stdout` (tesseract's CLI) and must print the recognized text to stdout; wrap a
// different tool in a script matching that contract.
type OCRConfig struct {
	Enabled bool   `yaml:"enabled,omitempty"`
	Command string `yaml:"command,omitempty"`
}

// RetentionConfig controls the historical-row retention sweep (#363). MaxAge is a
// Go duration ("8760h" = 1y); empty/zero disables it (keep everything). When set,
// `kb sweep-retention` hard-deletes historical (superseded) nodes/edges older than
// it — current rows are never affected.
type RetentionConfig struct {
	MaxAge string `yaml:"max_age,omitempty"`
}

// MaxAgeDuration parses Retention.MaxAge; 0 (disabled) on empty or unparseable.
func (c *Config) MaxAgeDuration() time.Duration {
	if c.Retention.MaxAge == "" {
		return 0
	}
	d, err := time.ParseDuration(c.Retention.MaxAge)
	if err != nil {
		return 0
	}
	return d
}

// TieringConfig controls the automated hot→cold demotion policy (#231). MaxHotAge
// is a Go duration ("4320h" = 180d); empty/zero disables demotion (tiering stays
// promote-only). When set, `kb sweep-tiers` archives hot chunks older than it to
// keep the hot vector index within RAM.
type TieringConfig struct {
	MaxHotAge string `yaml:"max_hot_age,omitempty"`
}

// MaxHotAgeDuration parses MaxHotAge; 0 (disabled) on empty or unparseable.
func (c *Config) MaxHotAgeDuration() time.Duration {
	if c.Tiering.MaxHotAge == "" {
		return 0
	}
	d, err := time.ParseDuration(c.Tiering.MaxHotAge)
	if err != nil {
		return 0
	}
	return d
}

// IndexConfig tunes the HNSW vector-index build parameters (#233) applied by the
// `reindex` command. Defaults match pgvector's (m=16, ef_construction=64); raise
// them ahead of a large (10M+) tier for better recall at the cost of build time
// and index size.
type IndexConfig struct {
	HNSWM              int `yaml:"hnsw_m,omitempty"`
	HNSWEfConstruction int `yaml:"hnsw_ef_construction,omitempty"`
}

// RetrievalConfig tunes the cosine-distance gates for retrieval (#332) so a
// deployment can calibrate for its embedding model/domain without a rebuild. Zero
// means "use the built-in default"; cosine distance runs 0..2, gaps are >= 0.
type RetrievalConfig struct {
	MaxChunkDistance float64 `yaml:"max_chunk_distance,omitempty"` // Dense and lexical chunk cutoff
	ChunkDistanceGap float64 `yaml:"chunk_distance_gap,omitempty"` // Dense chunk relative gap
	MaxNodeDistance  float64 `yaml:"max_node_distance,omitempty"`  // Recall absolute cutoff
	NodeDistanceGap  float64 `yaml:"node_distance_gap,omitempty"`  // Recall relative gap
	// RelatedEntities adds the recall bundle's neighbour-hint section; off by
	// default. RelatedEntitiesMaxDistance is its cutoff (zero = built-in).
	RelatedEntities            bool    `yaml:"related_entities,omitempty"`
	RelatedEntitiesMaxDistance float64 `yaml:"related_entities_max_distance,omitempty"`
}

// LoggingConfig controls the application logger (#258). The access log is always
// JSON; these tune the app logger's rendering and verbosity.
type LoggingConfig struct {
	// Format is "json" (default — Docker's json-file driver rotates it, so the
	// durable log survives crashes) or "text" for human-readable local runs.
	Format string `yaml:"format,omitempty"`
	// Level is debug|info|warn|error (default info). Bridged stdlib log.Printf
	// lines emit at info, so a level above info also drops those.
	Level string `yaml:"level,omitempty"`
}

// HTTPConfig configures the REST/WebUI server.
type HTTPConfig struct {
	Addr string `yaml:"addr"`
	// AuthToken, if set, is the bearer token required for write endpoints.
	// Prefer setting it via AUTH_TOKEN in the environment.
	AuthToken string `yaml:"auth_token,omitempty"`
	// RateLimitRPS caps sustained /api requests per second per client (#270);
	// 0 disables. A "client" is the principal (Layer 2), else the bearer token,
	// else the source IP. Each /api/search triggers an Ollama embed, so this is the
	// first line of defense against one caller exhausting shared Ollama/DB.
	RateLimitRPS float64 `yaml:"rate_limit_rps,omitempty"`
	// RateLimitBurst is the token-bucket depth — the largest instantaneous burst
	// allowed above the sustained rate. Defaults to ceil(RateLimitRPS) (min 1) when
	// rate limiting is on and this is unset.
	RateLimitBurst int `yaml:"rate_limit_burst,omitempty"`
	// MCP, when true, also serves the MCP tool surface over streamable HTTP at
	// POST/GET /mcp (behind AUTH_TOKEN), so clients can register it as an HTTP
	// transport and auto-reconnect across app restarts. Off by default; stdio
	// (cmd/mcp) stays the default transport. Env override: MCP_HTTP. Layer-1 only
	// in v1 — rejected when hard-isolation principals are configured (#440).
	MCP bool `yaml:"mcp,omitempty"`
}

// StorageConfig points at Postgres. DSN is a secret — set it via DATABASE_URL.
type StorageConfig struct {
	DSN string `yaml:"dsn"`
	// EncryptionKey is a base64-encoded 32-byte AES-256 key for optional
	// app-level chunk-text encryption at rest (#377). Empty = off (plaintext, the
	// default). Set via ENCRYPTION_KEY.
	EncryptionKey string `yaml:"encryption_key,omitempty"`
	// RetiredKeys are previously-primary base64 keys still accepted for READS during
	// key rotation (#403), so data encrypted under them stays readable until
	// `kb reencrypt` migrates it onto the current EncryptionKey. Set via
	// ENCRYPTION_KEYS_RETIRED (comma-separated base64).
	RetiredKeys []string `yaml:"retired_keys,omitempty"`
}

// RetiredEncryptionKeys returns the decoded retired keys (#403), or nil when none.
// An invalid key is an error so a misconfiguration fails fast at boot.
func (c *Config) RetiredEncryptionKeys() ([][]byte, error) {
	var out [][]byte
	for _, s := range c.Storage.RetiredKeys {
		s = strings.TrimSpace(s)
		if s == "" {
			continue
		}
		key, err := base64.StdEncoding.DecodeString(s)
		if err != nil {
			return nil, fmt.Errorf("ENCRYPTION_KEYS_RETIRED must be base64: %w", err)
		}
		if len(key) != 32 {
			return nil, fmt.Errorf("each retired key must decode to 32 bytes, got %d", len(key))
		}
		out = append(out, key)
	}
	return out, nil
}

// ChunkEncryptionKey returns the decoded 32-byte encryption key, or nil when
// unset (encryption disabled). An invalid key (bad base64 or wrong length) is an
// error so a misconfigured key fails fast at boot rather than silently disabling
// encryption.
func (c *Config) ChunkEncryptionKey() ([]byte, error) {
	if c.Storage.EncryptionKey == "" {
		return nil, nil
	}
	key, err := base64.StdEncoding.DecodeString(strings.TrimSpace(c.Storage.EncryptionKey))
	if err != nil {
		return nil, fmt.Errorf("ENCRYPTION_KEY must be base64: %w", err)
	}
	if len(key) != 32 {
		return nil, fmt.Errorf("ENCRYPTION_KEY must decode to 32 bytes (AES-256), got %d", len(key))
	}
	return key, nil
}
