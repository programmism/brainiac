// The extraction schema, system prompt and chat wire types the Ollama extractor speaks.

package ollama

// extractionSchema is the JSON schema Ollama is asked to conform its output to,
// mirroring plugins.Extraction. Structured outputs make parsing deterministic:
// the model must return exactly this shape.
var extractionSchema = map[string]any{
	"type": "object",
	"properties": map[string]any{
		"entities": map[string]any{
			"type": "array",
			"items": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"name":    map[string]any{"type": "string"},
					"type":    map[string]any{"type": "string"},
					"aliases": map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
				},
				"required": []string{"name"},
			},
		},
		"relations": map[string]any{
			"type": "array",
			"items": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"from": map[string]any{"type": "string"},
					"type": map[string]any{"type": "string"},
					"to":   map[string]any{"type": "string"},
					"why":  map[string]any{"type": "string"},
				},
				"required": []string{"from", "type", "to"},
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

type chatMessage struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

type chatRequest struct {
	Model    string         `json:"model"`
	Messages []chatMessage  `json:"messages"`
	Stream   bool           `json:"stream"`
	Format   any            `json:"format,omitempty"`
	Options  map[string]any `json:"options,omitempty"`
}

type chatResponse struct {
	Message chatMessage `json:"message"`
}

// rawExtraction matches extractionSchema; it is decoded from the model's JSON
// message content and mapped to plugins.Extraction.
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
