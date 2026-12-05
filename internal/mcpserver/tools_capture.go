// Capture and retrieval tools: search, remember, link, capture, recall.

package mcpserver

import (
	"context"
	"fmt"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/programmism/brainiac/internal/core"
)

func searchTool(c *core.Core) mcp.ToolHandlerFor[searchIn, searchOut] {
	return func(ctx context.Context, _ *mcp.CallToolRequest, in searchIn) (*mcp.CallToolResult, searchOut, error) {
		hits, err := c.Search(ctx, in.Query, in.K, in.Project, in.IncludeCold)
		if err != nil {
			return nil, searchOut{}, err
		}
		out := searchOut{Chunks: make([]chunkDTO, 0, len(hits))}
		for _, h := range hits {
			out.Chunks = append(out.Chunks, chunkDTO{Text: h.Text, SourceURI: h.SourceURI, Distance: h.Distance, Scope: h.Scope, Trust: untrustedTag(h.Trust)})
		}
		return text(fmt.Sprintf("found %d chunk(s)", len(out.Chunks))), out, nil
	}
}

func rememberTool(c *core.Core) mcp.ToolHandlerFor[rememberIn, rememberOut] {
	return func(ctx context.Context, _ *mcp.CallToolRequest, in rememberIn) (*mcp.CallToolResult, rememberOut, error) {
		r, err := c.Remember(ctx, core.RememberInput{
			CanonicalName: in.CanonicalName, Type: in.Type, Aliases: in.Aliases, Summary: in.Summary,
			Discriminators: core.Discriminators(in.Project, in.Discriminators),
		})
		if err != nil {
			return nil, rememberOut{}, err
		}
		out := rememberOut{NodeID: r.Node.ID, CanonicalName: r.Node.CanonicalName, Created: r.Created}
		for _, d := range r.Duplicates {
			out.Duplicates = append(out.Duplicates, dupDTO{CanonicalName: d.Node.CanonicalName, Reason: d.Reason, Distance: d.Distance})
		}
		verb := "matched existing"
		if r.Created {
			verb = "created"
		}
		return text(fmt.Sprintf("%s node %q (%d duplicate candidate(s))", verb, r.Node.CanonicalName, len(out.Duplicates))), out, nil
	}
}

func linkTool(c *core.Core) mcp.ToolHandlerFor[linkIn, linkOut] {
	return func(ctx context.Context, _ *mcp.CallToolRequest, in linkIn) (*mcp.CallToolResult, linkOut, error) {
		edge, err := c.Link(ctx, core.LinkInput{
			From: in.From, Type: in.Type, To: in.To, Why: in.Why, SourceURI: in.SourceURI, Author: in.Author,
			Discriminators: core.Discriminators(in.Project, in.Discriminators),
		})
		if err != nil {
			return nil, linkOut{}, err
		}
		return text(fmt.Sprintf("linked %s -%s-> %s", in.From, in.Type, in.To)), linkOut{EdgeID: edge.ID}, nil
	}
}

// captureIn is the one-shot decision-capture macro (#281): both entities + the
// rationale in a single call, so the everyday "record this" path doesn't require
// learning remember + link separately.
func captureTool(c *core.Core) mcp.ToolHandlerFor[captureIn, captureOut] {
	return func(ctx context.Context, _ *mcp.CallToolRequest, in captureIn) (*mcp.CallToolResult, captureOut, error) {
		disc := core.Discriminators(in.Project, nil)
		// Optional summaries so entities aren't bare; Link creates them anyway, but a
		// summary makes them semantically searchable.
		if in.SubjectSummary != "" {
			if _, err := c.Remember(ctx, core.RememberInput{CanonicalName: in.Subject, Summary: in.SubjectSummary, Discriminators: disc}); err != nil {
				return nil, captureOut{}, err
			}
		}
		if in.ObjectSummary != "" {
			if _, err := c.Remember(ctx, core.RememberInput{CanonicalName: in.Object, Summary: in.ObjectSummary, Discriminators: disc}); err != nil {
				return nil, captureOut{}, err
			}
		}
		edge, err := c.Link(ctx, core.LinkInput{
			From: in.Subject, Type: in.Relation, To: in.Object, Why: in.Why,
			SourceURI: in.SourceURI, Author: in.Author, Discriminators: disc,
		})
		if err != nil {
			return nil, captureOut{}, err
		}
		return text(fmt.Sprintf("captured: %s -%s-> %s", in.Subject, in.Relation, in.Object)),
			captureOut{EdgeID: edge.ID, Subject: in.Subject, Object: in.Object}, nil
	}
}

func recallTool(c *core.Core) mcp.ToolHandlerFor[recallIn, recallOut] {
	return func(ctx context.Context, _ *mcp.CallToolRequest, in recallIn) (*mcp.CallToolResult, recallOut, error) {
		res, err := c.Recall(ctx, in.Query, in.Project)
		if err != nil {
			return nil, recallOut{}, err
		}
		out := recallOut{
			Chunks:        make([]chunkDTO, 0, len(res.Chunks)),
			Nodes:         make([]nodeDTO, 0, len(res.Nodes)),
			Edges:         make([]edgeDTO, 0, len(res.Edges)),
			Evidence:      make([]chunkDTO, 0, len(res.EvidenceChunks)),
			Scope:         res.Scope,
			ScopeFallback: res.ScopeFallback,
		}
		for _, h := range res.Chunks {
			out.Chunks = append(out.Chunks, chunkDTO{Text: h.Text, SourceURI: h.SourceURI, Distance: h.Distance, Scope: h.Scope, Trust: untrustedTag(h.Trust)})
		}
		for _, n := range res.Nodes {
			out.Nodes = append(out.Nodes, toNodeDTO(n))
		}
		for _, e := range res.Edges {
			out.Edges = append(out.Edges, edgeDTO{
				From: e.FromName, Type: e.Edge.Type, To: e.ToName,
				Why: e.Edge.Why, SourceURI: e.Edge.SourceURI, Status: string(e.Edge.Status),
				Trust: untrustedTag(e.Edge.Trust),
			})
		}
		for _, ch := range res.EvidenceChunks {
			out.Evidence = append(out.Evidence, chunkDTO{Text: ch.Text, SourceURI: ch.SourceURI})
		}
		summary := fmt.Sprintf("recall: %d chunk(s), %d node(s), %d edge(s)", len(out.Chunks), len(out.Nodes), len(out.Edges))
		if out.ScopeFallback {
			summary += fmt.Sprintf(" — no results in %s; showing global memory", out.Scope)
		}
		return text(summary), out, nil
	}
}
