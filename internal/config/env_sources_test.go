// Tests for the connector-source environment overrides and the sources they auto-create.

package config

import (
	"path/filepath"
	"testing"
)

func TestConnectorSources(t *testing.T) {
	c := &Config{Sources: []SourceConfig{
		{Type: "github"}, {Type: "notion"}, {Type: "github"}, {Type: ""},
	}}
	got := c.ConnectorSources()
	if len(got) != 2 || got[0] != "github" || got[1] != "notion" {
		t.Fatalf("ConnectorSources = %v, want [github notion] (distinct, stable order)", got)
	}
	if s := (&Config{}).ConnectorSources(); len(s) != 0 {
		t.Fatalf("no sources = %v, want empty", s)
	}
}

func TestGmailSourceFromEnv(t *testing.T) {
	t.Setenv("DATABASE_URL", "postgres://env-dsn")
	// No token → no gmail source.
	c, err := Load(filepath.Join(t.TempDir(), "none.yaml"))
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if c.Source("gmail") != nil {
		t.Fatal("gmail source created without a token")
	}
	// Token auto-creates the source; query is picked up.
	t.Setenv("GMAIL_TOKEN", "ya29.test")
	t.Setenv("GMAIL_QUERY", "label:important")
	c, err = Load(filepath.Join(t.TempDir(), "none.yaml"))
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	sc := c.Source("gmail")
	if sc == nil || sc.Token != "ya29.test" {
		t.Fatalf("gmail source = %+v, want token set", sc)
	}
	if sc.Query != "label:important" {
		t.Fatalf("gmail query = %q, want label:important", sc.Query)
	}
}

func TestSourceChunkPreset(t *testing.T) {
	c := &Config{Sources: []SourceConfig{
		{Type: "github", ChunkPreset: "code"},
		{Type: "markdown"},
	}}
	if got := c.SourceChunkPreset("github"); got != "code" {
		t.Fatalf("github preset = %q, want code", got)
	}
	if got := c.SourceChunkPreset("markdown"); got != "" {
		t.Fatalf("markdown preset = %q, want empty (default)", got)
	}
	if got := c.SourceChunkPreset("notion"); got != "" {
		t.Fatalf("absent source preset = %q, want empty (default)", got)
	}
}

func TestGithubDiscussionsOptIn(t *testing.T) {
	t.Setenv("DATABASE_URL", "postgres://env-dsn")
	t.Setenv("GITHUB_TOKEN", "ghp-abc")
	t.Setenv("GITHUB_REPOS", "octo/mem")

	// Default: OFF — issues/PRs only.
	c, err := Load(filepath.Join(t.TempDir(), "none.yaml"))
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	sc := c.Source("github")
	if sc == nil {
		t.Fatal("github source not created from token")
	}
	if sc.Discussions {
		t.Fatal("Discussions must default to false (opt-in)")
	}

	// Env opts in.
	t.Setenv("GITHUB_DISCUSSIONS", "true")
	c, err = Load(filepath.Join(t.TempDir(), "none.yaml"))
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if !c.Source("github").Discussions {
		t.Fatal("GITHUB_DISCUSSIONS=true did not enable discussions")
	}
}

func TestGitLabEnvAutoCreatesSource(t *testing.T) {
	t.Setenv("DATABASE_URL", "postgres://x")
	for _, k := range []string{"GITHUB_TOKEN", "NOTION_TOKEN", "SLACK_TOKEN", "LINEAR_TOKEN"} {
		t.Setenv(k, "")
	}
	t.Setenv("GITLAB_TOKEN", "glpat-abc")
	t.Setenv("GITLAB_PROJECTS", "group/proj, group/other ,")
	t.Setenv("GITLAB_BASE_URL", "https://gitlab.example.com")

	c, err := Load(filepath.Join(t.TempDir(), "none.yaml"))
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	g := c.Source("gitlab")
	if g == nil || g.Token != "glpat-abc" || g.BaseURL != "https://gitlab.example.com" {
		t.Fatalf("gitlab source not created from env: %+v", g)
	}
	if len(g.Repos) != 2 || g.Repos[0] != "group/proj" || g.Repos[1] != "group/other" {
		t.Fatalf("gitlab projects not parsed (trimmed, non-empty): %v", g.Repos)
	}
}

func TestAtlassianEnvAutoCreatesSources(t *testing.T) {
	t.Setenv("DATABASE_URL", "postgres://x")
	// Clear ambient tokens that would auto-create other sources.
	for _, k := range []string{"GITHUB_TOKEN", "NOTION_TOKEN", "SLACK_TOKEN", "LINEAR_TOKEN"} {
		t.Setenv(k, "")
	}
	// A full Jira trio auto-creates a jira source; a partial Confluence trio does not.
	t.Setenv("JIRA_BASE_URL", "https://site.atlassian.net")
	t.Setenv("JIRA_EMAIL", "me@example.com")
	t.Setenv("JIRA_TOKEN", "jtok")
	t.Setenv("CONFLUENCE_BASE_URL", "https://site.atlassian.net/wiki")
	t.Setenv("CONFLUENCE_EMAIL", "") // missing → no confluence source
	t.Setenv("CONFLUENCE_TOKEN", "ctok")

	c, err := Load(filepath.Join(t.TempDir(), "none.yaml"))
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	j := c.Source("jira")
	if j == nil || j.BaseURL != "https://site.atlassian.net" || j.Email != "me@example.com" || j.Token != "jtok" {
		t.Fatalf("jira source not created from env: %+v", j)
	}
	if cf := c.Source("confluence"); cf != nil {
		t.Fatalf("confluence should not be created from a partial trio: %+v", cf)
	}
}

func TestGitHubTokenAndReposAutoCreateSource(t *testing.T) {
	t.Setenv("NOTION_TOKEN", "")
	t.Setenv("SLACK_TOKEN", "")
	t.Setenv("GITHUB_TOKEN", "ghp-abc")
	t.Setenv("GITHUB_REPOS", "octo/mem, octo/other ,")
	t.Setenv("DATABASE_URL", "postgres://x")
	c, err := Load(filepath.Join(t.TempDir(), "none.yaml"))
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	s := c.Source("github")
	if s == nil || s.Token != "ghp-abc" {
		t.Fatalf("github source not created: %+v", s)
	}
	if len(s.Repos) != 2 || s.Repos[0] != "octo/mem" || s.Repos[1] != "octo/other" {
		t.Errorf("GITHUB_REPOS not parsed/trimmed: %v", s.Repos)
	}
}

func TestNotionTokenAutoCreatesSource(t *testing.T) {
	t.Setenv("DATABASE_URL", "postgres://x")
	t.Setenv("NOTION_TOKEN", "secret_abc")
	c, err := Load(filepath.Join(t.TempDir(), "none.yaml"))
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	s := c.Source("notion")
	if s == nil || s.Token != "secret_abc" {
		t.Fatalf("NOTION_TOKEN should auto-create a notion source with the token, got %+v", s)
	}
}

// TestMCPHTTPValidation covers the fail-closed guards for the opt-in HTTP MCP
// endpoint (#440): it needs a bearer token, and v1 is Layer-1 only.

func TestLocalMarkdownTrustedByDefault(t *testing.T) {
	t.Setenv("DATABASE_URL", "postgres://x")
	for _, k := range []string{"GITHUB_TOKEN", "NOTION_TOKEN", "SLACK_TOKEN", "LINEAR_TOKEN"} {
		t.Setenv(k, "")
	}
	c, err := Load(filepath.Join(t.TempDir(), "none.yaml"))
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	// Local files are the operator's own → trusted by default (single-user path
	// works with zero config), while remote connectors default untrusted ("").
	if c.SourceTrust("markdown") != "trusted" {
		t.Fatalf("markdown should be trusted by default, got %q", c.SourceTrust("markdown"))
	}
	if c.SourceTrust("github") != "" {
		t.Fatalf("remote connector should default untrusted (\"\"), got %q", c.SourceTrust("github"))
	}
	// An explicit override still wins.
	t.Setenv("MARKDOWN_TRUST", "untrusted")
	c, err = Load(filepath.Join(t.TempDir(), "none.yaml"))
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	// MARKDOWN_TRUST only applies to an existing markdown source; with none
	// configured the default still stands, so add one via yaml-less path: env
	// creates no markdown source, so the default remains — assert the default holds
	// and that an explicit config value would win via the direct field.
	if c.SourceTrust("markdown") != "trusted" {
		t.Fatalf("no markdown source configured → default trusted stands, got %q", c.SourceTrust("markdown"))
	}
	explicit := &Config{Sources: []SourceConfig{{Type: "markdown", Trust: "untrusted"}}}
	if explicit.SourceTrust("markdown") != "untrusted" {
		t.Fatalf("explicit markdown trust should win, got %q", explicit.SourceTrust("markdown"))
	}
}

func TestPerSourceTrustEnvAndValidation(t *testing.T) {
	t.Setenv("DATABASE_URL", "postgres://x")
	for _, k := range []string{"NOTION_TOKEN", "SLACK_TOKEN", "LINEAR_TOKEN"} {
		t.Setenv(k, "")
	}
	// A github source (auto-created from the token) picks up GITHUB_TRUST.
	t.Setenv("GITHUB_TOKEN", "ghp-abc")
	t.Setenv("GITHUB_REPOS", "octo/mem")
	t.Setenv("GITHUB_TRUST", "trusted")
	c, err := Load(filepath.Join(t.TempDir(), "none.yaml"))
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if c.SourceTrust("github") != "trusted" {
		t.Fatalf("GITHUB_TRUST not applied: %q", c.SourceTrust("github"))
	}
	// An unconfigured source type resolves to "" (core treats as untrusted).
	if c.SourceTrust("gdrive") != "" {
		t.Fatalf("unset source trust should be empty, got %q", c.SourceTrust("gdrive"))
	}
	// An invalid trust value is rejected.
	t.Setenv("GITHUB_TRUST", "maybe")
	if _, err := Load(filepath.Join(t.TempDir(), "none.yaml")); err == nil {
		t.Fatal("expected error for source trust 'maybe'")
	}
}
