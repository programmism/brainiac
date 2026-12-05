// Walking Notion: the search listing, a page turned into a document, and its block tree.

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

// --- Notion API ---

type listResponse struct {
	Results    []map[string]any `json:"results"`
	HasMore    bool             `json:"has_more"`
	NextCursor *string          `json:"next_cursor"`
}

func (c *Connector) searchPages(ctx context.Context, cursor string) (*listResponse, error) {
	body := map[string]any{
		"filter":    map[string]any{"property": "object", "value": "page"},
		"page_size": 100,
	}
	if cursor != "" {
		body["start_cursor"] = cursor
	}
	var out listResponse
	if err := c.do(ctx, http.MethodPost, "/v1/search", body, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// fetchPages yields the specific pages requested via NewForPages.
func (c *Connector) fetchPages(ctx context.Context) iter.Seq2[plugins.RawDoc, error] {
	return func(yield func(plugins.RawDoc, error) bool) {
		for _, id := range c.pages {
			var page map[string]any
			if err := c.do(ctx, http.MethodGet, "/v1/pages/"+id, nil, &page); err != nil {
				if !yield(plugins.RawDoc{}, err) {
					return
				}
				continue
			}
			doc, err := c.pageToDoc(ctx, page)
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
	}
}

func (c *Connector) pageToDoc(ctx context.Context, page map[string]any) (plugins.RawDoc, error) {
	id := stringField(page, "id")
	url := stringField(page, "url")
	title := pageTitle(page)

	text, err := c.blockText(ctx, id, 0)
	if err != nil {
		return plugins.RawDoc{}, err
	}
	full := title
	if text != "" {
		full = strings.TrimSpace(title + "\n\n" + text)
	}
	edited := stringField(page, "last_edited_time")
	var modified *time.Time
	if t, err := time.Parse(time.RFC3339, edited); err == nil {
		modified = &t
	}
	return plugins.RawDoc{
		Text:      full,
		SourceURI: url,
		SourceLocator: map[string]any{
			"page_id":          id,
			"last_edited_time": edited,
		},
		Metadata:   map[string]any{"source": "notion"},
		ModifiedAt: modified,
	}, nil
}

// blockText fetches and flattens a block's children (recursively, bounded).
func (c *Connector) blockText(ctx context.Context, blockID string, depth int) (string, error) {
	if depth >= maxBlockDepth {
		return "", nil
	}
	var lines []string
	cursor := ""
	for {
		path := "/v1/blocks/" + blockID + "/children?page_size=100"
		if cursor != "" {
			path += "&start_cursor=" + cursor
		}
		var out listResponse
		if err := c.do(ctx, http.MethodGet, path, nil, &out); err != nil {
			return "", err
		}
		for _, b := range out.Results {
			if line := richText(b); line != "" {
				lines = append(lines, line)
			}
			if hasChildren(b) {
				child, err := c.blockText(ctx, stringField(b, "id"), depth+1)
				if err != nil {
					return "", err
				}
				if child != "" {
					lines = append(lines, child)
				}
			}
		}
		if !out.HasMore || out.NextCursor == nil {
			break
		}
		cursor = *out.NextCursor
	}
	return strings.Join(lines, "\n"), nil
}
