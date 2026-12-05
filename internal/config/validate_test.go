// Tests for validation and the values derived from a loaded configuration.

package config

import (
	"path/filepath"
	"testing"
)

func TestValidate(t *testing.T) {
	c := Default()
	if err := c.Validate(); err == nil {
		t.Fatal("expected error: empty DSN")
	}
	c.Storage.DSN = "postgres://x"
	if err := c.Validate(); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	c.Embedding.Dims = 0
	if err := c.Validate(); err == nil {
		t.Fatal("expected error: non-positive dims")
	}
}

func TestRateLimitAndConcurrencyConfig(t *testing.T) {
	c := Default()
	c.Storage.DSN = "postgres://x"

	// Off by default.
	if c.RateLimitEnabled() {
		t.Fatal("rate limiting should be off by default")
	}
	if err := c.Validate(); err != nil {
		t.Fatalf("default config rejected: %v", err)
	}

	// Burst defaults to ceil(rps), min 1, when unset.
	c.HTTP.RateLimitRPS = 2.5
	if !c.RateLimitEnabled() {
		t.Fatal("rate limiting should be on when rps > 0")
	}
	if got := c.EffectiveRateLimitBurst(); got != 3 {
		t.Fatalf("effective burst = %d, want 3 (ceil 2.5)", got)
	}
	c.HTTP.RateLimitBurst = 10
	if got := c.EffectiveRateLimitBurst(); got != 10 {
		t.Fatalf("explicit burst = %d, want 10", got)
	}

	// Negatives are rejected.
	for _, bad := range []func(*Config){
		func(c *Config) { c.HTTP.RateLimitRPS = -1 },
		func(c *Config) { c.HTTP.RateLimitBurst = -1 },
		func(c *Config) { c.Embedding.MaxConcurrency = -1 },
	} {
		cc := Default()
		cc.Storage.DSN = "postgres://x"
		bad(cc)
		if err := cc.Validate(); err == nil {
			t.Fatal("negative rate-limit/concurrency value must fail validation")
		}
	}
}

func TestClaudeExtractionRequiresKey(t *testing.T) {
	c := Default()
	c.Storage.DSN = "postgres://x"
	c.Extraction.Default = "claude"
	if !c.ClaudeExtractionEnabled() {
		t.Fatal("default=claude should enable claude extraction")
	}
	if err := c.Validate(); err == nil {
		t.Fatal("claude extraction without an API key must fail validation")
	}
	c.Extraction.APIKey = "sk-test"
	if err := c.Validate(); err != nil {
		t.Fatalf("claude extraction with a key should validate: %v", err)
	}
}

func TestValidateEmbeddingFields(t *testing.T) {
	c := Default()
	c.Storage.DSN = "postgres://x"
	if err := c.Validate(); err != nil {
		t.Fatalf("defaults should validate: %v", err)
	}
	c.Embedding.BaseURL = ""
	if err := c.Validate(); err == nil {
		t.Error("empty base_url should fail validation")
	}
}

func TestRedactedDSN(t *testing.T) {
	got := RedactedDSN("postgres://user:secret@db:5432/brainiac?sslmode=disable")
	if got == "" || cfgContains(got, "secret") {
		t.Fatalf("password not redacted: %q", got)
	}
	if !cfgContains(got, "user") {
		t.Fatalf("username lost: %q", got)
	}
}

func cfgContains(s, sub string) bool {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return true
		}
	}
	return false
}

func TestMCPHTTPValidation(t *testing.T) {
	base := Default()
	base.Storage.DSN = "postgres://x"

	// Exposes write tools → requires AUTH_TOKEN.
	c := *base
	c.HTTP.MCP = true
	if err := c.Validate(); err == nil {
		t.Fatal("http.mcp without AUTH_TOKEN should fail validation")
	}
	c.HTTP.AuthToken = "tok"
	if err := c.Validate(); err != nil {
		t.Fatalf("http.mcp with a token should validate: %v", err)
	}

	// Layer-1 only in v1: rejected alongside configured principals.
	c.Principals = []PrincipalConfig{{Name: "a", Read: []string{"a"}, Write: "a", Token: "a-token-0000000000000000000000000000"}}
	if err := c.Validate(); err == nil {
		t.Fatal("http.mcp with principals configured should fail validation (Layer-1 only)")
	}

	// Env override MCP_HTTP → HTTP.MCP.
	t.Setenv("MCP_HTTP", "1")
	d := Default()
	d.applyEnvOverrides()
	if !d.HTTP.MCP {
		t.Fatal("MCP_HTTP=1 should set HTTP.MCP")
	}
}

func TestWebUIModeEnvOverride(t *testing.T) {
	t.Setenv("DATABASE_URL", "postgres://env-dsn")
	// Default (no env): read-only.
	c, err := Load(filepath.Join(t.TempDir(), "none.yaml"))
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if c.Clients.WebUI != "read-only" {
		t.Fatalf("default webui = %q, want read-only", c.Clients.WebUI)
	}
	// WEBUI_MODE flips it — the only switch available in the config-less image.
	t.Setenv("WEBUI_MODE", "interactive")
	c, err = Load(filepath.Join(t.TempDir(), "none.yaml"))
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if c.Clients.WebUI != "interactive" {
		t.Fatalf("WEBUI_MODE not applied: %q", c.Clients.WebUI)
	}
}
