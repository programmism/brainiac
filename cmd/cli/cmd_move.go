// move — relocate one entity to another project, or into the global pool (#483).

package main

import (
	"fmt"

	"github.com/spf13/cobra"

	"github.com/programmism/brainiac/internal/core"
	"github.com/programmism/brainiac/internal/model"
)

func moveCmd() *cobra.Command {
	var to string
	var global bool
	cmd := &cobra.Command{
		Use:   "move [node-id]",
		Short: "Move an entity to another project (--to NAME) or into the global pool (--global)",
		Long: "Move an entity saved under the wrong project. Its relationships follow it.\n" +
			"Refuses when the target already holds an entity of that name: a move relocates\n" +
			"one entity, it never folds two. Operator-only.",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			cfg, pool, err := connect(ctx)
			if err != nil {
				return err
			}
			defer pool.Close()

			res, err := buildCore(cfg, pool).MoveNode(ctx, args[0], core.MoveTarget{Project: to, Global: global})
			if err != nil {
				return err
			}
			out := cmd.OutOrStdout()
			if !res.Moved {
				fmt.Fprintf(out, "%s is already in %s — nothing moved\n", res.Node.CanonicalName, core.Where(res.To))
				return nil
			}
			fmt.Fprintf(out, "moved %s from %s to %s (scope %q)\n",
				res.Node.CanonicalName, core.Where(res.From), core.Where(res.To),
				model.ScopeKey(res.Node.Discriminators))
			if res.CrossingEdges > 0 {
				fmt.Fprintf(out, "  %d relationship(s) now cross a project boundary\n", res.CrossingEdges)
			}
			for _, p := range res.SameNameElsewhere {
				fmt.Fprintf(out, "  the same name also lives in %s\n", core.Where(p))
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&to, "to", "", "project to move the entity to")
	cmd.Flags().BoolVar(&global, "global", false, "move the entity into the global pool")
	return cmd
}
