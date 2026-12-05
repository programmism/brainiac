// Package mcpserver is the MCP client — a thin adapter that exposes the core
// operations as MCP tools for Claude. It holds no business logic: each tool
// marshals arguments, forwards to internal/core, and renders the result
// (SYSTEM.md §2, §6.1).
package mcpserver

import (
	"context"
	"fmt"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/programmism/brainiac/internal/core"
	"github.com/programmism/brainiac/internal/model"
)

// parseAsOf accepts an RFC3339 timestamp or a bare YYYY-MM-DD date (interpreted at
// UTC midnight) for the get_node as-of lens (#200).
func parseAsOf(s string) (time.Time, error) {
	if t, err := time.Parse(time.RFC3339, s); err == nil {
		return t, nil
	}
	if t, err := time.Parse("2006-01-02", s); err == nil {
		return t, nil
	}
	return time.Time{}, fmt.Errorf("as_of %q must be RFC3339 or YYYY-MM-DD", s)
}

// ImportFunc runs an ingest for a source ("notion"|"slack"|"github"|"gdrive"|"linear"|"markdown"), optional target
// (a Notion page URL/id or a path), and optional project (scopes the imported
// chunks). It is supplied by the app wiring so the core/mcp layers stay
// plugin-agnostic; nil disables the ingest tool.
type ImportFunc func(ctx context.Context, source, target, project string) (core.IngestStats, error)

// New builds an MCP server exposing search/remember/link/recall/supersede (and
// ingest, if importFn is set) over the given core.
// principal, when non-nil, is the single hard-isolation identity this stdio
// process runs as (#120): a receiving middleware binds it to every tool call's
// context so core walls reads / pins writes. Nil = Layer 1.
func New(c *core.Core, importFn ImportFunc, principal *core.Principal) *mcp.Server {
	s := mcp.NewServer(&mcp.Implementation{Name: "brainiac", Version: core.Version}, nil)

	if principal != nil {
		s.AddReceivingMiddleware(func(next mcp.MethodHandler) mcp.MethodHandler {
			return func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
				return next(core.WithPrincipal(ctx, principal), method, req)
			}
		})
	}

	mcp.AddTool(s, &mcp.Tool{
		Name:        "search",
		Description: "Semantic search over the memory. Returns the most relevant chunks with their source for citation.",
	}, searchTool(c))

	mcp.AddTool(s, &mcp.Tool{
		Name:        "remember",
		Description: "Upsert an entity (node). Returns duplicate candidates to review; never auto-merges. Use before link when saving new entities.",
	}, rememberTool(c))

	mcp.AddTool(s, &mcp.Tool{
		Name:        "link",
		Description: "Record a relationship (edge) between two entities by name, with the rationale (why), provenance, and author. Missing entities are created.",
	}, linkTool(c))

	mcp.AddTool(s, &mcp.Tool{
		Name:        "capture",
		Description: "One-shot capture of a decision or fact: the two entities involved and WHY. Creates both entities (with optional one-line summaries) and links them in a single call — the simplest way to record memory. Prefer this over separate remember+link for everyday capture; reach for the individual verbs only when you need finer control.",
	}, captureTool(c))

	mcp.AddTool(s, &mcp.Tool{
		Name:        "recall",
		Description: "Answer 'why/how' questions: returns relevant chunks, entities, relationships (with rationale) and the raw evidence behind them. Cite every claim by source.",
	}, recallTool(c))

	mcp.AddTool(s, &mcp.Tool{
		Name:        "get_node",
		Description: "Look up one entity you already know — by name (optionally scoped to a project) or by id — and return its full record (aliases, type, discriminators) plus its relationships. Use after recall surfaces an entity and you need its details, or to check what it links to.",
	}, getNodeTool(c))

	mcp.AddTool(s, &mcp.Tool{
		Name:        "rollup",
		Description: "Record a 'current state of X' summary on a hub entity — a synthesis over its detailed edge history. Use on entities with many relationships to give a quick current-state answer without replaying every edge. Look up the node id first (recall/get_node).",
	}, rollupTool(c))

	mcp.AddTool(s, &mcp.Tool{
		Name:        "supersede",
		Description: "Record that a new entity replaces an old one: adds a supersedes link and marks the old one historical (kept, not deleted).",
	}, supersedeTool(c))

	mcp.AddTool(s, &mcp.Tool{
		Name:        "disambiguate",
		Description: "Re-scope an existing entity by adding identity axes (e.g. env=prod) when you notice it actually conflates two things. The entity keeps its facts; a later save of the other variant becomes a distinct entity. Errors if the target identity is already taken (merge instead).",
	}, disambiguateTool(c))

	mcp.AddTool(s, &mcp.Tool{
		Name:        "add_document",
		Description: "Store a document's text into the searchable memory (chunked + embedded). Use when you've read content elsewhere — e.g. a Notion page via your own integration, or a web page — and want it searchable/recall-able later. Give a stable source_uri (the page URL) for citation; re-adding the same source_uri updates it.",
	}, addDocumentTool(c))

	if importFn != nil {
		mcp.AddTool(s, &mcp.Tool{
			Name:        "ingest",
			Description: "Import documents into the memory. source is 'notion', 'slack', 'github', 'gdrive', 'linear', or 'markdown'; target is a Notion page URL/id or a path (empty = the whole source). Use this when the user shares a doc link or asks to import.",
		}, ingestTool(importFn))
	}

	mcp.AddTool(s, &mcp.Tool{
		Name:        "proposals",
		Description: "List pending extraction proposals (nodes/edges the local-LLM extractor suggested during ingest) awaiting review. Empty unless the local extractor is enabled. Review these, then approve/reject with review_proposal.",
	}, proposalsTool(c))

	mcp.AddTool(s, &mcp.Tool{
		Name:        "review_proposal",
		Description: "Approve or reject a pending extraction proposal. kind is 'node' or 'edge'; approve promotes it into the live memory, reject retires it. Approving an edge also promotes its endpoints.",
	}, reviewProposalTool(c))

	return s
}

// untrustedTag surfaces only the "untrusted" flag on a chunk (#273): trusted /
// grandfathered content returns "" so it is omitted, keeping the signal to the
// cases a client must actually weigh.
func untrustedTag(trust string) string {
	if trust == model.TrustUntrusted {
		return model.TrustUntrusted
	}
	return ""
}

func text(s string) *mcp.CallToolResult {
	return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: s}}}
}
