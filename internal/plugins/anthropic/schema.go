// The extraction schema, system prompt, and the raw-to-model conversion.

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
	"strings"

	"github.com/programmism/brainiac/internal/plugins"
)

// extractionSchema constrains Claude's output to the shape plugins.Extraction
// needs. additionalProperties:false is required for Anthropic structured outputs.
var extractionSchema = map[string]any{
	"type":                 "object",
	"additionalProperties": false,
	"properties": map[string]any{
		"entities": map[string]any{
			"type": "array",
			"items": map[string]any{
				"type":                 "object",
				"additionalProperties": false,
				"properties": map[string]any{
					"name":    map[string]any{"type": "string"},
					"type":    map[string]any{"type": "string"},
					"aliases": map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
				},
				"required": []string{"name", "type", "aliases"},
			},
		},
		"relations": map[string]any{
			"type": "array",
			"items": map[string]any{
				"type":                 "object",
				"additionalProperties": false,
				"properties": map[string]any{
					"from": map[string]any{"type": "string"},
					"type": map[string]any{"type": "string"},
					"to":   map[string]any{"type": "string"},
					"why":  map[string]any{"type": "string"},
				},
				"required": []string{"from", "type", "to", "why"},
			},
		},
	},
	"required": []string{"entities", "relations"},
}

const extractSystemPrompt = `You extract a knowledge graph from a text chunk for an engineering-team memory.
Return entities (people, services, systems, decisions, concepts) and the relations between them.
For every relation, put the rationale ("why") in the why field when the text gives one — this memory
records decisions, not just facts. Use names exactly as they appear. Do not invent facts not supported
by the text. If the chunk carries no durable knowledge, return empty arrays.`

// rawExtraction matches extractionSchema; decoded from the model's JSON text.
type rawExtraction struct {
	Entities []struct {
		Name    string   `json:"name"`
		Type    string   `json:"type"`
		Aliases []string `json:"aliases"`
	} `json:"entities"`
	Relations []struct {
		From string `json:"from"`
		Type string `json:"type"`
		To   string `json:"to"`
		Why  string `json:"why"`
	} `json:"relations"`
}

// toExtraction maps the schema-shaped result to plugins types, dropping entities
// and relations that lack the fields the graph needs (no name; missing endpoint
// or type) rather than storing garbage — same discipline as the Ollama extractor.
func toExtraction(raw rawExtraction) plugins.Extraction {
	var ext plugins.Extraction
	for _, en := range raw.Entities {
		name := strings.TrimSpace(en.Name)
		if name == "" {
			continue
		}
		ext.Entities = append(ext.Entities, plugins.Entity{
			Name:    name,
			Type:    strings.TrimSpace(en.Type),
			Aliases: en.Aliases,
		})
	}
	for _, r := range raw.Relations {
		from, to, typ := strings.TrimSpace(r.From), strings.TrimSpace(r.To), strings.TrimSpace(r.Type)
		if from == "" || to == "" || typ == "" {
			continue
		}
		ext.Relations = append(ext.Relations, plugins.Relation{From: from, Type: typ, To: to, Why: strings.TrimSpace(r.Why)})
	}
	return ext
}
