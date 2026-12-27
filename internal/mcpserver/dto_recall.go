// Data-transfer objects for the recall tool: the bundle an agent reads back,
// and what it says about the parts that did not fit.

package mcpserver

type recallIn struct {
	Query   string `json:"query" jsonschema:"the question to answer"`
	Project string `json:"project,omitempty" jsonschema:"scope recall to this project + global; omit to recall across all projects"`
}
type recallNodeDTO struct {
	nodeDTO
	Reason   string   `json:"reason" jsonschema:"mention for a whole name or alias match, identifier for an identifier token match, name_semantic for a name embedding match, semantic for a summary embedding match"`
	Distance *float64 `json:"distance,omitempty" jsonschema:"cosine distance for a semantic match (lower is closer)"`
}

// relatedEntityDTO is a neighbour hint. It is a distance, not a relationship:
// treat it as a lead to check, never as something the memory asserts.
type relatedEntityDTO struct {
	NodeID     string  `json:"node_id"`
	Name       string  `json:"name"`
	Distance   float64 `json:"distance" jsonschema:"cosine distance to the bundle entity it sits near (lower is closer)"`
	NearNodeID string  `json:"near_node_id"`
	NearName   string  `json:"near_name"`
}

type recallOut struct {
	Chunks []chunkDTO      `json:"chunks"`
	Nodes  []recallNodeDTO `json:"nodes"`
	Edges  []edgeDTO       `json:"edges"`
	// RelatedEntities is present only where a deployment enabled it. These are
	// unrecorded guesses from embedding distance, with no stated reason — never
	// cite one as a fact the memory holds.
	RelatedEntities []relatedEntityDTO `json:"related_entities,omitempty" jsonschema:"neighbour hints: entities near the ones above by embedding distance, with no recorded relationship. A lead to verify, not a fact"`
	Evidence        []chunkDTO         `json:"evidence"` // always an empty array, retained for schema compatibility
	// Scope is the requested retrieval scope; ScopeFallback is true when a scoped
	// query found nothing in its project and every result is global (#143).
	Scope         string `json:"scope"`
	ScopeFallback bool   `json:"scope_fallback,omitempty"`
}
