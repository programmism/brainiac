package config

import (
	"encoding/base64"
	"os"
	"path/filepath"
	"testing"
)

func TestChunkEncryptionKey(t *testing.T) {
	t.Setenv("DATABASE_URL", "postgres://env-dsn")
	none := func() string { return filepath.Join(t.TempDir(), "none.yaml") }

	// Default: OFF (nil key, no error) — plaintext, as before.
	c, err := Load(none())
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if k, err := c.ChunkEncryptionKey(); err != nil || k != nil {
		t.Fatalf("default key = (%v, %v), want (nil, nil)", k, err)
	}

	// Valid 32-byte base64 key decodes.
	t.Setenv("ENCRYPTION_KEY", base64.StdEncoding.EncodeToString(make([]byte, 32)))
	c, _ = Load(none())
	if k, err := c.ChunkEncryptionKey(); err != nil || len(k) != 32 {
		t.Fatalf("valid key = (len %d, %v), want (32, nil)", len(k), err)
	}

	// Wrong length is rejected (fail fast).
	t.Setenv("ENCRYPTION_KEY", base64.StdEncoding.EncodeToString(make([]byte, 16)))
	c, _ = Load(none())
	if _, err := c.ChunkEncryptionKey(); err == nil {
		t.Fatal("16-byte key should be rejected")
	}

	// Non-base64 is rejected.
	t.Setenv("ENCRYPTION_KEY", "not valid base64 !!!")
	c, _ = Load(none())
	if _, err := c.ChunkEncryptionKey(); err == nil {
		t.Fatal("non-base64 key should be rejected")
	}
}

func TestDefaultIsSane(t *testing.T) {
	c := Default()
	if c.HTTP.Addr != ":8080" {
		t.Errorf("addr = %q", c.HTTP.Addr)
	}
	if c.Embedding.Dims != 768 {
		t.Errorf("dims = %d", c.Embedding.Dims)
	}
	if c.Extraction.Default != "chat-driven" {
		t.Errorf("extraction default = %q", c.Extraction.Default)
	}
}

func TestLoadMissingFileUsesDefaultsPlusEnv(t *testing.T) {
	t.Setenv("DATABASE_URL", "postgres://env-dsn")
	c, err := Load(filepath.Join(t.TempDir(), "does-not-exist.yaml"))
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if c.Storage.DSN != "postgres://env-dsn" {
		t.Errorf("DSN not taken from env: %q", c.Storage.DSN)
	}
	if c.HTTP.Addr != ":8080" {
		t.Errorf("addr default lost: %q", c.HTTP.Addr)
	}
}

func TestRetiredEncryptionKeys(t *testing.T) {
	// None configured → nil, no error.
	if keys, err := (&Config{}).RetiredEncryptionKeys(); err != nil || keys != nil {
		t.Fatalf("no retired keys = (%v, %v), want (nil, nil)", keys, err)
	}
	// Two valid 32-byte base64 keys decode.
	k1 := base64.StdEncoding.EncodeToString(make([]byte, 32))
	k2 := base64.StdEncoding.EncodeToString(append(make([]byte, 31), 1))
	c := &Config{Storage: StorageConfig{RetiredKeys: []string{k1, k2, ""}}} // blank skipped
	keys, err := c.RetiredEncryptionKeys()
	if err != nil || len(keys) != 2 {
		t.Fatalf("valid retired keys = (len %d, %v), want (2, nil)", len(keys), err)
	}
	// Wrong length is rejected.
	bad := &Config{Storage: StorageConfig{RetiredKeys: []string{base64.StdEncoding.EncodeToString(make([]byte, 16))}}}
	if _, err := bad.RetiredEncryptionKeys(); err == nil {
		t.Fatal("16-byte retired key should be rejected")
	}
}

func TestLoadFileThenEnvWins(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.yaml")
	yaml := `
http:
  addr: ":9000"
storage:
  dsn: "postgres://from-file"
embedding:
  model: "custom-embed"
  dims: 768
sources:
  - type: notion
    selection: density-filter
`
	if err := os.WriteFile(path, []byte(yaml), 0o600); err != nil {
		t.Fatal(err)
	}
	// Isolate from ambient connector-token env vars (CI/Actions sets GITHUB_TOKEN),
	// which would otherwise auto-inject extra sources.
	t.Setenv("GITHUB_TOKEN", "")
	t.Setenv("GITHUB_REPOS", "")
	t.Setenv("NOTION_TOKEN", "")
	t.Setenv("SLACK_TOKEN", "")
	// Env override must beat the file value for the DSN.
	t.Setenv("DATABASE_URL", "postgres://from-env")

	c, err := Load(path)
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if c.Storage.DSN != "postgres://from-env" {
		t.Errorf("env should win: %q", c.Storage.DSN)
	}
	if c.HTTP.Addr != ":9000" {
		t.Errorf("file addr lost: %q", c.HTTP.Addr)
	}
	if c.Embedding.Model != "custom-embed" || c.Embedding.Dims != 768 {
		t.Errorf("embedding not loaded: %+v", c.Embedding)
	}
	if len(c.Sources) != 1 || c.Sources[0].Type != "notion" {
		t.Errorf("sources not loaded: %+v", c.Sources)
	}
}
