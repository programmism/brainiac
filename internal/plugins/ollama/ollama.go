// Package ollama implements the plugins.Embedder seam against a local Ollama
// server (SYSTEM.md §3, §7.4). It is the v1 embedder; the platform is not bound
// to Ollama — any Embedder variant can replace it via config.
package ollama

import (
	"context"
	"net/http"
	"strings"
	"time"
)

// DefaultRetries is the number of embed attempts before giving up.
const DefaultRetries = 3

// DefaultBatchSize is how many chunks EmbedBatch sends per /api/embed request.
// Kept modest so a small (e.g. 4 GB) prototype box running Ollama isn't swamped
// by a huge single request; still turns thousands of round-trips into dozens.
const DefaultBatchSize = 32

// Embedder produces embeddings via Ollama's embeddings endpoints: single via
// /api/embeddings, batched via /api/embed (#140).
type Embedder struct {
	baseURL   string
	model     string
	dims      int
	client    *http.Client
	retries   int
	batchSize int
	// queryPrefix/docPrefix are task-instruction prefixes for asymmetric-retrieval
	// models (nomic-embed-text). Empty for symmetric models. Documents (Embed,
	// EmbedBatch) get docPrefix; queries (EmbedQuery) get queryPrefix (#210).
	queryPrefix string
	docPrefix   string
	// sem, when non-nil, caps concurrent embed round-trips to Ollama (#270). A
	// buffered channel used as a counting semaphore; nil = unlimited.
	sem chan struct{}
}

// Option customizes an Embedder.
type Option func(*Embedder)

// WithHTTPClient overrides the default HTTP client (useful in tests).
func WithHTTPClient(c *http.Client) Option {
	return func(e *Embedder) { e.client = c }
}

// WithRetries sets how many attempts Embed makes on transient failures.
func WithRetries(n int) Option {
	return func(e *Embedder) { e.retries = n }
}

// WithBatchSize sets how many chunks EmbedBatch sends per request (<=0 keeps the
// default). Lets a deployment tune throughput against its Ollama box's memory.
func WithBatchSize(n int) Option {
	return func(e *Embedder) {
		if n > 0 {
			e.batchSize = n
		}
	}
}

// WithMaxConcurrency caps concurrent embed round-trips to Ollama (#270); n <= 0
// leaves it unlimited. Bounds the load a bulk ingest plus many concurrent
// searches can put on one Ollama box.
func WithMaxConcurrency(n int) Option {
	return func(e *Embedder) {
		if n > 0 {
			e.sem = make(chan struct{}, n)
		}
	}
}

// acquire blocks until a concurrency slot is free or ctx is done; the returned
// release returns the slot. Both are no-ops when no cap is configured.
func (e *Embedder) acquire(ctx context.Context) (release func(), err error) {
	if e.sem == nil {
		return func() {}, nil
	}
	select {
	case e.sem <- struct{}{}:
		return func() { <-e.sem }, nil
	case <-ctx.Done():
		return func() {}, ctx.Err()
	}
}

// New builds an Ollama embedder for the given base URL, model, and dimension.
func New(baseURL, model string, dims int, opts ...Option) *Embedder {
	e := &Embedder{
		baseURL:   strings.TrimRight(baseURL, "/"),
		model:     model,
		dims:      dims,
		client:    &http.Client{Timeout: 30 * time.Second},
		retries:   DefaultRetries,
		batchSize: DefaultBatchSize,
	}
	// nomic-embed-text is trained for asymmetric retrieval and REQUIRES these task
	// prefixes; default them by model name so the common deploy is correct out of
	// the box. Options can override (e.g. WithTaskPrefixes("","") to disable).
	if strings.Contains(model, "nomic-embed") {
		e.queryPrefix = "search_query: "
		e.docPrefix = "search_document: "
	}
	for _, o := range opts {
		o(e)
	}
	return e
}

// WithTaskPrefixes sets the query/document task-instruction prefixes explicitly
// (pass "","" to disable for a symmetric model).
func WithTaskPrefixes(query, doc string) Option {
	return func(e *Embedder) { e.queryPrefix, e.docPrefix = query, doc }
}

// Dims returns the embedding dimensionality.
func (e *Embedder) Dims() int { return e.dims }

type embedRequest struct {
	Model  string `json:"model"`
	Prompt string `json:"prompt"`
}

type embedResponse struct {
	Embedding []float64 `json:"embedding"`
}

type embedBatchRequest struct {
	Model string   `json:"model"`
	Input []string `json:"input"`
}

type embedBatchResponse struct {
	Embeddings [][]float64 `json:"embeddings"`
}
