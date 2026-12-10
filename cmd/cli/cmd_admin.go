// Administrative commands: erasure, re-encryption, tokens, audit.

package main

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/programmism/brainiac/internal/store"
)

func eraseCmd() *cobra.Command {
	var nodeID, source string
	var force bool
	cmd := &cobra.Command{
		Use:   "erase",
		Short: "Hard-delete memory for right-to-erasure (#272): --node <id> or --source <uri>",
		Long: "Permanently deletes data (unlike supersede/merge, which keep history).\n" +
			"  --node <id>     delete an entity and all its edges\n" +
			"  --source <uri>  delete every chunk + edge from that source_uri\n" +
			"This cannot be undone; pass --force to skip the confirmation prompt.",
		RunE: func(cmd *cobra.Command, _ []string) error {
			if (nodeID == "") == (source == "") {
				return fmt.Errorf("provide exactly one of --node or --source")
			}
			ctx := cmd.Context()
			cfg, pool, err := connect(ctx)
			if err != nil {
				return err
			}
			defer pool.Close()
			out := cmd.OutOrStdout()
			target := "node " + nodeID
			if source != "" {
				target = "source " + source
			}
			if !force {
				fmt.Fprintf(out, "erase: permanently delete %s? this cannot be undone.\n  type 'yes' to continue: ", target)
				var confirm string
				_, _ = fmt.Fscanln(cmd.InOrStdin(), &confirm)
				if confirm != "yes" {
					fmt.Fprintln(out, "aborted")
					return nil
				}
			}
			kb := buildCore(cfg, pool)
			var counts store.DeleteCounts
			if nodeID != "" {
				counts, err = kb.EraseNode(ctx, nodeID)
			} else {
				counts, err = kb.EraseSource(ctx, source)
			}
			if err != nil {
				return err
			}
			fmt.Fprintf(out, "erased: %d node(s), %d edge(s), %d chunk(s)\n", counts.Nodes, counts.Edges, counts.Chunks)
			return nil
		},
	}
	cmd.Flags().StringVar(&nodeID, "node", "", "node id to erase (with its edges)")
	cmd.Flags().StringVar(&source, "source", "", "source_uri to erase (its chunks + edges)")
	cmd.Flags().BoolVar(&force, "force", false, "skip the confirmation prompt (unattended)")
	return cmd
}

func reencryptCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "reencrypt",
		Short: "Re-encrypt all encrypted fields under the current ENCRYPTION_KEY (key rotation, #403)",
		Long: "Migrates chunk text, edge rationale, and node summary/rollup onto the current\n" +
			"ENCRYPTION_KEY. Run after rotating the key (set the new ENCRYPTION_KEY and keep\n" +
			"the old one in ENCRYPTION_KEYS_RETIRED so reads still work); once this finishes,\n" +
			"the retired key can be dropped. Values already under the current key or stored\n" +
			"as plaintext (encryption off) are skipped. No-op unless ENCRYPTION_KEY is set.",
		RunE: func(cmd *cobra.Command, _ []string) error {
			ctx := cmd.Context()
			_, pool, err := connect(ctx)
			if err != nil {
				return err
			}
			defer pool.Close()
			out := cmd.OutOrStdout()
			fmt.Fprintln(out, "reencrypt: migrating encrypted fields onto the current key…")
			n, err := store.ReencryptAll(ctx, pool)
			if err != nil {
				return err
			}
			fmt.Fprintf(out, "reencrypt: re-encrypted %d value(s); the retired key can now be dropped\n", n)
			return nil
		},
	}
}

func tokenCmd() *cobra.Command {
	cmd := &cobra.Command{Use: "token", Short: "Bearer-token helpers"}
	cmd.AddCommand(&cobra.Command{
		Use:   "gen",
		Short: "Generate a strong random bearer token (256-bit hex) for AUTH_TOKEN / a principal",
		RunE: func(cmd *cobra.Command, _ []string) error {
			b := make([]byte, 32)
			if _, err := rand.Read(b); err != nil {
				return err
			}
			fmt.Fprintln(cmd.OutOrStdout(), hex.EncodeToString(b))
			return nil
		},
	})
	cmd.AddCommand(&cobra.Command{
		Use:   "hash [token]",
		Short: "Print SHA-256(token) for a principal's `token_sha256:` (hash-at-rest, #269)",
		Long: "Print the SHA-256 (hex) of a bearer token, for storing under a principal's\n" +
			"`token_sha256:` so config.yaml never holds the live secret. Reads the token\n" +
			"from the argument, or from stdin when no argument is given (keeps it out of\n" +
			"shell history):\n\n    brainiac token gen | brainiac token hash",
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			var tok string
			if len(args) == 1 {
				tok = args[0]
			} else {
				b, err := io.ReadAll(cmd.InOrStdin())
				if err != nil {
					return err
				}
				tok = string(b)
			}
			tok = strings.TrimSpace(tok)
			if tok == "" {
				return fmt.Errorf("no token provided (pass it as an argument or on stdin)")
			}
			sum := sha256.Sum256([]byte(tok))
			fmt.Fprintln(cmd.OutOrStdout(), hex.EncodeToString(sum[:]))
			return nil
		},
	})
	return cmd
}

func auditCmd() *cobra.Command {
	var limit int
	cmd := &cobra.Command{
		Use:   "audit",
		Short: "Show recent audit entries (who did what, when)",
		RunE: func(cmd *cobra.Command, _ []string) error {
			ctx := cmd.Context()
			cfg, pool, err := connect(ctx)
			if err != nil {
				return err
			}
			defer pool.Close()
			entries, err := buildCore(cfg, pool).AuditLog(ctx, limit)
			if err != nil {
				return err
			}
			out := cmd.OutOrStdout()
			if len(entries) == 0 {
				fmt.Fprintln(out, "no audit entries")
				return nil
			}
			for _, e := range entries {
				ns := e.Namespace
				if ns == "" {
					ns = "global"
				}
				fmt.Fprintf(out, "%s  %-16s  %-18s  %s  [%s]  schema_version=%d\n",
					e.At.UTC().Format(time.RFC3339), e.Principal, e.Operation, e.Target, ns, e.SchemaVersion)
			}
			return nil
		},
	}
	cmd.Flags().IntVar(&limit, "limit", 100, "how many recent entries to show")
	return cmd
}
