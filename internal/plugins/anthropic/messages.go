// The Messages API wire types and one extraction call over them.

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
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"

	"github.com/programmism/brainiac/internal/plugins"
)

type messageRequest struct {
	Model        string       `json:"model"`
	MaxTokens    int          `json:"max_tokens"`
	System       string       `json:"system"`
	Messages     []message    `json:"messages"`
	OutputConfig outputConfig `json:"output_config"`
}

type message struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

type outputConfig struct {
	Format outputFormat `json:"format"`
}

type outputFormat struct {
	Type   string         `json:"type"`
	Schema map[string]any `json:"schema"`
}

type messageResponse struct {
	Content []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	} `json:"content"`
	StopReason string `json:"stop_reason"`
}

// buildRequest is the structured-output Messages request for one chunk — shared by
// the synchronous Extract and the Message Batches path (#326).
func (e *Extractor) buildRequest(chunk string) messageRequest {
	return messageRequest{
		Model:        e.model,
		MaxTokens:    maxTokens,
		System:       extractSystemPrompt,
		Messages:     []message{{Role: "user", Content: chunk}},
		OutputConfig: outputConfig{Format: outputFormat{Type: "json_schema", Schema: extractionSchema}},
	}
}

// parseMessage turns one Messages response into an Extraction — the shared decode
// used by both the synchronous and batch paths (#326).
func (e *Extractor) parseMessage(out messageResponse) (plugins.Extraction, error) {
	if out.StopReason == "refusal" {
		return plugins.Extraction{}, fmt.Errorf("anthropic declined to extract this chunk (stop_reason refusal)")
	}
	text := firstText(out)
	if text == "" {
		return plugins.Extraction{}, fmt.Errorf("anthropic returned no text content")
	}
	var raw rawExtraction
	if err := json.Unmarshal([]byte(text), &raw); err != nil {
		return plugins.Extraction{}, fmt.Errorf("parse extraction JSON from model %q: %w", e.model, err)
	}
	return toExtraction(raw), nil
}

func (e *Extractor) extractOnce(ctx context.Context, chunk string) (plugins.Extraction, error) {
	payload, err := json.Marshal(e.buildRequest(chunk))
	if err != nil {
		return plugins.Extraction{}, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, e.baseURL+"/v1/messages", bytes.NewReader(payload))
	if err != nil {
		return plugins.Extraction{}, err
	}
	req.Header.Set("content-type", "application/json")
	req.Header.Set("x-api-key", e.apiKey)
	req.Header.Set("anthropic-version", apiVersion)

	resp, err := e.client.Do(req)
	if err != nil {
		return plugins.Extraction{}, fmt.Errorf("anthropic messages request: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<12))
		return plugins.Extraction{}, fmt.Errorf("anthropic messages: status %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}

	var out messageResponse
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return plugins.Extraction{}, fmt.Errorf("decode anthropic response: %w", err)
	}
	return e.parseMessage(out)
}

// firstText returns the first text content block's text, joining any additional
// text blocks (structured output normally yields one).
func firstText(out messageResponse) string {
	var b strings.Builder
	for _, c := range out.Content {
		if c.Type == "text" {
			b.WriteString(c.Text)
		}
	}
	return strings.TrimSpace(b.String())
}
