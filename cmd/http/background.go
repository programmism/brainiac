// Background jobs the server runs: markdown sweeps, auto-import and auto-sync.

package main

import (
	"context"
	"log"
	"sort"
	"strings"
	"time"

	"github.com/programmism/brainiac/internal/chunk"
	"github.com/programmism/brainiac/internal/config"
	"github.com/programmism/brainiac/internal/connectors"
	"github.com/programmism/brainiac/internal/core"
	"github.com/programmism/brainiac/internal/plugins/markdown"
)

// markdownDirs is the set of folders the markdown auto-import covers: the
// conventional /data/docs plus any configured markdown source. Sorted, so the
// multi-root connector — and therefore the markdown://<rel> URIs — is stable.
func markdownDirs(cfg *config.Config) []string {
	dirs := map[string]bool{"/data/docs": true}
	for _, s := range cfg.Sources {
		if s.Type == "markdown" && s.Path != "" {
			dirs[s.Path] = true
		}
	}
	dirList := make([]string, 0, len(dirs))
	for d := range dirs {
		dirList = append(dirList, d)
	}
	sort.Strings(dirList)
	return dirList
}

// markdownSweep returns the one incremental pass over every markdown dir, shared by
// the timer (autoImport) and the filesystem watcher (watchMarkdown, #436) so both
// paths ingest identically.
//
// All docs dirs are swept by ONE multi-root connector (#391) so a single sweep's
// seen-set covers every file — which is what makes deletion propagation (#247)
// correct across more than one dir (a per-dir sweep would see the other dirs'
// files as "missing"). A single dir keeps the markdown://<rel> URIs unchanged.
func markdownSweep(ctx context.Context, c *core.Core, cfg *config.Config) func() {
	dirList := markdownDirs(cfg)
	// Log completion of a large document's embedding (#139) — small docs stay
	// quiet (they finish under one progress step).
	onProgress := func(p core.IngestProgress) {
		if p.ToEmbed >= 64 && p.Embedded == p.ToEmbed {
			log.Printf("auto-import: embedded %d chunks of %s", p.Embedded, p.Doc)
		}
	}
	pruneMissing := cfg.Ingest.PruneDeleted
	return func() {
		conn := markdown.NewMulti(dirList)
		stats, err := c.Ingest(ctx, conn, core.IngestOptions{OnProgress: onProgress, Incremental: true, PruneMissing: pruneMissing})
		if err != nil {
			log.Printf("auto-import: %v", err)
			return
		}
		if stats.Kept+stats.Queued+stats.Deleted > 0 {
			log.Printf("auto-import: +%d kept, %d deleted", stats.Kept+stats.Queued, stats.Deleted)
		}
		if stats.DeletedDocs > 0 {
			log.Printf("auto-import: %d document(s) removed (source-side deletion propagated, #247)", stats.DeletedDocs)
		}
		if stats.FetchErrors > 0 {
			log.Printf("auto-import: %d fetch error(s) skipped (import continued) (#241)", stats.FetchErrors)
		}
	}
}

// autoImport re-ingests the conventional /data/docs folder plus any configured
// markdown sources on a timer. Content-hash reconcile + content-defined chunking
// make repeated runs cheap and idempotent; a missing folder is a no-op.
func autoImport(ctx context.Context, c *core.Core, cfg *config.Config, every time.Duration) {
	run := markdownSweep(ctx, c, cfg)
	log.Printf("auto-import enabled every %s (watching /data/docs)", every)
	run()
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			run()
		}
	}
}

// autoSync re-ingests the configured remote connectors on a timer (#428) — the
// in-process equivalent of running `kb sync` periodically. markdown is skipped
// (autoImport already sweeps ./data/docs and markdown sources); each connector is
// built via the shared builder and ingested incrementally so repeated runs are
// cheap. A per-source failure is logged and the sweep continues to the next.
func autoSync(ctx context.Context, c *core.Core, cfg *config.Config, every time.Duration) {
	sources := make([]string, 0, len(cfg.ConnectorSources()))
	for _, s := range cfg.ConnectorSources() {
		if s == "markdown" {
			continue // covered by autoImport
		}
		sources = append(sources, s)
	}
	if len(sources) == 0 {
		log.Printf("connector-sync enabled every %s, but no remote connectors are configured — nothing to sync", every)
		return
	}
	run := func() {
		for _, src := range sources {
			if ctx.Err() != nil {
				return
			}
			conn, err := connectors.Build(ctx, c, cfg, src, "", nil)
			if err != nil {
				log.Printf("connector-sync: %s: %v", src, err)
				continue
			}
			opts := core.IngestOptions{
				Incremental:  true,
				PruneMissing: cfg.Ingest.PruneDeleted,
				Trust:        cfg.SourceTrust(src),
				ChunkParams:  chunk.Preset(cfg.SourceChunkPreset(src)),
			}
			stats, err := c.Ingest(ctx, conn, opts)
			if err != nil {
				log.Printf("connector-sync: %s: %v", src, err)
				continue
			}
			if stats.Kept+stats.Queued+stats.Deleted > 0 {
				log.Printf("connector-sync: %s: +%d kept, %d deleted", src, stats.Kept+stats.Queued, stats.Deleted)
			}
		}
	}
	log.Printf("connector-sync enabled every %s (%s)", every, strings.Join(sources, ", "))
	run()
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			run()
		}
	}
}
