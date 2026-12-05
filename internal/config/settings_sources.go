// Configuration for embedding, extraction, consolidation, sources and clients.

package config

// EmbeddingConfig selects the embedder plugin and its model.
type EmbeddingConfig struct {
	Provider string `yaml:"provider"`
	BaseURL  string `yaml:"base_url"`
	Model    string `yaml:"model"`
	Dims     int    `yaml:"dims"`
	// BatchSize is how many chunks bulk ingest sends per embed request (#140).
	// 0 = the embedder's default. Tune against the Ollama box's memory.
	BatchSize int `yaml:"batch_size"`
	// MaxConcurrency caps in-flight embed round-trips to Ollama (#270); 0 =
	// unlimited. A bulk ingest and many concurrent /api/search calls otherwise pile
	// onto one Ollama box; this bounds the load independent of request rate.
	MaxConcurrency int `yaml:"max_concurrency,omitempty"`
}

// ExtractionConfig selects how text becomes nodes/edges. The default
// "chat-driven" bypasses any server-side extractor (Claude supplies structure
// via remember/link). Setting Default to "local-llm" turns on the optional
// Ollama extractor during ingest — for a box beefy enough to run a chat model —
// while a weak box keeps the free chat-driven path (SYSTEM.md §7).
type ExtractionConfig struct {
	Default string `yaml:"default"`
	// BaseURL is the Ollama endpoint for the extraction model; empty falls back
	// to the embedding base_url (they usually share one Ollama).
	BaseURL string `yaml:"base_url"`
	// Model is the chat model used for local extraction (e.g. "llama3.1").
	// Required when Default == "local-llm".
	Model string `yaml:"model"`
	// Retries bounds transient-failure attempts per chunk (<=0 uses the default).
	Retries int `yaml:"retries"`
	// Review routes extracted nodes/edges to the review queue (status 'proposed')
	// instead of writing them live. Default true — a local model is weaker than
	// Claude, so its output is gated by human approval unless explicitly trusted.
	Review bool `yaml:"review"`
	// APIKey authenticates the Claude Messages API extractor (default "claude",
	// #235). Secret — prefer ANTHROPIC_API_KEY in the environment.
	APIKey string `yaml:"api_key,omitempty"`
	// Batch enables the async Message Batches extraction path (#420): ingest
	// submits chunks as a batch (~50% cheaper) and `kb poll-batches` applies the
	// results later, instead of extracting synchronously per chunk. Only with the
	// Claude extractor. Off by default. Set via EXTRACTION_BATCH.
	Batch bool `yaml:"batch,omitempty"`
}

// LocalExtractionEnabled reports whether the optional local-LLM extractor is
// turned on.
func (c *Config) LocalExtractionEnabled() bool {
	return c.Extraction.Default == "local-llm"
}

// ClaudeExtractionEnabled reports whether the server-side Claude extractor is the
// configured extraction path (#235).
func (c *Config) ClaudeExtractionEnabled() bool {
	return c.Extraction.Default == "claude"
}

// ExtractorBaseURL is the Ollama endpoint for extraction: the explicit
// extraction base_url, or the embedding one when unset (they usually share one
// Ollama).
func (c *Config) ExtractorBaseURL() string {
	if c.Extraction.BaseURL != "" {
		return c.Extraction.BaseURL
	}
	return c.Embedding.BaseURL
}

// ConsolidationConfig configures the librarian pass.
type ConsolidationConfig struct {
	Schedule string `yaml:"schedule"`
	Merge    string `yaml:"merge"`
}

// SourceConfig declares one connector and its selection strategy. Token is a
// secret — prefer setting it via the environment (e.g. NOTION_TOKEN).
type SourceConfig struct {
	Type      string   `yaml:"type"`
	Selection string   `yaml:"selection"`
	Token     string   `yaml:"token,omitempty"`
	Path      string   `yaml:"path,omitempty"`  // for file-based connectors (markdown)
	Repos     []string `yaml:"repos,omitempty"` // "owner/repo" list for the github connector (#238)
	Files     []string `yaml:"files,omitempty"` // opt-in path globs for repo file ingestion (github, #354)
	// Discussions opts into ingesting a github repo's Discussions via GraphQL
	// (#381). Off by default (issues/PRs only).
	Discussions bool `yaml:"discussions,omitempty"`
	// ChunkPreset picks this source's chunking strategy (#401): "prose" (larger
	// chunks) or "code" (tighter). Empty = the default tuning.
	ChunkPreset string `yaml:"chunk_preset,omitempty"`
	// Query narrows what a connector imports (currently gmail — Gmail search
	// syntax, #245). Empty = the whole source. Set via GMAIL_QUERY.
	Query string `yaml:"query,omitempty"`
	// BaseURL and Email configure the Atlassian connectors (jira, confluence, #343):
	// the site base URL and the account email for Basic email:token auth.
	BaseURL string `yaml:"base_url,omitempty"`
	Email   string `yaml:"email,omitempty"`
	// Trust marks this source's ingested content trusted (#361): "trusted" or
	// "untrusted". Empty defaults to untrusted (fail-closed, #273) — set it to
	// "trusted" only for a source you vouch for, which then skips the forced
	// extraction review and isn't flagged untrusted in recall.
	Trust string `yaml:"trust,omitempty"`
}

// ConnectorSources returns the distinct configured source types (#415), in a
// stable order — the work list for `kb sync`. markdown auto-import runs in-process,
// so only explicitly-configured connector sources appear here.
func (c *Config) ConnectorSources() []string {
	seen := map[string]bool{}
	var out []string
	for _, s := range c.Sources {
		if s.Type == "" || seen[s.Type] {
			continue
		}
		seen[s.Type] = true
		out = append(out, s.Type)
	}
	return out
}

// SourceChunkPreset returns the configured chunking-strategy preset for a source
// type (#401), or "" (the default tuning) when none is set.
func (c *Config) SourceChunkPreset(typ string) string {
	if sc := c.Source(typ); sc != nil {
		return sc.ChunkPreset
	}
	return ""
}

// SourceTrust returns the configured trust level for a source type ("" when no
// such source or it's unset, which the core treats as untrusted).
func (c *Config) SourceTrust(typ string) string {
	if sc := c.Source(typ); sc != nil && sc.Trust != "" {
		return sc.Trust
	}
	// Local files (markdown, ./data/docs) are placed by the operator, so they are
	// trusted by default — this keeps the single-user local auto-extraction path
	// working with zero extra config. Remote connector firehoses stay untrusted by
	// default (fail-closed); "" lets the core apply that default. An explicit
	// sources[].trust / <TYPE>_TRUST always wins (#361, #367).
	if typ == "markdown" {
		return TrustTrusted
	}
	return ""
}

// TrustTrusted mirrors model.TrustTrusted so config need not import core/model just
// for the default; kept in sync by the trust check in Validate.
const TrustTrusted = "trusted"

// Source returns the first configured source of the given type, or nil.
func (c *Config) Source(typ string) *SourceConfig {
	for i := range c.Sources {
		if c.Sources[i].Type == typ {
			return &c.Sources[i]
		}
	}
	return nil
}

// ClientsConfig toggles the surfaces.
type ClientsConfig struct {
	MCP   bool   `yaml:"mcp"`
	WebUI string `yaml:"webui"`
	CLI   bool   `yaml:"cli"`
}
