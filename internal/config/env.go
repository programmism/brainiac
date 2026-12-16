// Environment overrides for the core settings: storage, embedding, HTTP, WebUI, logging and extraction.

package config

import (
	"os"
	"strconv"
)

// applyEnvOverrides layers secrets/deployment values from the environment on
// top of the file. Environment always wins.
func (c *Config) applyEnvOverrides() {
	if v := os.Getenv("DATABASE_URL"); v != "" {
		c.Storage.DSN = v
	}
	if v := os.Getenv("OLLAMA_URL"); v != "" {
		c.Embedding.BaseURL = v
	}
	if v := os.Getenv("HTTP_ADDR"); v != "" {
		c.HTTP.Addr = v
	}
	if v := os.Getenv("AUTH_TOKEN"); v != "" {
		c.HTTP.AuthToken = v
	}
	if v := os.Getenv("MCP_HTTP"); v != "" {
		c.HTTP.MCP = v == "true" || v == "1"
	}
	if v := os.Getenv("HTTP_RATE_LIMIT_RPS"); v != "" {
		if f, err := strconv.ParseFloat(v, 64); err == nil {
			c.HTTP.RateLimitRPS = f
		}
	}
	if v := os.Getenv("HTTP_RATE_LIMIT_BURST"); v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			c.HTTP.RateLimitBurst = n
		}
	}
	if v := os.Getenv("EMBED_MAX_CONCURRENCY"); v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			c.Embedding.MaxConcurrency = n
		}
	}
	// WEBUI_MODE ("read-only"|"interactive") — the only way to enable WebUI write
	// actions in the shipped image, which carries no config.yaml. Writes also need
	// AUTH_TOKEN (secure by default).
	if v := os.Getenv("WEBUI_MODE"); v != "" {
		c.Clients.WebUI = v
	}
	if v := os.Getenv("INGEST_INTERVAL"); v != "" {
		c.Ingest.Interval = v
	}
	if v := os.Getenv("SYNC_INTERVAL"); v != "" {
		c.Ingest.SyncInterval = v
	}
	if v := os.Getenv("CURATE_INTERVAL"); v != "" {
		c.Curate.Interval = v
	}
	if v := os.Getenv("INGEST_PRUNE_DELETED"); v != "" {
		c.Ingest.PruneDeleted = v == "true" || v == "1"
	}
	if v := os.Getenv("WATCH_MARKDOWN"); v != "" {
		c.Ingest.WatchMarkdown = v == "true" || v == "1"
	}
	if v := os.Getenv("ENCRYPTION_KEY"); v != "" {
		c.Storage.EncryptionKey = v
	}
	if v := os.Getenv("ENCRYPTION_KEYS_RETIRED"); v != "" {
		c.Storage.RetiredKeys = splitCSV(v)
	}
	if v := os.Getenv("LOG_FORMAT"); v != "" {
		c.Logging.Format = v
	}
	if v := os.Getenv("LOG_LEVEL"); v != "" {
		c.Logging.Level = v
	}
	setFloatEnv("RETRIEVAL_MAX_CHUNK_DISTANCE", &c.Retrieval.MaxChunkDistance)
	setFloatEnv("RETRIEVAL_CHUNK_DISTANCE_GAP", &c.Retrieval.ChunkDistanceGap)
	setFloatEnv("RETRIEVAL_MAX_NODE_DISTANCE", &c.Retrieval.MaxNodeDistance)
	setFloatEnv("RETRIEVAL_NODE_DISTANCE_GAP", &c.Retrieval.NodeDistanceGap)
	setBoolEnv("RETRIEVAL_RELATED_ENTITIES", &c.Retrieval.RelatedEntities)
	setFloatEnv("RETRIEVAL_RELATED_ENTITIES_MAX_DISTANCE", &c.Retrieval.RelatedEntitiesMaxDistance)
	setIntEnv("HNSW_M", &c.Index.HNSWM)
	setIntEnv("HNSW_EF_CONSTRUCTION", &c.Index.HNSWEfConstruction)
	if v := os.Getenv("TIERING_MAX_HOT_AGE"); v != "" {
		c.Tiering.MaxHotAge = v
	}
	if v := os.Getenv("RETENTION_MAX_AGE"); v != "" {
		c.Retention.MaxAge = v
	}
	if v := os.Getenv("OCR_ENABLED"); v != "" {
		c.OCR.Enabled = v == "true" || v == "1"
	}
	if v := os.Getenv("OCR_COMMAND"); v != "" {
		c.OCR.Command = v
	}
	// Local-LLM extractor (opt-in). EXTRACTOR=local-llm turns it on; the model is
	// required in that case, the URL defaults to the embedding Ollama.
	if v := os.Getenv("EXTRACTOR"); v != "" {
		c.Extraction.Default = v
	}
	if v := os.Getenv("EXTRACTION_MODEL"); v != "" {
		c.Extraction.Model = v
	}
	if v := os.Getenv("EXTRACTION_URL"); v != "" {
		c.Extraction.BaseURL = v
	}
	if v := os.Getenv("EXTRACTION_BATCH"); v == "true" || v == "1" {
		c.Extraction.Batch = true
	}
	if v := os.Getenv("EXTRACTION_REVIEW"); v != "" {
		if b, err := strconv.ParseBool(v); err == nil {
			c.Extraction.Review = b
		}
	}
	if v := os.Getenv("ANTHROPIC_API_KEY"); v != "" {
		c.Extraction.APIKey = v
	}
	c.applySourceEnv()
}
