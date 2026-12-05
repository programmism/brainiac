// Ingestion commands: import, sync, and the extraction batch poller.

package main

import (
	"context"
	"fmt"

	"github.com/spf13/cobra"

	"github.com/programmism/brainiac/internal/chunk"
	"github.com/programmism/brainiac/internal/config"
	"github.com/programmism/brainiac/internal/connectors"
	"github.com/programmism/brainiac/internal/core"
	"github.com/programmism/brainiac/internal/plugins"
)

func pollBatchesCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "poll-batches",
		Short: "Apply finished async extraction batches to the graph (#420)",
		Long: "Checks each submitted Claude extraction batch; for any that have finished, it\n" +
			"applies the extracted nodes/edges to the graph (honoring each chunk's scope and\n" +
			"trust) and marks the batch applied. A batch that is still unfinished past the\n" +
			"provider's 24h window is abandoned as failed. No-op unless EXTRACTION_BATCH is\n" +
			"enabled with the Claude extractor. Run periodically (cron) to drain the queue.",
		RunE: func(cmd *cobra.Command, _ []string) error {
			ctx := cmd.Context()
			cfg, pool, err := connect(ctx)
			if err != nil {
				return err
			}
			defer pool.Close()
			n, expired, err := buildCore(cfg, pool).PollExtractionBatches(ctx)
			if err != nil {
				return err
			}
			fmt.Fprintf(cmd.OutOrStdout(), "poll-batches: applied %d finished batch(es)\n", n)
			if expired > 0 {
				fmt.Fprintf(cmd.OutOrStdout(),
					"poll-batches: gave up on %d batch(es) unfinished past the %s provider window; their chunks have no extracted graph\n",
					expired, core.BatchWindow)
			}
			return nil
		},
	}
}

func syncCmd() *cobra.Command {
	var only string
	var prune bool
	cmd := &cobra.Command{
		Use:   "sync",
		Short: "Sync all configured connectors — upsert new/changed docs + propagate deletions (#415)",
		Long: "Runs one ingest pass over every configured connector source (notion, github,\n" +
			"gmail, …): new/changed documents are (re)ingested and, with --prune (or\n" +
			"INGEST_PRUNE_DELETED), documents removed at the source are removed from memory.\n" +
			"Local ./data/docs is handled by the in-process auto-import; run this on a cron\n" +
			"to keep remote sources fresh. A source that isn't configured is skipped.",
		RunE: func(cmd *cobra.Command, _ []string) error {
			ctx := cmd.Context()
			cfg, pool, err := connect(ctx)
			if err != nil {
				return err
			}
			defer pool.Close()
			kb := buildCore(cfg, pool)
			out := cmd.OutOrStdout()

			sources := cfg.ConnectorSources()
			if only != "" {
				sources = []string{only}
			}
			if len(sources) == 0 {
				fmt.Fprintln(out, "sync: no connector sources configured")
				return nil
			}
			pruneMissing := prune || cfg.Ingest.PruneDeleted
			for _, src := range sources {
				conn, err := buildConnector(ctx, kb, cfg, src, "")
				if err != nil {
					fmt.Fprintf(out, "sync %s: skipped (%v)\n", src, err)
					continue
				}
				stats, err := kb.Ingest(ctx, conn, core.IngestOptions{
					Trust:        cfg.SourceTrust(src),
					ChunkParams:  chunk.Preset(cfg.SourceChunkPreset(src)),
					Incremental:  true,
					PruneMissing: pruneMissing,
				})
				if err != nil {
					fmt.Fprintf(out, "sync %s: error: %v\n", src, err)
					continue
				}
				fmt.Fprintf(out, "sync %s: %d docs, +%d stored, %d chunk(s) deleted, %d doc(s) removed\n",
					src, stats.Docs, stats.Kept+stats.Queued, stats.Deleted, stats.DeletedDocs)
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&only, "source", "", "sync only this source (default: all configured)")
	cmd.Flags().BoolVar(&prune, "prune", false, "propagate source-side deletions (also via INGEST_PRUNE_DELETED)")
	return cmd
}

func importCmd() *cobra.Command {
	var source, path, project string
	var dryRun bool
	cmd := &cobra.Command{
		Use:   "import",
		Short: "Ingest documents from a configured source (notion | slack | github | gdrive | linear | gitlab | jira | confluence | markdown)",
		RunE: func(cmd *cobra.Command, _ []string) error {
			ctx := cmd.Context()
			cfg, pool, err := connect(ctx)
			if err != nil {
				return err
			}
			defer pool.Close()

			kb := buildCore(cfg, pool)
			conn, err := buildConnector(ctx, kb, cfg, source, path)
			if err != nil {
				return err
			}
			opts := core.IngestOptions{Project: project, DryRun: dryRun, Trust: cfg.SourceTrust(source), ChunkParams: chunk.Preset(cfg.SourceChunkPreset(source))}
			if !dryRun {
				errOut := cmd.ErrOrStderr()
				opts.OnProgress = func(p core.IngestProgress) {
					fmt.Fprintf(errOut, "\rembedding %s: %d/%d chunks", p.Doc, p.Embedded, p.ToEmbed)
				}
			}
			stats, err := kb.Ingest(ctx, conn, opts)
			if opts.OnProgress != nil {
				fmt.Fprintln(cmd.ErrOrStderr()) // end the in-place progress line
			}
			if err != nil {
				return err
			}
			out := cmd.OutOrStdout()
			verb, delLabel := "ingested", "deleted"
			if dryRun {
				verb, delLabel = "dry run (nothing written)", "would-delete"
			}
			fmt.Fprintf(out,
				"%s: %d docs, %d chunks (%d kept, %d queued, %d dropped, %d skipped, %d %s)\n",
				verb, stats.Docs, stats.Chunks, stats.Kept, stats.Queued, stats.Dropped, stats.Skipped, stats.Deleted, delLabel)
			return nil
		},
	}
	cmd.Flags().StringVar(&source, "source", "notion", "source type to import from (notion | slack | github | gdrive | linear | gitlab | jira | confluence | markdown)")
	cmd.Flags().StringVar(&path, "path", "", "root directory for the markdown source (overrides config)")
	cmd.Flags().StringVar(&project, "project", "", "project to scope imported documents to (omit for global)")
	cmd.Flags().BoolVar(&dryRun, "dry-run", false, "preview chunk/keep/drop counts without embedding or writing")
	return cmd
}

// buildConnector constructs the connector for a source type via the shared
// internal/connectors builder (#428), passing the CLI's OCR fallback. path is an
// optional targeted import (--path).

func buildConnector(ctx context.Context, kb *core.Core, cfg *config.Config, source, path string) (plugins.SourceConnector, error) {
	return connectors.Build(ctx, kb, cfg, source, path, ocrFunc(cfg))
}
