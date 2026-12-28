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

// Options is the app wiring New needs beyond the core: what the deployment can
// do, not what the tools do.
type Options struct {
	// Import runs an ingest; nil omits the ingest tool.
	Import ImportFunc
	// Principal, when non-nil, is the single hard-isolation identity this process
	// runs as (#120): a receiving middleware binds it to every tool call's context
	// so core walls reads / pins writes. Nil = Layer 1.
	Principal *core.Principal
	// Logs is the process's in-memory log ring; nil omits the logs tool. Only the
	// HTTP process has one.
	Logs LogSource
}

// New builds an MCP server over the given core: the memory verbs always, plus
// ingest and the operator tools the deployment allows (see Options).
func New(c *core.Core, opts Options) *mcp.Server {
	s := mcp.NewServer(&mcp.Implementation{Name: "brainiac", Version: core.Version}, nil)

	if opts.Principal != nil {
		principal := opts.Principal
		s.AddReceivingMiddleware(func(next mcp.MethodHandler) mcp.MethodHandler {
			return func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
				return next(core.WithPrincipal(ctx, principal), method, req)
			}
		})
	}

	addReadTool(s, c, &mcp.Tool{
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

	addReadTool(s, c, &mcp.Tool{
		Name:        "recall",
		Description: "Answer 'why/how' questions: returns relevant chunks, entities, and relationships with rationale and source provenance. Cite every claim by source.",
	}, recallTool(c))

	addReadTool(s, c, &mcp.Tool{
		Name:        "get_node",
		Description: "Look up an entity by name or id and return its full record and relationships. An ambiguous name also returns all visible candidates. Pass a candidate's id for an exact lookup.",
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
		Name:        "move_node",
		Description: "Move an entity to another project, or into the global pool, when it was saved under the wrong one. Its relationships follow it. Refuses if the target already holds an entity of that name — a move relocates one entity, it never folds two.",
	}, moveNodeTool(c))

	mcp.AddTool(s, &mcp.Tool{
		Name:        "add_document",
		Description: "Store a document's text into the searchable memory (chunked + embedded). Use when you've read content elsewhere — e.g. a Notion page via your own integration, or a web page — and want it searchable/recall-able later. Give a stable source_uri (the page URL) for citation; re-adding the same source_uri updates it.",
	}, addDocumentTool(c))

	if opts.Import != nil {
		mcp.AddTool(s, &mcp.Tool{
			Name:        "ingest",
			Description: "Import documents into the memory. source is 'notion', 'slack', 'github', 'gdrive', 'linear', or 'markdown'; target is a Notion page URL/id or a path (empty = the whole source). Use this when the user shares a doc link or asks to import.",
		}, ingestTool(opts.Import))
	}

	addReadTool(s, c, &mcp.Tool{
		Name:        "proposals",
		Description: "List pending extraction proposals (nodes/edges the local-LLM extractor suggested during ingest) awaiting review. Empty unless the local extractor is enabled. Review these, then approve/reject with review_proposal.",
	}, proposalsTool(c))

	mcp.AddTool(s, &mcp.Tool{
		Name:        "review_proposal",
		Description: "Approve or reject a pending extraction proposal. kind is 'node' or 'edge'; approve promotes it into the live memory, reject retires it. Approving an edge also promotes its endpoints.",
	}, reviewProposalTool(c))

	addOperatorTools(s, c, opts)

	return s
}

// addOperatorTools registers the WebUI's operator surface — inspect the
// deployment, run the librarian pass, apply its proposals — so an agent can do
// what today needs a browser.
//
// Layer 1 only. Under hard isolation (#120) these are omitted: the reports and
// metrics count the whole corpus, edges are not namespace-scoped, and the HTTP
// API already withholds the same writes and /logs from a per-token principal
// (#268). Destructive operations (erase, namespace delete/handoff, retention
// sweep) stay off MCP entirely and remain CLI-only, so an agent cannot delete
// memory mid-conversation.
func addOperatorTools(s *mcp.Server, c *core.Core, opts Options) {
	if opts.Principal != nil {
		return
	}

	addReadTool(s, c, &mcp.Tool{
		Name:        "health",
		Description: "Corpus and graph health: how many chunks, entities and relationships exist, how many are historical or stale, and how deep the review queue is. Use it to sanity-check the memory before trusting a thin recall.",
	}, healthTool(c))

	addReadTool(s, c, &mcp.Tool{
		Name:        "system_status",
		Description: "Operational status of the deployment: ok/warn/critical with the warnings behind it, uptime, memory against the container limit, database size and connection saturation. Use it when calls are slow or failing.",
	}, systemStatusTool(c))

	addReadTool(s, c, &mcp.Tool{
		Name:        "graph",
		Description: "A bounded snapshot of the knowledge graph — entities and the relationships between them — for an overview of what the memory holds. For a single entity use get_node; to answer a question use recall.",
	}, graphTool(c))

	mcp.AddTool(s, &mcp.Tool{
		Name:        "consolidate",
		Description: "Run the librarian pass. Review same-scope merge candidates, conflicts, stale and aging edges, orphans, splits and rollups. Cross-scope duplicates are informational only. Apply reviewed proposals with merge, split, edge_status, rollup or supersede; answer a split candidate that is simply a busy entity with dismiss_split.",
	}, consolidateTool(c))

	addReadTool(s, c, &mcp.Tool{
		Name:        "neighbor_queue",
		Description: "List entity pairs that sit close together by embedding distance but have no recorded relationship and no decision yet. A queue of questions, not findings: each pair is a number until somebody says what it means.",
	}, neighborQueueTool(c))

	addReadTool(s, c, &mcp.Tool{
		Name:        "cross_scope_queue",
		Description: "List same-named entities that live in different project scopes and nobody has decided about: one of them may be a copy another project made of a shared entity. Decide with review_pair — merge names the survivor, dismiss says they really are different things.",
	}, crossScopeQueueTool(c))

	mcp.AddTool(s, &mcp.Tool{
		Name:        "review_pair",
		Description: "Decide about a pair from neighbor_queue or cross_scope_queue: merge (one entity written twice), dismiss (near but unrelated), contradicts (they disagree), or link (a real relationship, which you name). Every outcome needs a why, and the pair stops coming back. Two nodes that share a name take merge or dismiss only.",
	}, reviewPairTool(c))

	mcp.AddTool(s, &mcp.Tool{
		Name:        "merge",
		Description: "Fold a duplicate entity into the one to keep: its relationships and aliases move over. Use after consolidate lists a merge group or remember reports a duplicate candidate, and only when the nodes represent the same entity. Use disambiguate or split for distinct entities sharing a name.",
	}, mergeTool(c))

	mcp.AddTool(s, &mcp.Tool{
		Name:        "dismiss_split",
		Description: "Answer a split candidate from consolidate: this node is one entity, and the relationships that repeat are its own. Nothing in the graph changes; the node stops being listed for the types it repeats today, and returns only if a type it has never repeated starts to. Needs a why. Use split instead when the node really does conflate two things.",
	}, dismissSplitTool(c))

	mcp.AddTool(s, &mcp.Tool{
		Name:        "split",
		Description: "Separate a conflated entity into scoped children along a new identity axis (e.g. env=prod/staging), routing each relationship to the child it belongs to. The heavier sibling of disambiguate, which moves a whole entity to one value.",
	}, splitTool(c))

	mcp.AddTool(s, &mcp.Tool{
		Name:        "edge_status",
		Description: "Confirm a relationship as still true, flag it stale for review, or retire it (kept as history, not deleted). Use retire to resolve a conflict by keeping the winning relationship.",
	}, edgeStatusTool(c))

	if opts.Logs != nil {
		addReadTool(s, c, &mcp.Tool{
			Name:        "logs",
			Description: "Recent server log lines (secrets redacted) from the running app, newest last. Use it to diagnose a failing ingest or a slow call without shell access to the container.",
		}, logsTool(opts.Logs))
	}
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
