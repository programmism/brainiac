// Environment overrides for principals and connector sources, plus the small env parsing helpers.

package config

import (
	"os"
	"strconv"
	"strings"
)

// applySourceEnv applies the per-principal and per-connector overrides. Split
// out of applyEnvOverrides to keep each file readable; the order is unchanged.
func (c *Config) applySourceEnv() {
	// Per-principal bearer tokens (#120), secret — env wins over file. Keyed
	// PRINCIPAL_TOKEN_<NAME> with NAME uppercased and non-alphanumerics → '_'.
	for i := range c.Principals {
		if v := os.Getenv("PRINCIPAL_TOKEN_" + envKey(c.Principals[i].Name)); v != "" {
			c.Principals[i].Token = v
		}
	}
	if v := os.Getenv("NOTION_TOKEN"); v != "" {
		found := false
		for i := range c.Sources {
			if c.Sources[i].Type == "notion" {
				c.Sources[i].Token = v
				found = true
			}
		}
		if !found {
			// Auto-create a notion source so the token alone is enough to import.
			c.Sources = append(c.Sources, SourceConfig{Type: "notion", Selection: "density-filter", Token: v})
		}
	}
	if v := os.Getenv("SLACK_TOKEN"); v != "" {
		found := false
		for i := range c.Sources {
			if c.Sources[i].Type == "slack" {
				c.Sources[i].Token = v
				found = true
			}
		}
		if !found {
			// Auto-create a slack source so the bot token alone is enough to import (#237).
			c.Sources = append(c.Sources, SourceConfig{Type: "slack", Selection: "density-filter", Token: v})
		}
	}
	if v := os.Getenv("GITHUB_TOKEN"); v != "" {
		found := false
		for i := range c.Sources {
			if c.Sources[i].Type == "github" {
				c.Sources[i].Token = v
				found = true
			}
		}
		if !found {
			// Auto-create a github source; repos come from config or the import target (#238).
			c.Sources = append(c.Sources, SourceConfig{Type: "github", Selection: "density-filter", Token: v})
		}
	}
	if v := os.Getenv("GITHUB_REPOS"); v != "" {
		for i := range c.Sources {
			if c.Sources[i].Type == "github" {
				c.Sources[i].Repos = splitCSV(v)
			}
		}
	}
	if v := os.Getenv("GITHUB_FILES"); v != "" {
		for i := range c.Sources {
			if c.Sources[i].Type == "github" {
				c.Sources[i].Files = splitCSV(v)
			}
		}
	}
	if v := os.Getenv("GITHUB_DISCUSSIONS"); v == "true" || v == "1" {
		for i := range c.Sources {
			if c.Sources[i].Type == "github" {
				c.Sources[i].Discussions = true
			}
		}
	}
	if v := os.Getenv("GITLAB_TOKEN"); v != "" {
		found := false
		for i := range c.Sources {
			if c.Sources[i].Type == "gitlab" {
				c.Sources[i].Token = v
				found = true
			}
		}
		if !found {
			// Auto-create a gitlab source; projects/host come from config or env (#340).
			c.Sources = append(c.Sources, SourceConfig{Type: "gitlab", Selection: "density-filter", Token: v})
		}
	}
	if v := os.Getenv("GITLAB_PROJECTS"); v != "" {
		for i := range c.Sources {
			if c.Sources[i].Type == "gitlab" {
				c.Sources[i].Repos = splitCSV(v)
			}
		}
	}
	if v := os.Getenv("GITLAB_BASE_URL"); v != "" {
		for i := range c.Sources {
			if c.Sources[i].Type == "gitlab" {
				c.Sources[i].BaseURL = v
			}
		}
	}
	if v := os.Getenv("GDRIVE_TOKEN"); v != "" {
		found := false
		for i := range c.Sources {
			if c.Sources[i].Type == "gdrive" {
				c.Sources[i].Token = v
				found = true
			}
		}
		if !found {
			// Auto-create a gdrive source from the OAuth access token (#239).
			c.Sources = append(c.Sources, SourceConfig{Type: "gdrive", Selection: "density-filter", Token: v})
		}
	}
	if v := os.Getenv("GMAIL_TOKEN"); v != "" {
		found := false
		for i := range c.Sources {
			if c.Sources[i].Type == "gmail" {
				c.Sources[i].Token = v
				found = true
			}
		}
		if !found {
			// Auto-create a gmail source from the OAuth access token (#245).
			c.Sources = append(c.Sources, SourceConfig{Type: "gmail", Selection: "density-filter", Token: v})
		}
	}
	if v := os.Getenv("GMAIL_QUERY"); v != "" {
		for i := range c.Sources {
			if c.Sources[i].Type == "gmail" {
				c.Sources[i].Query = v
			}
		}
	}
	if v := os.Getenv("LINEAR_TOKEN"); v != "" {
		found := false
		for i := range c.Sources {
			if c.Sources[i].Type == "linear" {
				c.Sources[i].Token = v
				found = true
			}
		}
		if !found {
			// Auto-create a linear source from the API key (#240).
			c.Sources = append(c.Sources, SourceConfig{Type: "linear", Selection: "density-filter", Token: v})
		}
	}
	// Atlassian connectors (#343) need a site base URL + email + token together.
	c.atlassianFromEnv("jira", "JIRA_BASE_URL", "JIRA_EMAIL", "JIRA_TOKEN")
	c.atlassianFromEnv("confluence", "CONFLUENCE_BASE_URL", "CONFLUENCE_EMAIL", "CONFLUENCE_TOKEN")

	// Per-source trust (#361): <TYPE>_TRUST marks a source trusted/untrusted, e.g.
	// GITHUB_TRUST=trusted. Applied after sources are resolved/auto-created above.
	for i := range c.Sources {
		if v := os.Getenv(strings.ToUpper(c.Sources[i].Type) + "_TRUST"); v != "" {
			c.Sources[i].Trust = v
		}
	}
}

// atlassianFromEnv fills or auto-creates a Basic-auth Atlassian source (jira /
// confluence) when its base-url/email/token env trio is present. Any subset
// updates an existing source; a full trio with no existing source creates one.
func (c *Config) atlassianFromEnv(typ, baseEnv, emailEnv, tokenEnv string) {
	base, email, token := os.Getenv(baseEnv), os.Getenv(emailEnv), os.Getenv(tokenEnv)
	if base == "" && email == "" && token == "" {
		return
	}
	for i := range c.Sources {
		if c.Sources[i].Type == typ {
			if base != "" {
				c.Sources[i].BaseURL = base
			}
			if email != "" {
				c.Sources[i].Email = email
			}
			if token != "" {
				c.Sources[i].Token = token
			}
			return
		}
	}
	if base != "" && email != "" && token != "" {
		c.Sources = append(c.Sources, SourceConfig{
			Type: typ, Selection: "density-filter", BaseURL: base, Email: email, Token: token,
		})
	}
}

// setFloatEnv overwrites *dst with the float value of env var key when it is set
// and parses cleanly; a malformed value is ignored (leaving the default).
func setFloatEnv(key string, dst *float64) {
	if v := os.Getenv(key); v != "" {
		if f, err := strconv.ParseFloat(v, 64); err == nil {
			*dst = f
		}
	}
}

// setBoolEnv is setFloatEnv for bools; a malformed value leaves the default.
func setBoolEnv(key string, dst *bool) {
	if v := os.Getenv(key); v != "" {
		if b, err := strconv.ParseBool(v); err == nil {
			*dst = b
		}
	}
}

// setIntEnv is setFloatEnv for ints.
func setIntEnv(key string, dst *int) {
	if v := os.Getenv(key); v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			*dst = n
		}
	}
}

// splitCSV splits a comma-separated env value into trimmed, non-empty items.
func splitCSV(s string) []string {
	var out []string
	for _, p := range strings.Split(s, ",") {
		if t := strings.TrimSpace(p); t != "" {
			out = append(out, t)
		}
	}
	return out
}
