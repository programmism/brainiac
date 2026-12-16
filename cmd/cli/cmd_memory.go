// Commands that write memory: remember, link, disambiguate, supersede, rollup.

package main

import (
	"fmt"
	"time"

	"github.com/spf13/cobra"

	"github.com/programmism/brainiac/internal/core"
	"github.com/programmism/brainiac/internal/model"
)

func rememberCmd() *cobra.Command {
	var typ, summary, project string
	var aliases, discs []string
	cmd := &cobra.Command{
		Use:   "remember [canonical-name]",
		Short: "Upsert an entity (node) with dedup check",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			cfg, pool, err := connect(ctx)
			if err != nil {
				return err
			}
			defer pool.Close()

			disc, err := parseDiscs(discs)
			if err != nil {
				return err
			}
			r, err := buildCore(cfg, pool).Remember(ctx, core.RememberInput{
				CanonicalName: args[0], Type: typ, Aliases: aliases, Summary: summary,
				Discriminators: core.Discriminators(project, disc),
			})
			if err != nil {
				return err
			}
			out := cmd.OutOrStdout()
			verb := "matched existing"
			if r.Created {
				verb = "created"
			}
			fmt.Fprintf(out, "%s %s (id=%s)\n", verb, r.Node.CanonicalName, r.Node.ID)
			for _, d := range r.Duplicates {
				fmt.Fprintf(out, "  duplicate? %s (%s, id=%s", d.Node.CanonicalName, d.Reason, d.Node.ID)
				if d.Reason == "semantic" {
					fmt.Fprintf(out, ", dist=%.3f", d.Distance)
				}
				fmt.Fprintln(out, ")")
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&typ, "type", "", "node type (service, datastore, decision, ...)")
	cmd.Flags().StringVar(&summary, "summary", "", "short description; stored, returned on recall/node, and embedded for semantic dedup")
	cmd.Flags().StringArrayVar(&aliases, "alias", nil, "alternative surface form (repeatable)")
	cmd.Flags().StringVar(&project, "project", "", "project this entity belongs to (scopes identity; omit for global)")
	cmd.Flags().StringArrayVar(&discs, "disc", nil, "extra identity axis key=value (repeatable, e.g. --disc env=prod)")
	return cmd
}

func linkCmd() *cobra.Command {
	var from, typ, to, why, source, author, project, assertedFlag string
	var discs []string
	cmd := &cobra.Command{
		Use:   "link",
		Short: "Record a relationship (edge) with rationale and provenance",
		RunE: func(cmd *cobra.Command, _ []string) error {
			ctx := cmd.Context()
			cfg, pool, err := connect(ctx)
			if err != nil {
				return err
			}
			defer pool.Close()

			disc, err := parseDiscs(discs)
			if err != nil {
				return err
			}
			var assertedAt time.Time
			if assertedFlag != "" {
				if assertedAt, err = time.Parse(time.RFC3339, assertedFlag); err != nil {
					return fmt.Errorf("--asserted-at must be RFC 3339: %w", err)
				}
			}
			edge, err := buildCore(cfg, pool).Link(ctx, core.LinkInput{
				From: from, Type: typ, To: to, Why: why, SourceURI: source, Author: author,
				AssertedAt:     assertedAt,
				Discriminators: core.Discriminators(project, disc),
			})
			if err != nil {
				return err
			}
			fmt.Fprintf(cmd.OutOrStdout(), "linked %s -%s-> %s (edge=%s)\n", from, typ, to, edge.ID)
			return nil
		},
	}
	cmd.Flags().StringVar(&from, "from", "", "source entity canonical name")
	cmd.Flags().StringVar(&typ, "type", "", "relationship type (writes_to, depends_on, part_of, ...; any other type is accepted)")
	cmd.Flags().StringVar(&to, "to", "", "target entity canonical name")
	cmd.Flags().StringVar(&why, "why", "", "the rationale")
	cmd.Flags().StringVar(&source, "source", "", "provenance URI")
	cmd.Flags().StringVar(&author, "author", "", "who recorded this")
	cmd.Flags().StringVar(&assertedFlag, "asserted-at", "", "when the claim was made (RFC 3339); defaults to now")
	cmd.Flags().StringVar(&project, "project", "", "project both endpoints belong to (scopes identity; omit for global)")
	cmd.Flags().StringArrayVar(&discs, "disc", nil, "extra identity axis key=value (repeatable, e.g. --disc env=prod)")
	_ = cmd.MarkFlagRequired("from")
	_ = cmd.MarkFlagRequired("type")
	_ = cmd.MarkFlagRequired("to")
	return cmd
}

func disambiguateCmd() *cobra.Command {
	var project string
	var discs []string
	cmd := &cobra.Command{
		Use:   "disambiguate [node-id]",
		Short: "Re-scope an existing entity by adding identity axes (e.g. --disc env=prod)",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			cfg, pool, err := connect(ctx)
			if err != nil {
				return err
			}
			defer pool.Close()

			disc, err := parseDiscs(discs)
			if err != nil {
				return err
			}
			node, err := buildCore(cfg, pool).Disambiguate(ctx, args[0], core.Discriminators(project, disc))
			if err != nil {
				return err
			}
			fmt.Fprintf(cmd.OutOrStdout(), "re-scoped %s to %q\n", node.CanonicalName, model.ScopeKey(node.Discriminators))
			return nil
		},
	}
	cmd.Flags().StringVar(&project, "project", "", "project axis to add")
	cmd.Flags().StringArrayVar(&discs, "disc", nil, "identity axis key=value to add (repeatable, e.g. --disc env=prod)")
	return cmd
}

func supersedeCmd() *cobra.Command {
	var oldID, newID, why, author string
	cmd := &cobra.Command{
		Use:   "supersede",
		Short: "Mark that a new node replaces an old one (kept as historical)",
		RunE: func(cmd *cobra.Command, _ []string) error {
			ctx := cmd.Context()
			cfg, pool, err := connect(ctx)
			if err != nil {
				return err
			}
			defer pool.Close()

			if err := buildCore(cfg, pool).Supersede(ctx, oldID, newID, why, author); err != nil {
				return err
			}
			fmt.Fprintln(cmd.OutOrStdout(), "superseded")
			return nil
		},
	}
	cmd.Flags().StringVar(&oldID, "old", "", "id of the node being replaced")
	cmd.Flags().StringVar(&newID, "new", "", "id of the replacement node")
	cmd.Flags().StringVar(&why, "why", "", "why the change was made")
	cmd.Flags().StringVar(&author, "author", "", "who recorded this")
	_ = cmd.MarkFlagRequired("old")
	_ = cmd.MarkFlagRequired("new")
	return cmd
}

func rollupCmd() *cobra.Command {
	var id, name, textFlag, project string
	cmd := &cobra.Command{
		Use:   "rollup [canonical-name]",
		Short: "Record a 'current state of X' summary on a hub entity (by name or --id)",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if len(args) == 1 {
				name = args[0]
			}
			if name == "" && id == "" {
				return fmt.Errorf("provide an entity name or --id")
			}
			if textFlag == "" {
				return fmt.Errorf("--text is required")
			}
			ctx := cmd.Context()
			cfg, pool, err := connect(ctx)
			if err != nil {
				return err
			}
			defer pool.Close()
			kb := buildCore(cfg, pool)

			if id == "" {
				det, err := kb.GetNode(ctx, "", name, project)
				if err != nil {
					return err
				}
				if det == nil {
					return fmt.Errorf("no entity %q", name)
				}
				id = det.Node.ID
			}
			node, err := kb.Rollup(ctx, id, textFlag)
			if err != nil {
				return err
			}
			fmt.Fprintf(cmd.OutOrStdout(), "rolled up %s\n", node.CanonicalName)
			return nil
		},
	}
	cmd.Flags().StringVar(&id, "id", "", "the entity's node id (alternative to name)")
	cmd.Flags().StringVar(&textFlag, "text", "", "the current-state synthesis to record")
	cmd.Flags().StringVar(&project, "project", "", "scope the name lookup to this project, then global")
	return cmd
}
