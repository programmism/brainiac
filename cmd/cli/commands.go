package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"net/http"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/programmism/brainiac/internal/core"
)

func healthCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "health",
		Short: "Check database and embedder connectivity",
		RunE: func(cmd *cobra.Command, _ []string) error {
			ctx := cmd.Context()
			cfg, pool, err := connect(ctx)
			if err != nil {
				return err
			}
			defer pool.Close()

			out := cmd.OutOrStdout()
			if err := pool.Ping(ctx); err != nil {
				fmt.Fprintf(out, "db:       ERROR (%v)\n", err)
			} else {
				fmt.Fprintln(out, "db:       ok")
			}
			if err := pingOllama(ctx, cfg.Embedding.BaseURL); err != nil {
				fmt.Fprintf(out, "embedder: unreachable (%v)\n", err)
			} else {
				fmt.Fprintln(out, "embedder: ok")
			}

			m, err := buildCore(cfg, pool).Health(ctx)
			if err != nil {
				return err
			}
			fmt.Fprintf(out, "chunks:   %d hot, %d cold\n", m.ChunksHot, m.ChunksCold)
			fmt.Fprintf(out, "nodes:    %d current, %d historical (%.1f%% historical)\n", m.Nodes, m.NodesHistorical, m.PercentNodesHistory)
			fmt.Fprintf(out, "edges:    %d current, %d historical (%.2f per node)\n", m.Edges, m.EdgesHistorical, m.EdgesPerNode)
			return nil
		},
	}
}

func evalCmd() *cobra.Command {
	var goldenPath string
	var k int
	var minRecall float64
	cmd := &cobra.Command{
		Use:   "eval",
		Short: "Evaluate Recall against golden source, graph, and empty-bundle expectations",
		RunE: func(cmd *cobra.Command, _ []string) error {
			ctx := cmd.Context()
			data, err := os.ReadFile(goldenPath) //nolint:gosec // operator-provided path
			if err != nil {
				return err
			}
			var golden []core.GoldenQuery
			if err := json.Unmarshal(data, &golden); err != nil {
				return fmt.Errorf("parse %s: %w", goldenPath, err)
			}
			cfg, pool, err := connect(ctx)
			if err != nil {
				return err
			}
			defer pool.Close()

			res, err := buildCore(cfg, pool).Eval(ctx, golden, k)
			if err != nil {
				return err
			}
			printEvalResult(cmd.OutOrStdout(), res)
			// An entity admitted to a bundle and shown none of its relationships
			// is wrong for every query, so it fails the run on its own — no flag
			// to opt in, unlike the recall floor below.
			if res.StarvedQueries > 0 {
				return fmt.Errorf("%d quer(ies) returned an entity with relationships and showed none of them", res.StarvedQueries)
			}
			// --min-recall turns eval into a gate (CI regression guard, #216): a
			// non-zero exit below the floor fails the job.
			if minRecall > 0 && res.RecallAtK < minRecall {
				return fmt.Errorf("recall@%d %.1f%% is below the floor %.1f%%", res.K, res.RecallAtK*100, minRecall*100)
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&goldenPath, "golden", "eval/golden.json", "path to the golden query set JSON")
	cmd.Flags().IntVar(&k, "k", core.DefaultEvalK, "recall@k cutoff")
	cmd.Flags().Float64Var(&minRecall, "min-recall", 0, "fail (non-zero exit) if recall@k is below this fraction (0 disables the gate)")
	return cmd
}

func printEvalResult(out io.Writer, res *core.EvalResult) {
	fmt.Fprintf(out, "recall@%d: %.1f%%  ·  mean source recall: %.1f%%  (%d source queries, %d total)\n",
		res.K, res.RecallAtK*100, res.MeanSourceRecall*100, res.SourceQueries, res.Queries)
	if res.Nodes.Expected+res.Edges.Expected > 0 {
		fmt.Fprintf(out, "graph recall: %d/%d nodes  ·  %d/%d edges\n",
			res.Nodes.Found, res.Nodes.Expected, res.Edges.Found, res.Edges.Expected)
	}
	if res.StarvedQueries > 0 {
		fmt.Fprintf(out, "entities shown none of their relationships: %d quer(ies)\n", res.StarvedQueries)
	}
	if res.Negatives.Queries > 0 {
		fmt.Fprintf(out, "empty bundles: %d/%d\n", res.Negatives.Empty, res.Negatives.Queries)
		for _, group := range slices.Sorted(maps.Keys(res.NegativeGroups)) {
			n := res.NegativeGroups[group]
			fmt.Fprintf(out, "  %s: %d/%d\n", group, n.Empty, n.Queries)
		}
	}
	for _, comparison := range res.DistanceComparisons {
		group := comparison.NegativeGroup
		if group == "" {
			group = "ungrouped"
		}
		positive, negative := comparison.WeakPositives, comparison.Negatives
		fmt.Fprintf(out, "nearest %s, weak positives vs %s: %s vs %s",
			comparison.Lane, group, evalDistanceRange(positive), evalDistanceRange(negative))
		if comparison.AUC != nil {
			fmt.Fprintf(out, "  ·  AUC %.3f  ·  separation gap %+.4f", *comparison.AUC, *negative.Min-*positive.Max)
		}
		fmt.Fprintln(out)
	}
	for _, q := range res.PerQuery {
		mark := "MISS"
		if q.Passed() {
			mark = "ok  "
		}
		query := q.Query
		if len(q.StarvedNodes) > 0 {
			query += fmt.Sprintf("  (shown no relationships: %s)", strings.Join(q.StarvedNodes, ", "))
		}
		if q.IdentifierTokens > 0 {
			query += fmt.Sprintf("  (identifier lookup: %d tokens, %d node candidates)", q.IdentifierTokens, q.IdentifierCandidates)
		}
		if q.ExpectedEmpty {
			fmt.Fprintf(out, "  [%s] expected empty, got %d chunks, %d nodes, %d edges  %s\n",
				mark, q.ReturnedChunks, q.ReturnedNodes, q.ReturnedEdges, query)
			continue
		}
		if q.Nodes.Expected+q.Edges.Expected > 0 {
			fmt.Fprintf(out, "  [%s] %d/%d sources, %d/%d nodes, %d/%d edges  %s\n",
				mark, q.Found, q.Expected, q.Nodes.Found, q.Nodes.Expected, q.Edges.Found, q.Edges.Expected, query)
		} else {
			fmt.Fprintf(out, "  [%s] %d/%d  %s\n", mark, q.Found, q.Expected, query)
		}
	}
}

func evalDistanceRange(r core.EvalDistanceRange) string {
	if r.Measured == 0 {
		return fmt.Sprintf("0/%d measured", r.Queries)
	}
	return fmt.Sprintf("[%.4f, %.4f] (%d/%d measured)", *r.Min, *r.Max, r.Measured, r.Queries)
}

// --- helpers ---

// scopeTag renders a result's scope as a space-prefixed tag for CLI output,
// shown only when the result is project-scoped (global is the unmarked default)
// so provenance is visible without cluttering the common case (#143).
func scopeTag(scope string) string {
	if scope == "" || scope == "global" {
		return ""
	}
	return " [" + scope + "]"
}

func oneline(s string) string {
	s = strings.ReplaceAll(strings.TrimSpace(s), "\n", " ")
	if len(s) > 100 {
		return s[:97] + "..."
	}
	return s
}

func pingOllama(ctx context.Context, baseURL string) error {
	if baseURL == "" {
		return fmt.Errorf("no embedder base url configured")
	}
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimRight(baseURL, "/")+"/api/tags", nil)
	if err != nil {
		return err
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("status %d", resp.StatusCode)
	}
	return nil
}
