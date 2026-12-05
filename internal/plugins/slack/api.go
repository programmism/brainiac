// Slack Web API calls — channels, history, transport — and the message-to-document mapping.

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
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/programmism/brainiac/internal/plugins"
)

// messageDoc converts a Slack message to a RawDoc, or ok=false to skip it (empty
// text, or a system message such as a join/leave notice).
func messageDoc(ch channel, m message) (plugins.RawDoc, bool) {
	text := strings.TrimSpace(m.Text)
	if text == "" || m.Subtype != "" {
		return plugins.RawDoc{}, false // system/edited-placeholder/join messages carry no memory value
	}
	uri := "slack://" + ch.ID + "/" + m.TS
	return plugins.RawDoc{
		Text:          text,
		SourceURI:     uri,
		SourceLocator: map[string]any{"channel": ch.ID, "ts": m.TS},
		Metadata:      map[string]any{"source": "slack", "channel_name": ch.Name, "user": m.User},
		ModifiedAt:    tsToTime(m.TS),
	}, true
}

// tsToTime parses a Slack "seconds.micros" timestamp into a time, or nil.
func tsToTime(ts string) *time.Time {
	f, err := strconv.ParseFloat(ts, 64)
	if err != nil {
		return nil
	}
	sec := int64(f)
	nsec := int64((f - float64(sec)) * 1e9)
	t := time.Unix(sec, nsec).UTC()
	return &t
}

// --- Slack API ---

// listChannels returns the channels to read: the explicit set if configured, else
// every public channel the token can see (paginated).
func (c *Connector) listChannels(ctx context.Context) ([]channel, error) {
	if len(c.channels) > 0 {
		out := make([]channel, len(c.channels))
		for i, id := range c.channels {
			out[i] = channel{ID: id}
		}
		return out, nil
	}
	var all []channel
	cursor := ""
	for {
		params := url.Values{}
		params.Set("types", "public_channel")
		params.Set("limit", strconv.Itoa(pageLimit))
		if cursor != "" {
			params.Set("cursor", cursor)
		}
		var resp struct {
			apiStatus
			Channels []channel    `json:"channels"`
			Meta     responseMeta `json:"response_metadata"`
		}
		if err := c.get(ctx, "conversations.list", params, &resp); err != nil {
			return nil, err
		}
		all = append(all, resp.Channels...)
		if resp.Meta.NextCursor == "" {
			return all, nil
		}
		cursor = resp.Meta.NextCursor
	}
}

// history returns one page of a channel's messages and the next cursor ("" when
// there are no more).
func (c *Connector) history(ctx context.Context, channelID, cursor string) ([]message, string, error) {
	params := url.Values{}
	params.Set("channel", channelID)
	params.Set("limit", strconv.Itoa(pageLimit))
	if cursor != "" {
		params.Set("cursor", cursor)
	}
	var resp struct {
		apiStatus
		Messages []message    `json:"messages"`
		Meta     responseMeta `json:"response_metadata"`
	}
	if err := c.get(ctx, "conversations.history", params, &resp); err != nil {
		return nil, "", err
	}
	return resp.Messages, resp.Meta.NextCursor, nil
}

// apiStatus is the {ok, error} envelope every Slack response carries.
type apiStatus struct {
	OK    bool   `json:"ok"`
	Error string `json:"error"`
}

// get performs a Slack Web API GET, honoring 429 rate limiting, and decodes the
// JSON body into out. A transport 200 with {"ok":false} is surfaced as an error.
func (c *Connector) get(ctx context.Context, endpoint string, params url.Values, out any) error {
	backoff := 500 * time.Millisecond
	for attempt := 0; attempt < 4; attempt++ {
		u := c.baseURL + "/" + endpoint
		if enc := params.Encode(); enc != "" {
			u += "?" + enc
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
		if err != nil {
			return err
		}
		req.Header.Set("Authorization", "Bearer "+c.token)

		resp, err := c.client.Do(req)
		if err != nil {
			return err
		}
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
			return fmt.Errorf("slack %s: status %d: %s", endpoint, resp.StatusCode, strings.TrimSpace(string(msg)))
		}
		// Decode into the caller's struct AND check the ok/error envelope.
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<24))
		_ = resp.Body.Close()
		var status apiStatus
		if err := json.Unmarshal(body, &status); err != nil {
			return fmt.Errorf("slack %s: decode: %w", endpoint, err)
		}
		if !status.OK {
			return fmt.Errorf("slack %s: %s", endpoint, statusError(status.Error))
		}
		return json.Unmarshal(body, out)
	}
	return fmt.Errorf("slack %s: rate-limited after retries", endpoint)
}

func statusError(e string) string {
	if e == "" {
		return "not ok"
	}
	return e
}

// retryAfter parses a Retry-After header (seconds), falling back to def.
func retryAfter(h string, def time.Duration) time.Duration {
	if h == "" {
		return def
	}
	if secs, err := strconv.Atoi(strings.TrimSpace(h)); err == nil && secs > 0 {
		return time.Duration(secs) * time.Second
	}
	return def
}
