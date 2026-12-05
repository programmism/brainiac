// Package notion implements the plugins.SourceConnector seam against the Notion
// API (ADR 0002). It enumerates pages, flattens their block text, and reports
// changes via last_edited_time for actualization.
package notion

import (
	"context"
	"iter"
	"net/http"
	"strings"
	"time"

	"github.com/programmism/brainiac/internal/plugins"
)

// notionVersion pins a known-good API version (sent as the Notion-Version header).
const notionVersion = "2022-06-28"

const defaultBaseURL = "https://api.notion.com"

// maxBlockDepth bounds recursion into nested child blocks.
const maxBlockDepth = 3

// Connector reads pages from a Notion workspace the integration can access.
// If pages is non-empty, only those specific pages are fetched (by id).
type Connector struct {
	token   string
	baseURL string
	client  *http.Client
	pages   []string
}

// Option customizes a Connector.
type Option func(*Connector)

// WithBaseURL overrides the API base URL (used in tests).
func WithBaseURL(u string) Option {
	return func(c *Connector) { c.baseURL = strings.TrimRight(u, "/") }
}

// WithHTTPClient overrides the HTTP client.
func WithHTTPClient(h *http.Client) Option { return func(c *Connector) { c.client = h } }

// New builds a Notion connector for the given integration token.
func New(token string, opts ...Option) *Connector {
	c := &Connector{token: token, baseURL: defaultBaseURL, client: &http.Client{Timeout: 30 * time.Second}}
	for _, o := range opts {
		o(c)
	}
	return c
}

// NewForPages builds a connector that fetches only the given pages (by id or
// URL), for targeted imports (e.g. "import this Notion link").
func NewForPages(token string, pages []string, opts ...Option) *Connector {
	c := New(token, opts...)
	for _, p := range pages {
		c.pages = append(c.pages, ParsePageID(p))
	}
	return c
}

var _ plugins.SourceConnector = (*Connector)(nil)

// ParsePageID extracts the 32-hex Notion page id from a page URL (or returns the
// input if it already looks like an id).
func ParsePageID(s string) string {
	if i := strings.IndexAny(s, "?#"); i >= 0 {
		s = s[:i]
	}
	if i := strings.LastIndex(s, "/"); i >= 0 {
		s = s[i+1:]
	}
	compact := strings.ReplaceAll(s, "-", "")
	if len(compact) >= 32 {
		if tail := compact[len(compact)-32:]; isHex(tail) {
			return tail
		}
	}
	return s
}

func isHex(s string) bool {
	for _, r := range s {
		switch {
		case r >= '0' && r <= '9', r >= 'a' && r <= 'f', r >= 'A' && r <= 'F':
		default:
			return false
		}
	}
	return true
}

// Fetch yields pages as RawDocs (title + block text) with the page URL as
// provenance — either the specific pages set via NewForPages, or every page the
// integration can read.
func (c *Connector) Fetch(ctx context.Context) iter.Seq2[plugins.RawDoc, error] {
	if len(c.pages) > 0 {
		return c.fetchPages(ctx)
	}
	return func(yield func(plugins.RawDoc, error) bool) {
		var cursor string
		for {
			page, err := c.searchPages(ctx, cursor)
			if err != nil {
				yield(plugins.RawDoc{}, err)
				return
			}
			for _, p := range page.Results {
				doc, err := c.pageToDoc(ctx, p)
				if err != nil {
					if !yield(plugins.RawDoc{}, err) {
						return
					}
					continue
				}
				if !yield(doc, nil) {
					return
				}
			}
			if !page.HasMore || page.NextCursor == nil {
				return
			}
			cursor = *page.NextCursor
		}
	}
}

// Watch yields a change for every page, letting the ingest content-hash step
// skip unchanged chunks. (A persisted cursor for true incremental sync is a
// later refinement — see ADR 0002.)
func (c *Connector) Watch(ctx context.Context) iter.Seq2[plugins.Change, error] {
	return func(yield func(plugins.Change, error) bool) {
		var cursor string
		for {
			page, err := c.searchPages(ctx, cursor)
			if err != nil {
				yield(plugins.Change{}, err)
				return
			}
			for _, p := range page.Results {
				if !yield(plugins.Change{SourceURI: stringField(p, "url"), Kind: plugins.ChangeUpserted}, nil) {
					return
				}
			}
			if !page.HasMore || page.NextCursor == nil {
				return
			}
			cursor = *page.NextCursor
		}
	}
}
