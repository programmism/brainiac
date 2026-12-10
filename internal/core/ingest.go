package core

import (
	"context"
	"fmt"

	"github.com/programmism/brainiac/internal/chunk"
	"github.com/programmism/brainiac/internal/model"
	"github.com/programmism/brainiac/internal/plugins"
)

// IngestOptions tunes an ingest run. (Chunking is content-defined, so there is
// no size knob; see internal/chunk.)
type IngestOptions struct {
	// Project scopes every chunk from this run to the retrieval lens (#119).
	// Empty = global.
	Project string
	// DryRun runs chunking + density selection but writes nothing and embeds
	// nothing: IngestStats reports what *would* happen (chunk count, kept/queued/
	// dropped/skipped, and how many stale chunks would be deleted), so a large or
	// wrongly-scoped import can be previewed before committing (#142).
	DryRun bool
	// OnProgress, if set, is called periodically during a document's embedding
	// with a running snapshot, so clients can show progress on a long import
	// instead of a black box (#139). It fires from the ingest goroutine — keep it
	// cheap and non-blocking. Setting it makes embedding step through the chunks
	// in batches (to report between them) rather than one shot.
	OnProgress func(IngestProgress)
	// Incremental skips a document whose source modification time has not advanced
	// since it was last synced (persisted per source_uri, #236) — so a periodic
	// auto-import doesn't re-chunk/re-hash unchanged files. Off by default: a
	// one-shot `import` re-reconciles fully (content-hash safety), trusting mtime
	// only when the caller opts in.
	Incremental bool
	// Trust is the provenance/trust level stamped on every chunk from this run
	// (#273): model.TrustTrusted or model.TrustUntrusted. Empty defaults to
	// untrusted (fail-closed) — the connector Ingest path is bulk external input;
	// IngestText (explicit client curation) sets it trusted. Untrusted chunks force
	// extraction through the review queue and are surfaced in retrieval results.
	Trust string
	// ChunkParams overrides the chunker's size tuning for this run (#401), e.g. a
	// larger "prose" or tighter "code" preset per source. Zero = the default tuning
	// (invalid values fall back to it too), so it changes nothing unless set.
	ChunkParams chunk.Params
	// PruneMissing propagates source-side deletions (#247/#323): after a full
	// connector sweep, a document previously synced from this connector's scheme
	// but absent from this run is removed (its source's chunk memberships dropped,
	// then orphaned chunks pruned, and its source_sync row deleted). Off by default
	// — the #107 retention default keeps deleted content, so this is strictly
	// opt-in. Skipped entirely if the sweep had any fetch/document error, so a
	// transient failure can never be mistaken for a deletion. Scoped by URI scheme
	// so one connector's sweep never deletes another connector's documents.
	PruneMissing bool
}

// IngestProgress is a running snapshot emitted during ingest (#139).
type IngestProgress struct {
	Doc      string      // SourceURI of the document being embedded
	Embedded int         // chunks embedded so far in this document
	ToEmbed  int         // chunks that need embedding in this document (denominator)
	Stats    IngestStats // running totals across the run so far (prior documents)
}

// ingestProgressStep is how many chunks embed between progress callbacks.
const ingestProgressStep = 64

// chunkLocator merges a document's source locator with this chunk's passage-level
// anchor (#243): the byte offset of its content-defined core and the nearest
// preceding Markdown heading (omitted when empty), so a citation can point at a
// section, not just the whole document. Copies base so per-chunk fields don't
// alias the shared doc locator.
func chunkLocator(base map[string]any, p chunk.Piece) map[string]any {
	loc := make(map[string]any, len(base)+2)
	for k, v := range base {
		loc[k] = v
	}
	loc["char_offset"] = p.Offset
	if p.Heading != "" {
		loc["heading"] = p.Heading
	}
	return loc
}

// discFromProject builds the identity discriminator set for a project name;
// empty project = nil = global.
func discFromProject(project string) map[string]string {
	if project == "" {
		return nil
	}
	return map[string]string{"project": project}
}

// IngestStats reports what happened during an ingest run.
type IngestStats struct {
	Docs        int // documents fetched
	Chunks      int // chunks seen
	Kept        int // stored hot
	Queued      int // stored cold (borderline; excluded from default search)
	Dropped     int // rejected by the selector
	Skipped     int // unchanged (content hash already present for this source)
	Deduped     int // reused an existing chunk by content hash across sources (#389) — not re-embedded
	SkippedDocs int // whole documents skipped by incremental mtime check (#236)
	Deleted     int // stale chunks removed (source content edited away/removed)
	DeletedDocs int // whole documents removed by PruneMissing (source-side deletions, #247)
	Failed      int // documents that failed (e.g. embedder down) — skipped, run continues
	FetchErrors int // connector fetch/pagination errors — skipped, run continues (#241)
	// Extraction totals — non-zero only when the optional local-LLM extractor is
	// configured (SYSTEM.md §7). Nodes/Edges count what was created (proposed or
	// live per config); ExtractFailed counts chunks whose extraction errored and
	// was skipped (the chunk itself is still stored).
	ExtractedNodes int
	ExtractedEdges int
	ExtractFailed  int
	// BatchesSubmitted counts async extraction batches submitted (#420/#430) — the
	// batch path defers node/edge creation to `kb poll-batches`, so ExtractedNodes/
	// Edges stay 0 for that document.
	BatchesSubmitted int
}

// IngestText stores a single document's text into the memory (chunk → select →
// embed → store, with per-source reconcile), for content a client already has
// in hand — e.g. Claude reading Notion/web via its own integration and pushing
// it in (the chat-driven path; no server-side connector/token needed). The text
// is treated as untrusted (fail-closed, #273); a client that vouches for a
// specific document can mark it trusted per call via IngestTextWithTrust.
func (c *Core) IngestText(ctx context.Context, sourceURI, text, project string) (IngestStats, error) {
	return c.IngestTextWithTrust(ctx, sourceURI, text, project, "")
}

// IngestTextWithTrust is IngestText with an explicit per-call trust level (#375):
// model.TrustTrusted or model.TrustUntrusted. Empty defaults to untrusted
// (fail-closed) — the client opts a specific document into trusted only when it
// vouches for it, without needing a per-source config entry. Untrusted text still
// forces any extraction through the review queue and is flagged on recall (#273).
func (c *Core) IngestTextWithTrust(ctx context.Context, sourceURI, text, project, trust string) (IngestStats, error) {
	if c.selector == nil {
		return IngestStats{}, fmt.Errorf("ingest requires a selector")
	}
	if sourceURI == "" {
		return IngestStats{}, fmt.Errorf("source_uri is required")
	}
	if trust != "" && trust != model.TrustTrusted && trust != model.TrustUntrusted {
		return IngestStats{}, fmt.Errorf("invalid trust %q: want %q or %q", trust, model.TrustTrusted, model.TrustUntrusted)
	}
	stats := IngestStats{Docs: 1}
	if err := c.ingestDoc(ctx, plugins.RawDoc{SourceURI: sourceURI, Text: text}, IngestOptions{Project: project, Trust: trust}, &stats); err != nil {
		stats.Failed++
		return stats, err
	}
	c.auditScopedWrite(ctx, "add_document", sourceURI, project)
	return stats, nil
}
