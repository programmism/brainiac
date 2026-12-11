// Maintenance commands: migrations, sweeps, compaction, reindex, reembed.

package main

import (
	"fmt"

	"github.com/spf13/cobra"

	"github.com/programmism/brainiac/internal/store"
)

func migrateCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "migrate",
		Short: "Apply pending database migrations",
		RunE: func(cmd *cobra.Command, _ []string) error {
			ctx := cmd.Context()
			_, pool, err := connect(ctx)
			if err != nil {
				return err
			}
			defer pool.Close()
			if err := store.Migrate(ctx, pool); err != nil {
				return err
			}
			fmt.Fprintln(cmd.OutOrStdout(), "migrations applied")
			return nil
		},
	}
}

func sweepRetentionCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "sweep-retention",
		Short: "Hard-delete historical rows older than retention.max_age (#363)",
		Long: "Purges superseded (historical) nodes/edges older than retention.max_age\n" +
			"(env RETENTION_MAX_AGE), bounding the keep-everything churn. Current rows are\n" +
			"never touched; a historical node still referenced by an edge is kept until its\n" +
			"edges age out. No-op unless max_age is configured. Run periodically (cron).",
		RunE: func(cmd *cobra.Command, _ []string) error {
			ctx := cmd.Context()
			cfg, pool, err := connect(ctx)
			if err != nil {
				return err
			}
			defer pool.Close()
			out := cmd.OutOrStdout()
			maxAge := cfg.MaxAgeDuration()
			if maxAge <= 0 {
				fmt.Fprintln(out, "sweep-retention: retention.max_age not set — nothing to do")
				return nil
			}
			counts, err := buildCore(cfg, pool).SweepRetention(ctx, maxAge)
			if err != nil {
				return err
			}
			fmt.Fprintf(out, "sweep-retention: purged %d historical node(s) + %d edge(s) older than %s\n",
				counts.Nodes, counts.Edges, maxAge)
			return nil
		},
	}
}

func sweepTiersCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "sweep-tiers",
		Short: "Archive hot chunks older than tiering.max_hot_age to the cold tier (#231)",
		Long: "Demotes hot chunks older than tiering.max_hot_age (env TIERING_MAX_HOT_AGE)\n" +
			"to the cold archive, keeping the hot vector index within RAM. Cold chunks keep\n" +
			"their text + embedding (out of the default search path, re-promotable). No-op\n" +
			"unless max_hot_age is configured. Run periodically (cron) on a large KB.",
		RunE: func(cmd *cobra.Command, _ []string) error {
			ctx := cmd.Context()
			cfg, pool, err := connect(ctx)
			if err != nil {
				return err
			}
			defer pool.Close()
			out := cmd.OutOrStdout()
			maxAge := cfg.MaxHotAgeDuration()
			if maxAge <= 0 {
				fmt.Fprintln(out, "sweep-tiers: tiering.max_hot_age not set — nothing to do")
				return nil
			}
			n, err := buildCore(cfg, pool).SweepColdTier(ctx, maxAge)
			if err != nil {
				return err
			}
			fmt.Fprintf(out, "sweep-tiers: demoted %d hot chunk(s) older than %s to cold\n", n, maxAge)
			return nil
		},
	}
}

func compactCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "compact",
		Short: "Reclaim historical-row bloat (VACUUM ANALYZE) and report the current/historical split (#385)",
		Long: "Reports how much of the graph is current vs historical, then runs a plain\n" +
			"VACUUM (ANALYZE) on chunks/nodes/edges to reclaim the dead-tuple space left by\n" +
			"superseded rows and refresh planner stats. Non-blocking (not VACUUM FULL) —\n" +
			"search keeps serving. Good to run after `sweep-retention`. For a very large\n" +
			"historical tail, true current/historical table partitioning is a heavier,\n" +
			"maintenance-window operation tracked separately.",
		RunE: func(cmd *cobra.Command, _ []string) error {
			ctx := cmd.Context()
			cfg, pool, err := connect(ctx)
			if err != nil {
				return err
			}
			defer pool.Close()
			out := cmd.OutOrStdout()
			m, err := buildCore(cfg, pool).Health(ctx)
			if err != nil {
				return err
			}
			fmt.Fprintf(out, "nodes: %d current, %d historical (%.0f%% history)\n", m.Nodes, m.NodesHistorical, m.PercentNodesHistory)
			fmt.Fprintf(out, "edges: %d current, %d historical, %d stale\n", m.Edges, m.EdgesHistorical, m.EdgesStale)
			fmt.Fprintln(out, "compact: VACUUM (ANALYZE) chunks, nodes, edges…")
			if err := store.VacuumAnalyze(ctx, pool); err != nil {
				return err
			}
			fmt.Fprintln(out, "compact: done")
			return nil
		},
	}
}

func reindexCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "reindex",
		Short: "Rebuild the HNSW vector indexes with the configured build params (#233)",
		Long: "Rebuilds the chunk + node HNSW indexes online (CREATE INDEX CONCURRENTLY →\n" +
			"drop → rename) using index.hnsw_m / index.hnsw_ef_construction (env HNSW_M /\n" +
			"HNSW_EF_CONSTRUCTION). Search keeps serving throughout. Run this after raising\n" +
			"the params ahead of a large tier; on a big table it can take a while.",
		RunE: func(cmd *cobra.Command, _ []string) error {
			ctx := cmd.Context()
			cfg, pool, err := connect(ctx)
			if err != nil {
				return err
			}
			defer pool.Close()
			out := cmd.OutOrStdout()
			fmt.Fprintf(out, "reindex: rebuilding HNSW indexes with m=%d, ef_construction=%d…\n",
				cfg.Index.HNSWM, cfg.Index.HNSWEfConstruction)
			if err := store.ReindexHNSW(ctx, pool, cfg.Index.HNSWM, cfg.Index.HNSWEfConstruction); err != nil {
				return err
			}
			fmt.Fprintln(out, "reindex: done")
			return nil
		},
	}
}

func reembedCmd() *cobra.Command {
	var nodes bool
	cmd := &cobra.Command{
		Use:   "reembed",
		Short: "Re-embed chunks or node names and summaries from stored text",
		RunE: func(cmd *cobra.Command, _ []string) error {
			ctx := cmd.Context()
			cfg, pool, err := connect(ctx)
			if err != nil {
				return err
			}
			defer pool.Close()

			c := buildCore(cfg, pool)
			if nodes {
				out := cmd.OutOrStdout()
				names, err := c.ReembedNodeNames(ctx)
				if err != nil {
					return fmt.Errorf("re-embed node names stopped after %d updates: %w", names, err)
				}
				fmt.Fprintf(out, "re-embedded %d node names\n", names)
				n, err := c.ReembedNodes(ctx)
				if err != nil {
					return fmt.Errorf("re-embed node summaries stopped after %d updates: %w", n, err)
				}
				fmt.Fprintf(out, "re-embedded %d node summaries\n", n)
				return nil
			}

			n, err := c.Reembed(ctx)
			if err != nil {
				return err
			}
			fmt.Fprintf(cmd.OutOrStdout(), "re-embedded %d chunks\n", n)
			return nil
		},
	}
	cmd.Flags().BoolVar(&nodes, "nodes", false, "Re-embed node names and stored summaries")
	return cmd
}
