// Package gmail implements the plugins.SourceConnector seam against the Gmail API
// (#245): it reads a mailbox's messages (subject + plain-text body) so email
// threads — decisions, approvals, context — become searchable memory. Blind
// connector, unit-tested against a fake Gmail API, not a live mailbox.
//
// Auth is a Google OAuth access token with a Gmail read scope
// (gmail.readonly), sent as a Bearer token; pass it via GMAIL_TOKEN (minting/
// refreshing it is the per-source OAuth store, #246). Read-only. An optional
// GMAIL_QUERY (Gmail search syntax, e.g. "label:important newer_than:30d") narrows
// what's imported; empty imports the mailbox.
package gmail

import (
	"context"
	"iter"
	"net/http"
	"strings"
	"time"

	"github.com/programmism/brainiac/internal/plugins"
)

const (
	defaultBaseURL = "https://gmail.googleapis.com"
	pageSize       = 100
)

// Connector reads messages the token's mailbox can see, optionally filtered by a
// Gmail search query.
type Connector struct {
	token   string
	query   string
	baseURL string
	client  *http.Client
}

// Option customizes a Connector.
type Option func(*Connector)

// WithBaseURL overrides the API base URL (used in tests).
func WithBaseURL(u string) Option {
	return func(c *Connector) { c.baseURL = strings.TrimRight(u, "/") }
}

// WithHTTPClient overrides the HTTP client.
func WithHTTPClient(h *http.Client) Option { return func(c *Connector) { c.client = h } }

// WithQuery sets a Gmail search query to narrow the import (empty = whole mailbox).
func WithQuery(q string) Option { return func(c *Connector) { c.query = q } }

// New builds a Gmail connector for the given OAuth access token.
func New(token string, opts ...Option) *Connector {
	c := &Connector{token: token, baseURL: defaultBaseURL, client: &http.Client{Timeout: 30 * time.Second}}
	for _, o := range opts {
		o(c)
	}
	return c
}

var _ plugins.SourceConnector = (*Connector)(nil)

type messageRef struct {
	ID string `json:"id"`
}

type listResponse struct {
	Messages      []messageRef `json:"messages"`
	NextPageToken string       `json:"nextPageToken"`
}

type message struct {
	ID           string `json:"id"`
	Snippet      string `json:"snippet"`
	InternalDate string `json:"internalDate"` // epoch milliseconds, as a string
	Payload      part   `json:"payload"`
}

type part struct {
	MimeType string   `json:"mimeType"`
	Headers  []header `json:"headers"`
	Body     struct {
		Data string `json:"data"` // base64url
	} `json:"body"`
	Parts []part `json:"parts"`
}

type header struct {
	Name  string `json:"name"`
	Value string `json:"value"`
}

// Fetch yields one RawDoc per message: its subject + plain-text body.
func (c *Connector) Fetch(ctx context.Context) iter.Seq2[plugins.RawDoc, error] {
	return func(yield func(plugins.RawDoc, error) bool) {
		pageToken := ""
		for {
			if ctx.Err() != nil {
				return
			}
			list, err := c.listPage(ctx, pageToken)
			if err != nil {
				yield(plugins.RawDoc{}, err)
				return
			}
			for _, ref := range list.Messages {
				msg, err := c.getMessage(ctx, ref.ID)
				if err != nil {
					if !yield(plugins.RawDoc{}, err) {
						return
					}
					continue
				}
				doc, ok := messageDoc(msg)
				if !ok {
					continue
				}
				if !yield(doc, nil) {
					return
				}
			}
			if list.NextPageToken == "" {
				return
			}
			pageToken = list.NextPageToken
		}
	}
}

// Watch yields an upsert per message so ingest's content-hash step skips unchanged
// ones. Persisted history cursors are a later refinement (#415).
func (c *Connector) Watch(ctx context.Context) iter.Seq2[plugins.Change, error] {
	return func(yield func(plugins.Change, error) bool) {
		for doc, err := range c.Fetch(ctx) {
			if err != nil {
				if !yield(plugins.Change{}, err) {
					return
				}
				continue
			}
			if !yield(plugins.Change{SourceURI: doc.SourceURI, Kind: plugins.ChangeUpserted}, nil) {
				return
			}
		}
	}
}
