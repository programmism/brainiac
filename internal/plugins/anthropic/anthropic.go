// Package anthropic implements the plugins.Extractor seam against the Claude
// Messages API (#235): it turns a text chunk into knowledge-graph nodes/edges by
// prompting Claude with a JSON-schema structured output. It is the strong
// server-side extractor for bulk ingest — higher quality than the local-LLM path
// (internal/plugins/ollama) — for a deployment that has an ANTHROPIC_API_KEY and
// wants automated extraction without a human in the loop for every chunk.
//
// Kept to raw HTTP (no SDK dependency) in keeping with the project's
// minimal-dependency stance (SYSTEM.md §3), mirroring the hand-rolled Ollama
// client. Batch API cost optimization and cross-document entity resolution are
// tracked as follow-ups.
package anthropic

import (
	"context"
	"net/http"
	"strings"
	"time"

	"github.com/programmism/brainiac/internal/plugins"
)

const (
	defaultBaseURL = "https://api.anthropic.com"
	apiVersion     = "2023-06-01"
	// DefaultModel is the extraction model when none is configured. Opus is the
	// most capable tier; an operator may point Extraction.Model at a cheaper model
	// (e.g. claude-haiku-4-5) for bulk cost.
	DefaultModel = "claude-opus-4-8"
	// DefaultRetries bounds transient-failure attempts per chunk.
	DefaultRetries = 3
	maxTokens      = 4096
)

// Extractor turns a text chunk into graph nodes/edges by prompting the Claude
// Messages API with a JSON-schema structured output.
type Extractor struct {
	apiKey       string
	baseURL      string
	model        string
	client       *http.Client
	retries      int
	batchPollIvl time.Duration // how often BatchExtract polls the batch status (#326)
}

// Option customizes an Extractor.
type Option func(*Extractor)

// WithHTTPClient overrides the default HTTP client (useful in tests).
func WithHTTPClient(c *http.Client) Option { return func(e *Extractor) { e.client = c } }

// WithBaseURL overrides the API base URL (used in tests).
func WithBaseURL(u string) Option {
	return func(e *Extractor) { e.baseURL = strings.TrimRight(u, "/") }
}

// WithBatchPollInterval overrides how often BatchExtract polls the batch status
// (#326) — used in tests to poll fast.
func WithBatchPollInterval(d time.Duration) Option {
	return func(e *Extractor) {
		if d > 0 {
			e.batchPollIvl = d
		}
	}
}

// WithRetries sets how many attempts Extract makes on transient failures (<=0
// keeps the default).
func WithRetries(n int) Option {
	return func(e *Extractor) {
		if n > 0 {
			e.retries = n
		}
	}
}

// NewExtractor builds a Claude-backed Extractor. An empty model uses DefaultModel.
func NewExtractor(apiKey, model string, opts ...Option) *Extractor {
	if model == "" {
		model = DefaultModel
	}
	e := &Extractor{
		apiKey:       apiKey,
		baseURL:      defaultBaseURL,
		model:        model,
		client:       &http.Client{Timeout: 2 * time.Minute},
		retries:      DefaultRetries,
		batchPollIvl: 10 * time.Second,
	}
	for _, o := range opts {
		o(e)
	}
	return e
}

var _ plugins.Extractor = (*Extractor)(nil)

// Extract prompts Claude and returns the structured Extraction. A persistent
// failure is returned so ingest can count the chunk as failed extraction and keep
// going (the chunk itself is still stored) — graceful degradation (§11).
func (e *Extractor) Extract(ctx context.Context, chunk string) (plugins.Extraction, error) {
	var ext plugins.Extraction
	err := e.withRetries(ctx, func() error {
		v, err := e.extractOnce(ctx, chunk)
		if err != nil {
			return err
		}
		ext = v
		return nil
	})
	return ext, err
}

func (e *Extractor) withRetries(ctx context.Context, fn func() error) error {
	attempts := e.retries
	if attempts < 1 {
		attempts = 1
	}
	backoff := 500 * time.Millisecond
	var lastErr error
	for attempt := 0; attempt < attempts; attempt++ {
		if attempt > 0 {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(backoff):
			}
			backoff *= 2
		}
		if err := fn(); err != nil {
			lastErr = err
			continue
		}
		return nil
	}
	return lastErr
}
