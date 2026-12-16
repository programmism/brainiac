// The cross-scope queue: same-named entities in different project scopes,
// offered as pairs a reviewer can answer with review_pair.

package mcpserver

import (
	"context"
	"fmt"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/programmism/brainiac/internal/core"
)

type crossScopeQueueIn struct {
	Limit int `json:"limit,omitempty" jsonschema:"how many pairs to return (default 50)"`
}

type crossScopeQueueOut struct {
	Pairs []core.CrossScopeCandidate `json:"pairs"`
}

func crossScopeQueueTool(c *core.Core) mcp.ToolHandlerFor[crossScopeQueueIn, crossScopeQueueOut] {
	return func(ctx context.Context, _ *mcp.CallToolRequest, in crossScopeQueueIn) (*mcp.CallToolResult, crossScopeQueueOut, error) {
		pairs, err := c.CrossScopeQueue(ctx, in.Limit)
		if err != nil {
			return nil, crossScopeQueueOut{}, err
		}
		return text(fmt.Sprintf("%d cross-scope pair(s) awaiting review", len(pairs))), crossScopeQueueOut{Pairs: pairs}, nil
	}
}
