// The oauth command: mint and refresh connector tokens.

package main

import (
	"fmt"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/programmism/brainiac/internal/store"
)

func oauthCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "oauth",
		Short: "Manage per-source OAuth credentials so tokens auto-refresh (#246)",
		Long: "Stores a connector's OAuth refresh token + client details so the app mints\n" +
			"fresh access tokens itself (gdrive, gmail). Get the initial refresh token from\n" +
			"your provider's consent flow (out of scope here). Secrets are encrypted at rest\n" +
			"when ENCRYPTION_KEY is set. When no credential is stored, the <TYPE>_TOKEN env\n" +
			"value is used, unchanged.",
	}

	var source, access, refresh, clientID, clientSecret, tokenURL string
	set := &cobra.Command{
		Use:   "set",
		Short: "Store/replace a source's OAuth credential",
		RunE: func(cmd *cobra.Command, _ []string) error {
			if source == "" {
				return fmt.Errorf("--source is required (e.g. gmail, gdrive)")
			}
			// Default to Google's token endpoint for the Google sources.
			if tokenURL == "" && (source == "gmail" || source == "gdrive") {
				tokenURL = "https://oauth2.googleapis.com/token"
			}
			ctx := cmd.Context()
			_, pool, err := connect(ctx)
			if err != nil {
				return err
			}
			defer pool.Close()
			if err := store.UpsertOAuthCredential(ctx, pool, store.OAuthCredential{
				SourceType: source, AccessToken: access, RefreshToken: refresh,
				TokenURL: tokenURL, ClientID: clientID, ClientSecret: clientSecret,
			}); err != nil {
				return err
			}
			fmt.Fprintf(cmd.OutOrStdout(), "oauth: stored credential for %q (auto-refresh %s)\n",
				source, map[bool]string{true: "enabled", false: "disabled — no refresh token"}[refresh != "" && tokenURL != ""])
			return nil
		},
	}
	set.Flags().StringVar(&source, "source", "", "source type (gmail, gdrive)")
	set.Flags().StringVar(&access, "access-token", "", "current access token (optional; refreshed on demand)")
	set.Flags().StringVar(&refresh, "refresh-token", "", "refresh token (enables auto-refresh)")
	set.Flags().StringVar(&clientID, "client-id", "", "OAuth client id")
	set.Flags().StringVar(&clientSecret, "client-secret", "", "OAuth client secret")
	set.Flags().StringVar(&tokenURL, "token-url", "", "token endpoint (defaults to Google's for gmail/gdrive)")

	var showSource string
	show := &cobra.Command{
		Use:   "show",
		Short: "Show a source's stored credential (secrets masked)",
		RunE: func(cmd *cobra.Command, _ []string) error {
			if showSource == "" {
				return fmt.Errorf("--source is required")
			}
			ctx := cmd.Context()
			_, pool, err := connect(ctx)
			if err != nil {
				return err
			}
			defer pool.Close()
			cred, err := store.GetOAuthCredential(ctx, pool, showSource)
			if err != nil {
				return err
			}
			out := cmd.OutOrStdout()
			if cred == nil {
				fmt.Fprintf(out, "oauth: no credential stored for %q (using %s_TOKEN env if set)\n", showSource, strings.ToUpper(showSource))
				return nil
			}
			fmt.Fprintf(out, "source:        %s\n", cred.SourceType)
			fmt.Fprintf(out, "access token:  %s\n", mask(cred.AccessToken))
			fmt.Fprintf(out, "refresh token: %s\n", mask(cred.RefreshToken))
			fmt.Fprintf(out, "token url:     %s\n", cred.TokenURL)
			fmt.Fprintf(out, "client id:     %s\n", cred.ClientID)
			if !cred.Expiry.IsZero() {
				fmt.Fprintf(out, "expiry:        %s\n", cred.Expiry.Format(time.RFC3339))
			}
			return nil
		},
	}
	show.Flags().StringVar(&showSource, "source", "", "source type")

	cmd.AddCommand(set, show)
	return cmd
}

func mask(s string) string {
	if s == "" {
		return "(none)"
	}
	if len(s) <= 6 {
		return "******"
	}
	return s[:3] + "…" + s[len(s)-3:]
}
