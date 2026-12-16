// The cross-scope queue: same-named entities in different project scopes.

package main

import (
	"fmt"

	"github.com/spf13/cobra"
)

func crossScopeCmd() *cobra.Command {
	var limit int
	cmd := &cobra.Command{
		Use:   "cross-scope",
		Short: "Same-named entities living in different project scopes",
		Long: "Lists cross-scope pairs nobody has decided about. One of them may be a copy a\n" +
			"project made of a shared entity, or they may be two entities that happen to share\n" +
			"a name. Decide one with `kb review-pair`: a merge across scopes needs one side to\n" +
			"be global, and the survivor is always named.",
		RunE: func(cmd *cobra.Command, _ []string) error {
			ctx := cmd.Context()
			cfg, pool, err := connect(ctx)
			if err != nil {
				return err
			}
			defer pool.Close()

			pairs, err := buildCore(cfg, pool).CrossScopeQueue(ctx, limit)
			if err != nil {
				return err
			}
			out := cmd.OutOrStdout()
			fmt.Fprintf(out, "cross-scope pairs awaiting review: %d\n", len(pairs))
			for _, p := range pairs {
				fmt.Fprintf(out, "  - %s [%s] (%s)  ~  %s [%s] (%s)\n",
					p.AName, scopeLabel(p.AScope), p.AID, p.BName, scopeLabel(p.BScope), p.BID)
			}
			return nil
		},
	}
	cmd.Flags().IntVar(&limit, "limit", 0, "how many pairs to list (default 50)")
	return cmd
}

// scopeLabel names the global pool, which stores an empty scope key.
func scopeLabel(scope string) string {
	if scope == "" {
		return "global"
	}
	return scope
}
