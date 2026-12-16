// The pair-review tools: the queue of near entity pairs, and the decision.

package mcpserver

import (
	"context"
	"fmt"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/programmism/brainiac/internal/core"
)

type neighborQueueIn struct {
	Limit       int     `json:"limit,omitempty" jsonschema:"how many pairs to return (default 50)"`
	MaxDistance float64 `json:"max_distance,omitempty" jsonschema:"cosine cutoff for a pair worth reviewing; omit for the default, which awaits wider validation"`
}

type neighborQueueOut struct {
	Pairs []core.NeighborCandidate `json:"pairs"`
}

func neighborQueueTool(c *core.Core) mcp.ToolHandlerFor[neighborQueueIn, neighborQueueOut] {
	return func(ctx context.Context, _ *mcp.CallToolRequest, in neighborQueueIn) (*mcp.CallToolResult, neighborQueueOut, error) {
		pairs, err := c.NeighborQueue(ctx, in.Limit, in.MaxDistance)
		if err != nil {
			return nil, neighborQueueOut{}, err
		}
		return text(fmt.Sprintf("%d pair(s) awaiting review", len(pairs))), neighborQueueOut{Pairs: pairs}, nil
	}
}

type reviewPairIn struct {
	AID        string   `json:"a_id" jsonschema:"one entity of the pair"`
	BID        string   `json:"b_id" jsonschema:"the other entity"`
	Outcome    string   `json:"outcome" jsonschema:"merge (one entity written twice), dismiss (near but unrelated), contradicts (they disagree), or link (a real relationship)"`
	Why        string   `json:"why" jsonschema:"required for every outcome: a distance is not a reason to change the graph"`
	Author     string   `json:"author,omitempty"`
	KeepID     string   `json:"keep_id,omitempty" jsonschema:"for merge: which of the two survives"`
	Type       string   `json:"type,omitempty" jsonschema:"for link: the relationship type"`
	Confidence *float64 `json:"confidence,omitempty" jsonschema:"for link or contradicts: how sure you are, 0..1; a low value records it as proposed. Omit to leave it unstated"`
}

func reviewPairTool(c *core.Core) mcp.ToolHandlerFor[reviewPairIn, okOut] {
	return func(ctx context.Context, _ *mcp.CallToolRequest, in reviewPairIn) (*mcp.CallToolResult, okOut, error) {
		err := c.ReviewPair(ctx, core.PairReviewInput{
			AID: in.AID, BID: in.BID, Outcome: in.Outcome, Why: in.Why,
			Author: in.Author, KeepID: in.KeepID, Type: in.Type, Confidence: in.Confidence,
		})
		if err != nil {
			return nil, okOut{}, err
		}
		return text(fmt.Sprintf("recorded %s for %s / %s", in.Outcome, in.AID, in.BID)), okOut{OK: true}, nil
	}
}

type dismissSplitIn struct {
	NodeID string `json:"node_id" jsonschema:"the node the report listed as a possible conflation"`
	Why    string `json:"why" jsonschema:"required: why these repeated relationships are one entity's, not two"`
	Author string `json:"author,omitempty"`
}

func dismissSplitTool(c *core.Core) mcp.ToolHandlerFor[dismissSplitIn, okOut] {
	return func(ctx context.Context, _ *mcp.CallToolRequest, in dismissSplitIn) (*mcp.CallToolResult, okOut, error) {
		if err := c.DismissSplit(ctx, in.NodeID, in.Why, in.Author); err != nil {
			return nil, okOut{}, err
		}
		return text(fmt.Sprintf("%s is one entity; the report stops asking", in.NodeID)), okOut{OK: true}, nil
	}
}
