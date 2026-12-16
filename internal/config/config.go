// Package config loads Brainiac's single YAML configuration file and applies
// environment overrides for secrets. All domain specificity lives here so the
// core and plugins stay general (SYSTEM.md §3, PRD §19).
package config

import (
	"errors"
	"fmt"
	"io/fs"
	"os"

	"gopkg.in/yaml.v3"
)

// Config is the whole configuration tree. Same engine, different domain =
// different YAML.
type Config struct {
	HTTP          HTTPConfig          `yaml:"http"`
	Storage       StorageConfig       `yaml:"storage"`
	Embedding     EmbeddingConfig     `yaml:"embedding"`
	Extraction    ExtractionConfig    `yaml:"extraction"`
	Consolidation ConsolidationConfig `yaml:"consolidation"`
	Sources       []SourceConfig      `yaml:"sources"`
	Clients       ClientsConfig       `yaml:"clients"`
	Ingest        IngestConfig        `yaml:"ingest"`
	Logging       LoggingConfig       `yaml:"logging"`
	Retrieval     RetrievalConfig     `yaml:"retrieval"`
	Index         IndexConfig         `yaml:"index"`
	Tiering       TieringConfig       `yaml:"tiering"`
	Curate        CurateConfig        `yaml:"curate,omitempty"`
	Retention     RetentionConfig     `yaml:"retention"`
	OCR           OCRConfig           `yaml:"ocr"`
	// Principals is the opt-in Layer 2 hard-isolation roster (#120). Empty =
	// Layer 1 (open reads, single AUTH_TOKEN gates writes) — unchanged. When set,
	// every /api call requires a principal's bearer token, reads are walled to its
	// namespaces, and writes are pinned to its single target.
	Principals []PrincipalConfig `yaml:"principals,omitempty"`
}

// Default returns the built-in defaults. A missing config file is fine — these
// plus environment overrides are enough to boot the prototype.
func Default() *Config {
	c := &Config{}
	c.HTTP.Addr = ":8080"
	c.Embedding.Provider = "ollama"
	c.Embedding.BaseURL = "http://localhost:11434"
	c.Embedding.Model = "nomic-embed-text"
	c.Embedding.Dims = 768
	c.Extraction.Default = "chat-driven"
	c.Extraction.Review = true // gate local-LLM output on human approval by default
	c.Consolidation.Schedule = "weekly"
	c.Consolidation.Merge = "human-approved"
	c.Clients.MCP = true
	c.Clients.WebUI = "read-only"
	c.Clients.CLI = true
	c.Logging.Format = "json"
	c.Logging.Level = "info"
	c.Index.HNSWM = 16              // pgvector default
	c.Index.HNSWEfConstruction = 64 // pgvector default
	return c
}

// Load reads config from path (if it exists), layers environment overrides on
// top, and validates the result. A non-existent path is not an error — it
// falls back to Default() + env.
func Load(path string) (*Config, error) {
	cfg := Default()

	data, err := os.ReadFile(path) //nolint:gosec // path is operator-controlled
	switch {
	case err == nil:
		if uerr := yaml.Unmarshal(data, cfg); uerr != nil {
			return nil, fmt.Errorf("parse %s: %w", path, uerr)
		}
	case errors.Is(err, fs.ErrNotExist):
		// no file — defaults + env only
	default:
		return nil, fmt.Errorf("read %s: %w", path, err)
	}

	cfg.applyEnvOverrides()

	if verr := cfg.Validate(); verr != nil {
		return nil, verr
	}
	return cfg, nil
}
