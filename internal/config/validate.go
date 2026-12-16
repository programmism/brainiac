// Validation of a loaded configuration, and the derived values that depend on it.

package config

import (
	"encoding/hex"
	"errors"
	"fmt"
	"math"
	"net/url"
	"strings"
	"time"

	"github.com/programmism/brainiac/internal/model"
)

// Validate checks the invariants the app depends on to boot.
func (c *Config) Validate() error {
	if c.Storage.DSN == "" {
		return errors.New("storage.dsn is empty (set it in config.yaml or via DATABASE_URL)")
	}
	if c.HTTP.Addr == "" {
		return errors.New("http.addr is empty")
	}
	if c.Embedding.Dims != model.SchemaEmbeddingDims {
		return fmt.Errorf("embedding.dims must be %d to match the schema, got %d", model.SchemaEmbeddingDims, c.Embedding.Dims)
	}
	if c.Embedding.Provider == "" || c.Embedding.Model == "" || c.Embedding.BaseURL == "" {
		return errors.New("embedding.provider, embedding.model and embedding.base_url must all be set")
	}
	if c.LocalExtractionEnabled() && c.Extraction.Model == "" {
		return errors.New("extraction.model must be set when extraction.default is 'local-llm' (set it or EXTRACTION_MODEL)")
	}
	if c.ClaudeExtractionEnabled() && c.Extraction.APIKey == "" {
		return errors.New("extraction.api_key must be set when extraction.default is 'claude' (set it or ANTHROPIC_API_KEY)")
	}
	if c.HTTP.RateLimitRPS < 0 {
		return fmt.Errorf("http.rate_limit_rps must be >= 0, got %g", c.HTTP.RateLimitRPS)
	}
	if c.HTTP.RateLimitBurst < 0 {
		return fmt.Errorf("http.rate_limit_burst must be >= 0, got %d", c.HTTP.RateLimitBurst)
	}
	if c.Embedding.MaxConcurrency < 0 {
		return fmt.Errorf("embedding.max_concurrency must be >= 0, got %d", c.Embedding.MaxConcurrency)
	}
	if f := strings.ToLower(strings.TrimSpace(c.Logging.Format)); f != "" && f != "json" && f != "text" {
		return fmt.Errorf("logging.format must be 'json' or 'text', got %q", c.Logging.Format)
	}
	// Retrieval thresholds (#332): cosine distance runs 0..2; a gap is >= 0. Zero
	// means "use the built-in default", so only reject out-of-range non-zero values.
	for _, d := range []struct {
		name string
		val  float64
	}{
		{"retrieval.max_chunk_distance", c.Retrieval.MaxChunkDistance},
		{"retrieval.max_node_distance", c.Retrieval.MaxNodeDistance},
		{"retrieval.related_entities_max_distance", c.Retrieval.RelatedEntitiesMaxDistance},
	} {
		if d.val < 0 || d.val > 2 {
			return fmt.Errorf("%s must be within [0, 2] (cosine distance), got %g", d.name, d.val)
		}
	}
	if c.Retrieval.ChunkDistanceGap < 0 {
		return fmt.Errorf("retrieval.chunk_distance_gap must be >= 0, got %g", c.Retrieval.ChunkDistanceGap)
	}
	if c.Retrieval.NodeDistanceGap < 0 {
		return fmt.Errorf("retrieval.node_distance_gap must be >= 0, got %g", c.Retrieval.NodeDistanceGap)
	}
	// HNSW build params (#233) — pgvector's valid ranges.
	if c.Index.HNSWM < 2 || c.Index.HNSWM > 100 {
		return fmt.Errorf("index.hnsw_m must be within [2, 100], got %d", c.Index.HNSWM)
	}
	if c.Index.HNSWEfConstruction < 4 || c.Index.HNSWEfConstruction > 1000 {
		return fmt.Errorf("index.hnsw_ef_construction must be within [4, 1000], got %d", c.Index.HNSWEfConstruction)
	}
	if c.Index.HNSWEfConstruction < 2*c.Index.HNSWM {
		return fmt.Errorf("index.hnsw_ef_construction (%d) must be >= 2*hnsw_m (%d)", c.Index.HNSWEfConstruction, 2*c.Index.HNSWM)
	}
	// Per-source trust (#361): if set, must be trusted or untrusted.
	for _, s := range c.Sources {
		if t := strings.ToLower(strings.TrimSpace(s.Trust)); t != "" && t != "trusted" && t != "untrusted" {
			return fmt.Errorf("sources[%q].trust must be 'trusted' or 'untrusted', got %q", s.Type, s.Trust)
		}
	}
	// Tiering (#231): if set, max_hot_age must be a positive Go duration.
	if c.Tiering.MaxHotAge != "" {
		d, err := time.ParseDuration(c.Tiering.MaxHotAge)
		if err != nil || d <= 0 {
			return fmt.Errorf("tiering.max_hot_age must be a positive duration (e.g. \"4320h\"), got %q", c.Tiering.MaxHotAge)
		}
	}
	// OCR (#356): if enabled, a command is required (else it silently does nothing).
	if c.OCR.Enabled && c.OCR.Command == "" {
		return errors.New("ocr.command must be set when ocr.enabled is true (e.g. \"tesseract\")")
	}
	// MCP-over-HTTP (#440): fail closed. It exposes write tools, so it requires a
	// bearer token; and v1 serves a single Layer-1 surface, so it must not be
	// enabled alongside hard-isolation principals (that would bypass per-request
	// isolation — a per-connection-principal HTTP path is a follow-up).
	if c.HTTP.MCP {
		if c.HTTP.AuthToken == "" {
			return errors.New("http.mcp (MCP_HTTP) requires AUTH_TOKEN — the HTTP MCP endpoint exposes write tools")
		}
		if c.PrincipalsEnabled() {
			return errors.New("http.mcp (MCP_HTTP) is Layer-1 only in v1 and cannot be combined with configured principals (#440)")
		}
	}
	// Retention (#363): if set, max_age must be a positive Go duration.
	if c.Retention.MaxAge != "" {
		d, err := time.ParseDuration(c.Retention.MaxAge)
		if err != nil || d <= 0 {
			return fmt.Errorf("retention.max_age must be a positive duration (e.g. \"8760h\"), got %q", c.Retention.MaxAge)
		}
	}
	switch strings.ToLower(strings.TrimSpace(c.Logging.Level)) {
	case "", "debug", "info", "warn", "warning", "error":
	default:
		return fmt.Errorf("logging.level must be one of debug|info|warn|error, got %q", c.Logging.Level)
	}
	if err := c.validatePrincipals(); err != nil {
		return err
	}
	return nil
}

// RateLimitEnabled reports whether per-client /api rate limiting is configured.
func (c *Config) RateLimitEnabled() bool { return c.HTTP.RateLimitRPS > 0 }

// EffectiveRateLimitBurst returns the token-bucket depth to use: the configured
// burst, or a sensible default of ceil(rps) (at least 1) when unset. Meaningful
// only when RateLimitEnabled.
func (c *Config) EffectiveRateLimitBurst() int {
	if c.HTTP.RateLimitBurst > 0 {
		return c.HTTP.RateLimitBurst
	}
	b := int(math.Ceil(c.HTTP.RateLimitRPS))
	if b < 1 {
		b = 1
	}
	return b
}

// MinTokenLen is the minimum length for a plaintext principal bearer token — a
// weak token is easy to guess and slow to fully retire, so require entropy up
// front. 32 hex chars = 128 bits (#269). Does not apply to token_sha256, whose
// pre-image entropy the operator owns.
const MinTokenLen = 32

// validatePrincipals enforces the Layer 2 roster invariants: every principal
// needs a unique name, a single write target, and a resolved bearer token
// (unique across principals), so a misconfigured token can never silently widen
// or collide access (#120).
func (c *Config) validatePrincipals() error {
	names := map[string]bool{}
	hashes := map[string]bool{}
	for _, p := range c.Principals {
		if p.Name == "" {
			return errors.New("each principal needs a name")
		}
		if names[p.Name] {
			return fmt.Errorf("duplicate principal name %q", p.Name)
		}
		names[p.Name] = true
		if p.Write == "" {
			return fmt.Errorf("principal %q needs a write namespace", p.Name)
		}
		if p.Token == "" && p.TokenSHA256 == "" {
			return fmt.Errorf("principal %q has no token (set PRINCIPAL_TOKEN_%s, or token_sha256 for hash-at-rest)", p.Name, envKey(p.Name))
		}
		if p.Token != "" && p.TokenSHA256 != "" {
			return fmt.Errorf("principal %q sets both token and token_sha256 — use exactly one", p.Name)
		}
		if p.Token != "" && len(p.Token) < MinTokenLen {
			return fmt.Errorf("principal %q token is too short (%d chars, need >= %d) — generate one with `brainiac token gen`", p.Name, len(p.Token), MinTokenLen)
		}
		sum, ok := p.resolvedTokenHash()
		if !ok {
			return fmt.Errorf("principal %q token_sha256 must be 64 hex chars (SHA-256) — produce one with `brainiac token hash`", p.Name)
		}
		if _, err := p.expiresAt(); err != nil {
			return fmt.Errorf("principal %q has invalid expires %q (want RFC3339, e.g. 2026-12-31T00:00:00Z): %w", p.Name, p.Expires, err)
		}
		h := hex.EncodeToString(sum[:])
		if hashes[h] {
			return fmt.Errorf("principal %q reuses another principal's token", p.Name)
		}
		hashes[h] = true
	}
	return nil
}

// envKey maps a principal name to its env-var suffix: uppercased, every
// non-alphanumeric run collapsed to a single '_'.
func envKey(name string) string {
	var b []byte
	prevUnderscore := false
	for i := 0; i < len(name); i++ {
		ch := name[i]
		switch {
		case ch >= 'a' && ch <= 'z':
			b = append(b, ch-32)
			prevUnderscore = false
		case (ch >= 'A' && ch <= 'Z') || (ch >= '0' && ch <= '9'):
			b = append(b, ch)
			prevUnderscore = false
		case !prevUnderscore:
			b = append(b, '_')
			prevUnderscore = true
		}
	}
	return string(b)
}

// RedactedDSN masks the password in a DSN for safe logging.
func RedactedDSN(dsn string) string {
	u, err := url.Parse(dsn)
	if err != nil || u.User == nil {
		return dsn
	}
	if _, hasPw := u.User.Password(); hasPw {
		u.User = url.UserPassword(u.User.Username(), "****")
	}
	return u.String()
}
