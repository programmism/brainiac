// Package slack implements the plugins.SourceConnector seam against the Slack
// Web API (#237). It enumerates the channels the bot token can see, reads each
// channel's message history, and yields one RawDoc per substantive message so the
// ingest pipeline can chunk, select, embed, and store it — with a portable
// `slack://<channel>/<ts>` provenance URI and the message timestamp as the
// modification time.
//
// Auth is a Slack bot token (xoxb-…) with, typically, channels:read +
// channels:history scopes; pass it via SLACK_TOKEN. The connector is read-only.
package slack

import (
	"context"
	"iter"
	"net/http"
	"strings"
	"time"

	"github.com/programmism/brainiac/internal/plugins"
)

const defaultBaseURL = "https://slack.com/api"

// pageLimit is the per-request page size for list/history calls (Slack caps
// history around 1000; 200 is a friendly default that paginates via cursors).
const pageLimit = 200

// Connector reads messages from the Slack channels a bot token can access. If
// channels is non-empty, only those channel IDs are read (skipping enumeration).
type Connector struct {
	token    string
	baseURL  string
	client   *http.Client
	channels []string
}

// Option customizes a Connector.
type Option func(*Connector)

// WithBaseURL overrides the API base URL (used in tests).
func WithBaseURL(u string) Option {
	return func(c *Connector) { c.baseURL = strings.TrimRight(u, "/") }
}

// WithHTTPClient overrides the HTTP client.
func WithHTTPClient(h *http.Client) Option { return func(c *Connector) { c.client = h } }

// New builds a Slack connector for the given bot token.
func New(token string, opts ...Option) *Connector {
	c := &Connector{token: token, baseURL: defaultBaseURL, client: &http.Client{Timeout: 30 * time.Second}}
	for _, o := range opts {
		o(c)
	}
	return c
}

// NewForChannels builds a connector that reads only the given channel IDs, for a
// targeted import.
func NewForChannels(token string, channels []string, opts ...Option) *Connector {
	c := New(token, opts...)
	c.channels = append(c.channels, channels...)
	return c
}

var _ plugins.SourceConnector = (*Connector)(nil)

type channel struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type message struct {
	Type    string `json:"type"`
	Subtype string `json:"subtype"`
	User    string `json:"user"`
	Text    string `json:"text"`
	TS      string `json:"ts"`
}

type responseMeta struct {
	NextCursor string `json:"next_cursor"`
}

// Fetch yields one RawDoc per substantive message across the readable channels.
func (c *Connector) Fetch(ctx context.Context) iter.Seq2[plugins.RawDoc, error] {
	return func(yield func(plugins.RawDoc, error) bool) {
		chans, err := c.listChannels(ctx)
		if err != nil {
			yield(plugins.RawDoc{}, err)
			return
		}
		for _, ch := range chans {
			if ctx.Err() != nil {
				return
			}
			cursor := ""
			for {
				msgs, next, err := c.history(ctx, ch.ID, cursor)
				if err != nil {
					if !yield(plugins.RawDoc{}, err) {
						return
					}
					break // move to the next channel on error
				}
				for _, m := range msgs {
					doc, ok := messageDoc(ch, m)
					if !ok {
						continue
					}
					if !yield(doc, nil) {
						return
					}
				}
				if next == "" {
					break
				}
				cursor = next
			}
		}
	}
}

// Watch yields an upsert per message so ingest's content-hash step skips
// unchanged chunks. A persisted per-channel cursor for true incremental sync is a
// later refinement (#323).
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
