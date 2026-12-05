// HTTP transport for the Notion API — requests, retries, and the small field readers.

// Package notion implements the plugins.SourceConnector seam against the Notion
// API (ADR 0002). It enumerates pages, flattens their block text, and reports
// changes via last_edited_time for actualization.
package notion

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"
)

func (c *Connector) do(ctx context.Context, method, path string, body, out any) error {
	var payload []byte
	if body != nil {
		var err error
		if payload, err = json.Marshal(body); err != nil {
			return err
		}
	}

	backoff := 500 * time.Millisecond
	for attempt := 0; attempt < 4; attempt++ {
		var reader io.Reader
		if payload != nil {
			reader = bytes.NewReader(payload)
		}
		req, err := http.NewRequestWithContext(ctx, method, c.baseURL+path, reader)
		if err != nil {
			return err
		}
		req.Header.Set("Authorization", "Bearer "+c.token)
		req.Header.Set("Notion-Version", notionVersion)
		if payload != nil {
			req.Header.Set("Content-Type", "application/json")
		}

		resp, err := c.client.Do(req)
		if err != nil {
			return err
		}

		// Honor Notion rate limiting (429 + Retry-After).
		if resp.StatusCode == http.StatusTooManyRequests {
			wait := retryAfter(resp.Header.Get("Retry-After"), backoff)
			_ = resp.Body.Close()
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(wait):
			}
			backoff *= 2
			continue
		}
		if resp.StatusCode != http.StatusOK {
			msg, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<12))
			_ = resp.Body.Close()
			return fmt.Errorf("notion %s %s: status %d: %s", method, path, resp.StatusCode, strings.TrimSpace(string(msg)))
		}
		err = json.NewDecoder(resp.Body).Decode(out)
		_ = resp.Body.Close()
		return err
	}
	return fmt.Errorf("notion %s %s: rate-limited after retries", method, path)
}

// retryAfter parses a Retry-After header (seconds), falling back to backoff.
func retryAfter(header string, fallback time.Duration) time.Duration {
	if header != "" {
		if secs, err := strconv.Atoi(strings.TrimSpace(header)); err == nil && secs > 0 {
			return time.Duration(secs) * time.Second
		}
	}
	return fallback
}

// --- JSON helpers (Notion's shapes are dynamic) ---

func stringField(m map[string]any, key string) string {
	if v, ok := m[key].(string); ok {
		return v
	}
	return ""
}

func hasChildren(block map[string]any) bool {
	b, _ := block["has_children"].(bool)
	return b
}

// richText extracts the plain text of a block from its type-specific object.
func richText(block map[string]any) string {
	typ := stringField(block, "type")
	obj, ok := block[typ].(map[string]any)
	if !ok {
		return ""
	}
	arr, ok := obj["rich_text"].([]any)
	if !ok {
		return ""
	}
	var b strings.Builder
	for _, item := range arr {
		if m, ok := item.(map[string]any); ok {
			b.WriteString(stringField(m, "plain_text"))
		}
	}
	return b.String()
}

// pageTitle finds the page's title property and concatenates its plain text.
func pageTitle(page map[string]any) string {
	props, ok := page["properties"].(map[string]any)
	if !ok {
		return ""
	}
	for _, v := range props {
		prop, ok := v.(map[string]any)
		if !ok || stringField(prop, "type") != "title" {
			continue
		}
		arr, ok := prop["title"].([]any)
		if !ok {
			continue
		}
		var b strings.Builder
		for _, item := range arr {
			if m, ok := item.(map[string]any); ok {
				b.WriteString(stringField(m, "plain_text"))
			}
		}
		return b.String()
	}
	return ""
}
