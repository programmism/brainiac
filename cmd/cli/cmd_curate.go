// Curation commands: the librarian pass and the verbs that apply it.

package main

import (
	"fmt"
	"strings"

	"github.com/spf13/cobra"
)

func consolidateCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "consolidate",
		Short: "Run the librarian pass and print review candidates",
		RunE: func(cmd *cobra.Command, _ []string) error {
			ctx := cmd.Context()
			cfg, pool, err := connect(ctx)
			if err != nil {
				return err
			}
			defer pool.Close()

			rep, err := buildCore(cfg, pool).Consolidate(ctx, true)
			if err != nil {
				return err
			}
			out := cmd.OutOrStdout()
			fmt.Fprintf(out, "merge candidates (%d groups):\n", len(rep.MergeGroups))
			for _, g := range rep.MergeGroups {
				names := make([]string, 0, len(g))
				for _, n := range g {
					names = append(names, fmt.Sprintf("%s (%s)", n.CanonicalName, n.ID))
				}
				fmt.Fprintf(out, "  - %s\n", strings.Join(names, "  ↔  "))
			}
			fmt.Fprintf(out, "cross-scope duplicates (%d groups, report only):\n", len(rep.CrossScopeDuplicates))
			for _, group := range rep.CrossScopeDuplicates {
				for _, node := range group.Nodes {
					scope := node.Scope
					if scope == "" {
						scope = "global"
					}
					fmt.Fprintf(out, "  - %s [%s] (%s)\n", node.Name, scope, node.ID)
				}
				fmt.Fprintln(out)
			}
			fmt.Fprintf(out, "split candidates (%d — contradictory facts, maybe two entities):\n", len(rep.Splits))
			for _, s := range rep.Splits {
				fmt.Fprintf(out, "  - %s (%s)\n", s.Node.CanonicalName, s.Node.ID)
				for _, e := range s.Edges {
					fmt.Fprintf(out, "      edge %s: -%s-> %s\n", e.Edge.ID, e.Edge.Type, e.ToName)
				}
			}
			fmt.Fprintf(out, "conflicts (%d — retire the losing edge with `kb retire-edge <id>`):\n", len(rep.Conflicts))
			for _, c := range rep.Conflicts {
				fmt.Fprintf(out, "  - %s -%s-> %s (%s)  vs  %s (%s)\n", c.From, c.Type, c.ToA, c.EdgeA, c.ToB, c.EdgeB)
			}
			fmt.Fprintf(out, "stale edges: %d\n", len(rep.Stale))
			fmt.Fprintf(out, "rollup candidates (%d):\n", len(rep.Rollups))
			for _, r := range rep.Rollups {
				fmt.Fprintf(out, "  - %s (%d edges)\n", r.Name, r.EdgeCount)
			}
			fmt.Fprintf(out, "aging edges (%d — not confirmed in a long time; `kb confirm <id>` or `kb retire-edge <id>`):\n", len(rep.Aging))
			for _, e := range rep.Aging {
				fmt.Fprintf(out, "  - %s: -%s-> (edge %s)\n", e.FromID, e.Type, e.ID)
			}
			fmt.Fprintf(out, "orphan nodes (%d — no current edges; link or delete):\n", len(rep.Orphans))
			for _, n := range rep.Orphans {
				fmt.Fprintf(out, "  - %s (%s)\n", n.CanonicalName, n.ID)
			}
			return nil
		},
	}
}

func mergeCmd() *cobra.Command {
	var keep, drop string
	cmd := &cobra.Command{
		Use:   "merge",
		Short: "Merge a duplicate node into a keeper (reversible)",
		RunE: func(cmd *cobra.Command, _ []string) error {
			ctx := cmd.Context()
			cfg, pool, err := connect(ctx)
			if err != nil {
				return err
			}
			defer pool.Close()

			if err := buildCore(cfg, pool).ApplyMerge(ctx, keep, drop); err != nil {
				return err
			}
			fmt.Fprintf(cmd.OutOrStdout(), "merged %s into %s\n", drop, keep)
			return nil
		},
	}
	cmd.Flags().StringVar(&keep, "keep", "", "id of the node to keep")
	cmd.Flags().StringVar(&drop, "drop", "", "id of the duplicate node to fold in")
	_ = cmd.MarkFlagRequired("keep")
	_ = cmd.MarkFlagRequired("drop")
	return cmd
}

func retireEdgeCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "retire-edge [edge-id]",
		Short: "Retire an edge (mark historical) to resolve a conflict — reversible via recall history",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			cfg, pool, err := connect(ctx)
			if err != nil {
				return err
			}
			defer pool.Close()

			if err := buildCore(cfg, pool).RetireEdge(ctx, args[0]); err != nil {
				return err
			}
			fmt.Fprintf(cmd.OutOrStdout(), "retired edge %s\n", args[0])
			return nil
		},
	}
}

func confirmCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "confirm [edge-id]",
		Short: "Confirm an edge is still valid: clears its stale flag and refreshes last_confirmed_at",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			cfg, pool, err := connect(ctx)
			if err != nil {
				return err
			}
			defer pool.Close()
			if err := buildCore(cfg, pool).Confirm(ctx, args[0]); err != nil {
				return err
			}
			fmt.Fprintf(cmd.OutOrStdout(), "confirmed edge %s\n", args[0])
			return nil
		},
	}
}

func flagStaleCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "flag-stale [edge-id]",
		Short: "Flag an edge as possibly stale, for review (reversible via confirm)",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			cfg, pool, err := connect(ctx)
			if err != nil {
				return err
			}
			defer pool.Close()
			if err := buildCore(cfg, pool).FlagStale(ctx, args[0]); err != nil {
				return err
			}
			fmt.Fprintf(cmd.OutOrStdout(), "flagged edge %s stale\n", args[0])
			return nil
		},
	}
}

func splitCmd() *cobra.Command {
	var node, axis string
	var routes []string
	cmd := &cobra.Command{
		Use:   "split",
		Short: "Split a conflated node into scoped children, routing its edges (reversible)",
		Long: "Separate one node that conflates two entities into children along a new axis.\n" +
			"Route each edge to a value:  kb split --node <id> --axis env --route <edgeId>=prod --route <edgeId>=staging\n" +
			"Edge ids come from `kb consolidate` split candidates.",
		RunE: func(cmd *cobra.Command, _ []string) error {
			ctx := cmd.Context()
			cfg, pool, err := connect(ctx)
			if err != nil {
				return err
			}
			defer pool.Close()

			routeMap, err := parseRoutes(routes)
			if err != nil {
				return err
			}
			res, err := buildCore(cfg, pool).Split(ctx, node, axis, routeMap)
			if err != nil {
				return err
			}
			out := cmd.OutOrStdout()
			for _, ch := range res.Children {
				fmt.Fprintf(out, "%s{%s=%s} ← %d edge(s) [%s]\n", ch.Node.CanonicalName, axis, ch.Value, ch.Edges, ch.Node.ID)
			}
			if res.ParentRetired {
				fmt.Fprintln(out, "parent retired (no edges left)")
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&node, "node", "", "id of the node to split")
	cmd.Flags().StringVar(&axis, "axis", "", "discriminator axis to introduce (e.g. env)")
	cmd.Flags().StringArrayVar(&routes, "route", nil, "edgeId=value (repeatable) — which axis value each edge belongs to")
	_ = cmd.MarkFlagRequired("node")
	_ = cmd.MarkFlagRequired("axis")
	return cmd
}
