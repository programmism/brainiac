// Config-to-core wiring: extractor and retrieval options, the embedder check, healthcheck and the config path.

package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/programmism/brainiac/internal/config"
	"github.com/programmism/brainiac/internal/core"
	"github.com/programmism/brainiac/internal/plugins/anthropic"
	"github.com/programmism/brainiac/internal/plugins/ollama"
	"github.com/programmism/brainiac/internal/server"
)

// ollamaChecker returns a readiness probe for the embedder backend. It hits the
// Ollama tags endpoint; a failure is reported but never fatal (§11).
// extractorOptions builds the optional local-LLM extractor wiring from config.
// Off by default (chat-driven): returns no options so ingest is unchanged.
func extractorOptions(cfg *config.Config) []core.Option {
	switch {
	case cfg.ClaudeExtractionEnabled():
		ext := anthropic.NewExtractor(cfg.Extraction.APIKey, cfg.Extraction.Model, anthropic.WithRetries(cfg.Extraction.Retries))
		return []core.Option{core.WithExtractor(ext, cfg.Extraction.Review)}
	case cfg.LocalExtractionEnabled():
		ext := ollama.NewExtractor(cfg.ExtractorBaseURL(), cfg.Extraction.Model, ollama.WithExtractorRetries(cfg.Extraction.Retries))
		return []core.Option{core.WithExtractor(ext, cfg.Extraction.Review)}
	default:
		return nil
	}
}

// retrievalOption maps the config retrieval thresholds (#332) onto the core
// option; zero fields fall back to core's built-in defaults.
func retrievalOption(cfg *config.Config) core.Option {
	return core.WithRetrievalThresholds(core.RetrievalThresholds{
		MaxChunkDistance: cfg.Retrieval.MaxChunkDistance,
		ChunkDistanceGap: cfg.Retrieval.ChunkDistanceGap,
		MaxNodeDistance:  cfg.Retrieval.MaxNodeDistance,
		NodeDistanceGap:  cfg.Retrieval.NodeDistanceGap,

		RelatedEntities:    cfg.Retrieval.RelatedEntities,
		RelatedMaxDistance: cfg.Retrieval.RelatedEntitiesMaxDistance,
	})
}

func ollamaChecker(baseURL, model string) server.Checker {
	if baseURL == "" {
		return nil
	}
	return func(ctx context.Context) error {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, baseURL+"/api/tags", nil)
		if err != nil {
			return err
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			return err
		}
		defer func() { _ = resp.Body.Close() }()
		if resp.StatusCode != http.StatusOK {
			return fmt.Errorf("ollama status %d", resp.StatusCode)
		}
		// Ollama is up — is the required model actually pulled? Distinguish
		// "model-missing" from "unreachable" so a still-downloading model reads
		// clearly (#250).
		var tags struct {
			Models []struct {
				Name string `json:"name"`
			} `json:"models"`
		}
		if err := json.NewDecoder(resp.Body).Decode(&tags); err != nil {
			return nil // reachable; if we can't parse tags, don't claim model-missing
		}
		base := strings.SplitN(model, ":", 2)[0]
		for _, m := range tags.Models {
			if strings.SplitN(m.Name, ":", 2)[0] == base {
				return nil
			}
		}
		return server.ErrEmbedderModelMissing
	}
}

// runHealthcheck probes the local /healthz endpoint and maps the result to an
// exit code, for use as the container HEALTHCHECK command.
func runHealthcheck() int {
	addr := os.Getenv("HTTP_ADDR")
	if addr == "" {
		addr = ":8080"
	}
	host := addr
	if strings.HasPrefix(addr, ":") {
		host = "127.0.0.1" + addr
	}
	client := &http.Client{Timeout: 3 * time.Second}
	resp, err := client.Get("http://" + host + "/healthz") //nolint:noctx // short-lived probe
	if err != nil {
		fmt.Fprintln(os.Stderr, "healthcheck:", err)
		return 1
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return 1
	}
	return 0
}

func configPath() string {
	if p := os.Getenv("BRAINIAC_CONFIG"); p != "" {
		return p
	}
	return "config.yaml"
}
