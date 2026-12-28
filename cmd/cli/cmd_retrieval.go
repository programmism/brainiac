// Commands that read memory: search, recall, node.

package main

import (
	"fmt"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/programmism/brainiac/internal/core"
	"github.com/programmism/brainiac/internal/model"
)

func searchCmd() *cobra.Command {
	var k int
	var project string
	var includeCold bool
	cmd := &cobra.Command{
		Use:   "search [query...]",
		Short: "Semantic search over the memory",
		Args:  cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			cfg, pool, err := connect(ctx)
			if err != nil {
				return err
			}
			defer pool.Close()

			hits, err := buildCore(cfg, pool).Search(ctx, strings.Join(args, " "), k, project, includeCold)
			if err != nil {
				return err
			}
			out := cmd.OutOrStdout()
			if len(hits) == 0 {
				fmt.Fprintln(out, "no results")
				return nil
			}
			for _, h := range hits {
				fmt.Fprintf(out, "[%.3f]%s%s %s\n        %s\n", h.Distance, scopeTag(h.Scope), tierTag(h.Tier), h.SourceURI, oneline(h.Text))
			}
			return nil
		},
	}
	cmd.Flags().IntVar(&k, "k", core.DefaultSearchK, "maximum number of results")
	cmd.Flags().StringVar(&project, "project", "", "scope results to this project + global (omit to search all)")
	cmd.Flags().BoolVar(&includeCold, "include-cold", false, "also search the cold archive (slower, no index)")
	return cmd
}

// tierTag annotates a cold-tier hit so an operator sees it came from the archive;
// hot hits (the default) are unmarked.

func tierTag(t model.Tier) string {
	if t == model.TierCold {
		return " [cold]"
	}
	return ""
}

func recallCmd() *cobra.Command {
	var project string
	cmd := &cobra.Command{
		Use:   "recall [query...]",
		Short: "Recall the why/how behind a topic (chunks + graph, cited)",
		Args:  cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			cfg, pool, err := connect(ctx)
			if err != nil {
				return err
			}
			defer pool.Close()

			res, err := buildCore(cfg, pool).Recall(ctx, strings.Join(args, " "), project)
			if err != nil {
				return err
			}
			out := cmd.OutOrStdout()
			if res.ScopeFallback {
				fmt.Fprintf(out, "(no results in %s — showing global memory)\n", res.Scope)
			}
			if res.EdgesTruncated {
				fmt.Fprintln(out, "(the edge budget was spent; entities below say what was left out)")
			}
			if res.BytesTruncated {
				fmt.Fprintln(out, "(the answer was too large; the lowest-ranked items were dropped to fit)")
			}
			fmt.Fprintln(out, "nodes:")
			for _, n := range res.Nodes {
				fmt.Fprintf(out, "  %s", n.CanonicalName)
				if n.Type != "" {
					fmt.Fprintf(out, " [%s]", n.Type)
				}
				if len(n.Aliases) > 0 {
					fmt.Fprintf(out, " (aka: %s)", strings.Join(n.Aliases, ", "))
				}
				if n.EdgesOmitted > 0 {
					more := ""
					if n.EdgesOmittedIsFloor {
						more = "+"
					}
					fmt.Fprintf(out, " — %d relationship(s) shown, %d%s not", n.EdgesShown, n.EdgesOmitted, more)
				}
				fmt.Fprintln(out)
				if n.Summary != "" {
					fmt.Fprintf(out, "    %s\n", oneline(n.Summary))
				}
			}
			fmt.Fprintln(out, "edges:")
			for _, e := range res.Edges {
				fmt.Fprintf(out, "  %s -%s-> %s", e.FromName, e.Edge.Type, e.ToName)
				if e.Edge.Why != "" {
					fmt.Fprintf(out, " (why: %s)", e.Edge.Why)
				}
				if e.Edge.SourceURI != "" {
					fmt.Fprintf(out, " [%s]", e.Edge.SourceURI)
				}
				fmt.Fprintln(out)
			}
			fmt.Fprintln(out, "chunks:")
			for _, h := range res.Chunks {
				fmt.Fprintf(out, "  [%.3f]%s %s — %s\n", h.Distance, scopeTag(h.Scope), h.SourceURI, oneline(h.Text))
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&project, "project", "", "scope recall to this project + global (omit to recall all)")
	return cmd
}

func nodeCmd() *cobra.Command {
	var project, id, asOf string
	cmd := &cobra.Command{
		Use:   "node [canonical-name]",
		Short: "Look up one entity by name or id: its full record (aliases, type) + edges",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			var name string
			if len(args) == 1 {
				name = args[0]
			}
			if name == "" && id == "" {
				return fmt.Errorf("provide an entity name or --id")
			}
			ctx := cmd.Context()
			cfg, pool, err := connect(ctx)
			if err != nil {
				return err
			}
			defer pool.Close()

			kb := buildCore(cfg, pool)
			var det *core.NodeDetail
			if asOf != "" {
				t, perr := time.Parse("2006-01-02", asOf)
				if perr != nil {
					t, perr = time.Parse(time.RFC3339, asOf)
				}
				if perr != nil {
					return fmt.Errorf("--as-of must be YYYY-MM-DD or RFC3339")
				}
				det, err = kb.GetNodeAsOf(ctx, id, name, project, t)
			} else {
				det, err = kb.GetNode(ctx, id, name, project)
			}
			if err != nil {
				return err
			}
			out := cmd.OutOrStdout()
			if det == nil {
				fmt.Fprintln(out, "not found")
				return nil
			}
			n := det.Node
			fmt.Fprintf(out, "%s", n.CanonicalName)
			if n.Type != "" {
				fmt.Fprintf(out, " [%s]", n.Type)
			}
			fmt.Fprintln(out)
			if len(n.Aliases) > 0 {
				fmt.Fprintf(out, "  aliases: %s\n", strings.Join(n.Aliases, ", "))
			}
			if n.Summary != "" {
				fmt.Fprintf(out, "  summary: %s\n", n.Summary)
			}
			if n.Rollup != "" {
				fmt.Fprintf(out, "  rollup:  %s\n", n.Rollup)
			}
			fmt.Fprintf(out, "  id: %s  status: %s\n", n.ID, n.Status)
			fmt.Fprintln(out, "edges:")
			for _, e := range det.Edges {
				fmt.Fprintf(out, "  %s -%s-> %s", e.FromName, e.Edge.Type, e.ToName)
				if e.Edge.Why != "" {
					fmt.Fprintf(out, " (why: %s)", e.Edge.Why)
				}
				fmt.Fprintln(out)
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&project, "project", "", "scope the name lookup to this project, then global")
	cmd.Flags().StringVar(&id, "id", "", "look up by node id instead of name")
	cmd.Flags().StringVar(&asOf, "as-of", "", "show relationships as they stood at a past date (YYYY-MM-DD or RFC3339)")
	return cmd
}
