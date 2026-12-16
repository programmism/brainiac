// The librarian pass ships off: an unconfigured stack keeps nothing running,
// and the interval is the only switch.

package config

import (
	"path/filepath"
	"testing"
	"time"
)

func TestCurateIsOffUnlessAsked(t *testing.T) {
	var c Config
	if d := c.CurateInterval(); d != 0 {
		t.Errorf("an unconfigured stack must not run the librarian pass, got %s", d)
	}
	c.Curate.Interval = "not a duration"
	if d := c.CurateInterval(); d != 0 {
		t.Errorf("an unparseable interval must leave it off, got %s", d)
	}
	c.Curate.Interval = "24h"
	if d := c.CurateInterval(); d != 24*time.Hour {
		t.Errorf("CurateInterval = %s; want 24h", d)
	}
}

func TestCurateIntervalFromEnv(t *testing.T) {
	t.Setenv("DATABASE_URL", "postgres://env-dsn")
	t.Setenv("CURATE_INTERVAL", "6h")
	c, err := Load(filepath.Join(t.TempDir(), "none.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if c.CurateInterval() != 6*time.Hour {
		t.Errorf("CURATE_INTERVAL env: got %v, want 6h", c.CurateInterval())
	}
}
