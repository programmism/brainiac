// Namespace commands: export, import, delete, handoff.

package main

import (
	"encoding/json"
	"fmt"
	"os"

	"github.com/spf13/cobra"

	"github.com/programmism/brainiac/internal/core"
)

func namespaceCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "namespace",
		Short: "Manage whole namespaces (delete, handoff)",
	}
	cmd.AddCommand(namespaceDeleteCmd(), namespaceHandoffCmd(), namespaceImportCmd())
	return cmd
}

func namespaceImportCmd() *cobra.Command {
	var inPath, project string
	cmd := &cobra.Command{
		Use:   "import",
		Short: "Restore a `brainiac export` JSON bundle into a namespace (nodes + edges + chunks)",
		RunE: func(cmd *cobra.Command, _ []string) error {
			if inPath == "" {
				return fmt.Errorf("--in is required")
			}
			data, err := os.ReadFile(inPath)
			if err != nil {
				return err
			}
			var exp core.NamespaceExport
			if err := json.Unmarshal(data, &exp); err != nil {
				return fmt.Errorf("parse export bundle: %w", err)
			}
			ctx := cmd.Context()
			cfg, pool, err := connect(ctx)
			if err != nil {
				return err
			}
			defer pool.Close()

			counts, err := buildCore(cfg, pool).ImportNamespace(ctx, &exp, project)
			if err != nil {
				return err
			}
			target := project
			if target == "" {
				target = exp.Namespace
			}
			fmt.Fprintf(cmd.OutOrStdout(), "imported into %q: %d node(s), %d edge(s), %d chunk(s)%s\n",
				target, counts.Nodes, counts.Edges, counts.Chunks,
				func() string {
					if counts.EdgesSkipped > 0 {
						return fmt.Sprintf(" (%d edge(s) skipped — endpoint not in bundle)", counts.EdgesSkipped)
					}
					return ""
				}())
			return nil
		},
	}
	cmd.Flags().StringVar(&inPath, "in", "", "path to the export JSON bundle")
	cmd.Flags().StringVar(&project, "project", "", "target namespace (default: the bundle's own)")
	return cmd
}

func namespaceDeleteCmd() *cobra.Command {
	var project string
	var yes bool
	cmd := &cobra.Command{
		Use:   "delete",
		Short: "Delete an entire namespace: its nodes, edges, and chunks (irreversible)",
		RunE: func(cmd *cobra.Command, _ []string) error {
			if project == "" {
				return fmt.Errorf("--project is required")
			}
			if !yes {
				return fmt.Errorf("refusing to delete namespace %q without --yes (this is irreversible)", project)
			}
			ctx := cmd.Context()
			cfg, pool, err := connect(ctx)
			if err != nil {
				return err
			}
			defer pool.Close()

			counts, err := buildCore(cfg, pool).DeleteNamespace(ctx, project)
			if err != nil {
				return err
			}
			fmt.Fprintf(cmd.OutOrStdout(), "deleted namespace %q: %d node(s), %d edge(s), %d chunk(s)\n",
				project, counts.Nodes, counts.Edges, counts.Chunks)
			return nil
		},
	}
	cmd.Flags().StringVar(&project, "project", "", "the project namespace to delete")
	cmd.Flags().BoolVar(&yes, "yes", false, "confirm the irreversible delete")
	return cmd
}

func namespaceHandoffCmd() *cobra.Command {
	var from, to string
	cmd := &cobra.Command{
		Use:   "handoff",
		Short: "Move a namespace's nodes and chunks to another (rename / ownership transfer); target must be empty",
		RunE: func(cmd *cobra.Command, _ []string) error {
			if from == "" || to == "" {
				return fmt.Errorf("--from and --to are required")
			}
			ctx := cmd.Context()
			cfg, pool, err := connect(ctx)
			if err != nil {
				return err
			}
			defer pool.Close()

			counts, err := buildCore(cfg, pool).HandoffNamespace(ctx, from, to)
			if err != nil {
				return err
			}
			fmt.Fprintf(cmd.OutOrStdout(), "handed off %q -> %q: %d node(s), %d chunk(s) moved\n",
				from, to, counts.Nodes, counts.Chunks)
			return nil
		},
	}
	cmd.Flags().StringVar(&from, "from", "", "the source namespace to move")
	cmd.Flags().StringVar(&to, "to", "", "the (empty) target namespace")
	return cmd
}

func exportCmd() *cobra.Command {
	var project, outPath string
	cmd := &cobra.Command{
		Use:   "export",
		Short: "Export one project namespace (nodes + edges + chunks) as portable JSON for backup or hand-off",
		RunE: func(cmd *cobra.Command, _ []string) error {
			if project == "" {
				return fmt.Errorf("--project is required")
			}
			ctx := cmd.Context()
			cfg, pool, err := connect(ctx)
			if err != nil {
				return err
			}
			defer pool.Close()

			exp, err := buildCore(cfg, pool).ExportNamespace(ctx, project)
			if err != nil {
				return err
			}
			out := cmd.OutOrStdout()
			var file *os.File
			if outPath != "" {
				f, err := os.Create(outPath)
				if err != nil {
					return err
				}
				file, out = f, f
			}
			enc := json.NewEncoder(out)
			enc.SetIndent("", "  ")
			encErr := enc.Encode(exp)
			if file != nil {
				// Surface a close error — for a write, a failed flush loses data.
				if cerr := file.Close(); cerr != nil && encErr == nil {
					encErr = cerr
				}
			}
			if encErr != nil {
				return encErr
			}
			if outPath != "" {
				fmt.Fprintf(cmd.ErrOrStderr(), "exported %s: %d node(s), %d edge(s), %d chunk(s) -> %s\n",
					project, len(exp.Nodes), len(exp.Edges), len(exp.Chunks), outPath)
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&project, "project", "", "the project namespace to export")
	cmd.Flags().StringVar(&outPath, "out", "", "write JSON to this file instead of stdout")
	return cmd
}
