// Pair-review commands: list near pairs, and decide about one.

package main

import (
	"fmt"

	"github.com/spf13/cobra"

	"github.com/programmism/brainiac/internal/core"
)

func pairsCmd() *cobra.Command {
	var limit int
	var maxDist float64
	cmd := &cobra.Command{
		Use:   "pairs",
		Short: "Entity pairs that sit close together with no recorded relationship",
		Long: "Lists near pairs nobody has linked and nobody has decided about, nearest first.\n" +
			"Each is a question, not a finding: the distance says the two are similar, nothing more.\n" +
			"Decide one with `kb review-pair`.",
		RunE: func(cmd *cobra.Command, _ []string) error {
			ctx := cmd.Context()
			cfg, pool, err := connect(ctx)
			if err != nil {
				return err
			}
			defer pool.Close()

			pairs, err := buildCore(cfg, pool).NeighborQueue(ctx, limit, maxDist)
			if err != nil {
				return err
			}
			out := cmd.OutOrStdout()
			fmt.Fprintf(out, "pairs awaiting review: %d\n", len(pairs))
			for _, p := range pairs {
				fmt.Fprintf(out, "  - %.4f  %s (%s)  ~  %s (%s)\n", p.Distance, p.AName, p.AID, p.BName, p.BID)
			}
			return nil
		},
	}
	cmd.Flags().IntVar(&limit, "limit", 0, "how many pairs to list (default 50)")
	cmd.Flags().Float64Var(&maxDist, "max-distance", 0, "cosine cutoff; omit for the default, which awaits wider validation")
	return cmd
}

func reviewPairCmd() *cobra.Command {
	var in core.PairReviewInput
	var confidence float64
	cmd := &cobra.Command{
		Use:   "review-pair",
		Short: "Decide about a near pair: merge, dismiss, contradicts or link",
		RunE: func(cmd *cobra.Command, _ []string) error {
			ctx := cmd.Context()
			cfg, pool, err := connect(ctx)
			if err != nil {
				return err
			}
			defer pool.Close()

			if cmd.Flags().Changed("confidence") {
				in.Confidence = &confidence
			}
			if err := buildCore(cfg, pool).ReviewPair(ctx, in); err != nil {
				return err
			}
			fmt.Fprintf(cmd.OutOrStdout(), "recorded %s for %s / %s\n", in.Outcome, in.AID, in.BID)
			return nil
		},
	}
	cmd.Flags().StringVar(&in.AID, "a", "", "one entity of the pair")
	cmd.Flags().StringVar(&in.BID, "b", "", "the other entity")
	cmd.Flags().StringVar(&in.Outcome, "outcome", "", "merge | dismiss | contradicts | link")
	cmd.Flags().StringVar(&in.Why, "why", "", "required for every outcome")
	cmd.Flags().StringVar(&in.Author, "author", "", "who decided")
	cmd.Flags().StringVar(&in.KeepID, "keep", "", "for merge: which of the two survives")
	cmd.Flags().StringVar(&in.Type, "type", "", "for link: the relationship type")
	cmd.Flags().Float64Var(&confidence, "confidence", 0, "for link or contradicts: how sure you are, 0..1")
	return cmd
}

func dismissSplitCmd() *cobra.Command {
	var nodeID, why, author string
	cmd := &cobra.Command{
		Use:   "dismiss-split",
		Short: "Answer a split candidate: this node is one entity",
		Long: "Records that the relationships repeating on a node are its own, not two entities'.\n" +
			"Nothing in the graph changes. The node stops being listed for the types it repeats\n" +
			"today, and returns only if a type it has never repeated starts to.",
		RunE: func(cmd *cobra.Command, _ []string) error {
			ctx := cmd.Context()
			cfg, pool, err := connect(ctx)
			if err != nil {
				return err
			}
			defer pool.Close()

			if err := buildCore(cfg, pool).DismissSplit(ctx, nodeID, why, author); err != nil {
				return err
			}
			fmt.Fprintf(cmd.OutOrStdout(), "%s is one entity; the report stops asking\n", nodeID)
			return nil
		},
	}
	cmd.Flags().StringVar(&nodeID, "node", "", "the node the report listed")
	cmd.Flags().StringVar(&why, "why", "", "required: why the repeated relationships are one entity's")
	cmd.Flags().StringVar(&author, "author", "", "who decided")
	return cmd
}
