// Document and proposal tools: add_document, ingest, proposals, review_proposal.

package mcpserver

import (
	"context"
	"fmt"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/programmism/brainiac/internal/core"
	"github.com/programmism/brainiac/internal/model"
)

func addDocumentTool(c *core.Core) mcp.ToolHandlerFor[addDocumentIn, ingestOut] {
	return func(ctx context.Context, _ *mcp.CallToolRequest, in addDocumentIn) (*mcp.CallToolResult, ingestOut, error) {
		st, err := c.IngestTextWithTrust(ctx, in.SourceURI, in.Text, in.Project, in.Trust)
		if err != nil {
			return nil, ingestOut{}, err
		}
		out := ingestOut{
			Docs: st.Docs, Chunks: st.Chunks, Kept: st.Kept, Queued: st.Queued,
			Dropped: st.Dropped, Skipped: st.Skipped, Deleted: st.Deleted, Failed: st.Failed,
			ExtractedNodes: st.ExtractedNodes, ExtractedEdges: st.ExtractedEdges, ExtractFailed: st.ExtractFailed,
		}
		return text(fmt.Sprintf("stored %q: %d new chunk(s), %d skipped, %d dropped", in.SourceURI, st.Kept+st.Queued, st.Skipped, st.Dropped)), out, nil
	}
}

func ingestTool(importFn ImportFunc) mcp.ToolHandlerFor[ingestIn, ingestOut] {
	return func(ctx context.Context, _ *mcp.CallToolRequest, in ingestIn) (*mcp.CallToolResult, ingestOut, error) {
		st, err := importFn(ctx, in.Source, in.Target, in.Project)
		if err != nil {
			return nil, ingestOut{}, err
		}
		out := ingestOut{
			Docs: st.Docs, Chunks: st.Chunks, Kept: st.Kept, Queued: st.Queued,
			Dropped: st.Dropped, Skipped: st.Skipped, Deleted: st.Deleted, Failed: st.Failed,
			ExtractedNodes: st.ExtractedNodes, ExtractedEdges: st.ExtractedEdges, ExtractFailed: st.ExtractFailed,
		}
		return text(fmt.Sprintf("ingested %d doc(s): %d new, %d skipped, %d dropped, %d deleted",
			st.Docs, st.Kept+st.Queued, st.Skipped, st.Dropped, st.Deleted)), out, nil
	}
}

func proposalsTool(c *core.Core) mcp.ToolHandlerFor[proposalsIn, proposalsOut] {
	return func(ctx context.Context, _ *mcp.CallToolRequest, in proposalsIn) (*mcp.CallToolResult, proposalsOut, error) {
		q, err := c.Proposals(ctx, in.Limit)
		if err != nil {
			return nil, proposalsOut{}, err
		}
		out := proposalsOut{
			Nodes: make([]proposalNodeDTO, 0, len(q.Nodes)),
			Edges: make([]proposalEdgeDTO, 0, len(q.Edges)),
		}
		for _, n := range q.Nodes {
			out.Nodes = append(out.Nodes, proposalNodeDTO{
				ID: n.ID, CanonicalName: n.CanonicalName, Type: n.Type, Scope: model.ScopeLabel(n.Discriminators),
			})
		}
		for _, e := range q.Edges {
			out.Edges = append(out.Edges, proposalEdgeDTO{
				ID: e.ID, From: e.FromName, Type: e.Type, To: e.ToName, Why: e.Why,
			})
		}
		return text(fmt.Sprintf("%d proposed node(s), %d proposed edge(s)", len(out.Nodes), len(out.Edges))), out, nil
	}
}

func reviewProposalTool(c *core.Core) mcp.ToolHandlerFor[reviewProposalIn, reviewProposalOut] {
	return func(ctx context.Context, _ *mcp.CallToolRequest, in reviewProposalIn) (*mcp.CallToolResult, reviewProposalOut, error) {
		var err error
		switch {
		case in.Kind == "node" && in.Approve:
			err = c.ApproveNode(ctx, in.ID)
		case in.Kind == "node":
			err = c.RejectNode(ctx, in.ID)
		case in.Kind == "edge" && in.Approve:
			err = c.ApproveEdge(ctx, in.ID)
		case in.Kind == "edge":
			err = c.RejectEdge(ctx, in.ID)
		default:
			return nil, reviewProposalOut{}, fmt.Errorf("kind must be 'node' or 'edge', got %q", in.Kind)
		}
		if err != nil {
			return nil, reviewProposalOut{}, err
		}
		verb := "approved"
		if !in.Approve {
			verb = "rejected"
		}
		return text(fmt.Sprintf("%s %s %s", verb, in.Kind, in.ID)), reviewProposalOut{OK: true}, nil
	}
}

// text builds a CallToolResult carrying a human-readable summary; the SDK also
// attaches the typed Out value as structured content.
