// Browsing the memory: list the entities instead of searching for them (#489).

package main

import (
	"fmt"

	"github.com/programmism/brainiac/internal/core"
	"github.com/spf13/cobra"
)

func nodesCmd() *cobra.Command {
	var project, typ, name, cursor string
	var limit int
	cmd := &cobra.Command{
		Use:   "nodes",
		Short: "List entities: what is in the memory, newest first, no query needed",
		Long: "Lists the entities themselves rather than searching them. Narrow with\n" +
			"--project (that project plus global), --type and --name (a substring of the\n" +
			"canonical name or an alias, case ignored). A page ends with the cursor for\n" +
			"the next one; pass it back with --cursor.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			ctx := cmd.Context()
			cfg, pool, err := connect(ctx)
			if err != nil {
				return err
			}
			defer pool.Close()

			list, err := buildCore(cfg, pool).ListNodes(ctx, core.ListNodesInput{
				Project: project, Type: typ, Name: name, Limit: limit, Cursor: cursor,
			})
			if err != nil {
				return err
			}
			out := cmd.OutOrStdout()
			if len(list.Nodes) == 0 {
				fmt.Fprintln(out, "no entities match")
				return nil
			}
			for _, n := range list.Nodes {
				scope := "global"
				if p := n.Discriminators["project"]; p != "" {
					scope = p
				}
				fmt.Fprintf(out, "%s  [%s]  %s  %d edge(s)  %s\n",
					n.CanonicalName, n.Type, scope, n.EdgeCount, n.ID)
			}
			if list.NextCursor != "" {
				fmt.Fprintf(out, "\nnext page: --cursor %q\n", list.NextCursor)
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&project, "project", "", "list this project's entities plus global")
	cmd.Flags().StringVar(&typ, "type", "", "list one node type")
	cmd.Flags().StringVar(&name, "name", "", "keep entities whose name or alias contains this")
	cmd.Flags().StringVar(&cursor, "cursor", "", "continue from a previous page")
	cmd.Flags().IntVar(&limit, "limit", 0, "entities per page (default 50, max 200)")
	return cmd
}
