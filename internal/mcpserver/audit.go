// Audit adapter-owned tool calls after their handlers succeed.

package mcpserver

import (
	"context"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/programmism/brainiac/internal/core"
)

func addReadTool[In, Out any](s *mcp.Server, c *core.Core, tool *mcp.Tool, run mcp.ToolHandlerFor[In, Out]) {
	mcp.AddTool(s, tool, func(ctx context.Context, req *mcp.CallToolRequest, in In) (*mcp.CallToolResult, Out, error) {
		result, out, err := run(ctx, req, in)
		if err == nil && (result == nil || !result.IsError) {
			c.AuditToolRead(ctx, tool.Name)
		}
		return result, out, err
	})
}
