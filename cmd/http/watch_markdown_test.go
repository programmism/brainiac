package main

import (
	"context"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/fsnotify/fsnotify"
)

// TestDebounceSweepsCoalescesBurst is the point of the debounce (#436): saving a
// file emits several events and copying a tree emits hundreds, but the expensive
// part — the ingest sweep — must run once per burst, after the filesystem settles.
// Driven by a synthetic channel, so it tests the dispatch logic and not fsnotify's
// (inherently flaky) delivery timing.
func TestDebounceSweepsCoalescesBurst(t *testing.T) {
	const debounce = 40 * time.Millisecond
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	var sweeps atomic.Int32
	events := make(chan string, 16)
	go debounceSweeps(ctx, events, debounce, func() { sweeps.Add(1) })

	for i := 0; i < 5; i++ { // one burst
		events <- "/data/docs/a.md"
	}
	waitFor(t, &sweeps, 1)

	// Nothing more arrives → no further sweeps.
	time.Sleep(3 * debounce)
	if got := sweeps.Load(); got != 1 {
		t.Fatalf("sweeps = %d after a single burst, want 1", got)
	}

	// A later change is its own burst.
	events <- "/data/docs/b.md"
	waitFor(t, &sweeps, 2)
}

// TestDebounceSweepsCancelDropsPending checks that a shutdown mid-debounce does not
// fire a sweep afterwards — the ingest would run against a cancelled context.
func TestDebounceSweepsCancelDropsPending(t *testing.T) {
	const debounce = 50 * time.Millisecond
	ctx, cancel := context.WithCancel(context.Background())

	var sweeps atomic.Int32
	events := make(chan string, 4)
	done := make(chan struct{})
	go func() {
		debounceSweeps(ctx, events, debounce, func() { sweeps.Add(1) })
		close(done)
	}()

	events <- "/data/docs/a.md"
	cancel()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("debounceSweeps did not return after context cancel")
	}
	time.Sleep(2 * debounce)
	if got := sweeps.Load(); got != 0 {
		t.Fatalf("sweeps = %d after cancel, want 0 (pending sweep must be dropped)", got)
	}
}

// TestRelevantEvent pins which filesystem events are worth a sweep: ingestible
// files on content change, plus create/remove/rename of extensionless paths (how a
// directory moving in or out shows up). Chmod and unsupported files are ignored, so
// a `chmod -R` or a stray .swp does not trigger a full re-ingest.
func TestRelevantEvent(t *testing.T) {
	cases := []struct {
		name string
		ev   fsnotify.Event
		want bool
	}{
		{"markdown written", fsnotify.Event{Name: "/data/docs/a.md", Op: fsnotify.Write}, true},
		{"pdf created", fsnotify.Event{Name: "/data/docs/a.pdf", Op: fsnotify.Create}, true},
		{"markdown removed", fsnotify.Event{Name: "/data/docs/a.md", Op: fsnotify.Remove}, true},
		{"editor swap file", fsnotify.Event{Name: "/data/docs/.a.md.swp", Op: fsnotify.Write}, false},
		{"unsupported type", fsnotify.Event{Name: "/data/docs/a.png", Op: fsnotify.Write}, false},
		{"chmod only", fsnotify.Event{Name: "/data/docs/a.md", Op: fsnotify.Chmod}, false},
		{"directory created", fsnotify.Event{Name: "/data/docs/sub", Op: fsnotify.Create}, true},
		{"directory renamed", fsnotify.Event{Name: "/data/docs/sub", Op: fsnotify.Rename}, true},
		{"extensionless write", fsnotify.Event{Name: "/data/docs/sub", Op: fsnotify.Write}, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := relevant(tc.ev); got != tc.want {
				t.Fatalf("relevant(%v) = %v, want %v", tc.ev, got, tc.want)
			}
		})
	}
}

// TestAddTreeWatchesSubdirs covers the non-recursive gap in fsnotify: every
// directory under a root has to be added by hand, or writes in a subfolder are
// never seen. A missing root is not an error — the folder may not exist yet.
func TestAddTreeWatchesSubdirs(t *testing.T) {
	root := t.TempDir()
	for _, d := range []string{"sub", "sub/deeper"} {
		if err := os.MkdirAll(filepath.Join(root, d), 0o755); err != nil {
			t.Fatalf("mkdir: %v", err)
		}
	}
	if err := os.WriteFile(filepath.Join(root, "a.md"), []byte("# a"), 0o644); err != nil {
		t.Fatalf("write: %v", err)
	}

	w, err := fsnotify.NewWatcher()
	if err != nil {
		t.Skipf("fsnotify unavailable in this environment: %v", err)
	}
	defer func() { _ = w.Close() }()

	if got := addTree(w, root); got != 3 { // root + sub + sub/deeper, files excluded
		t.Fatalf("addTree = %d, want 3 directories", got)
	}
	if got := addTree(w, filepath.Join(root, "nope")); got != 0 {
		t.Fatalf("addTree(missing) = %d, want 0 (a missing dir is not an error)", got)
	}
}

// waitFor polls until the counter reaches want, failing the test if it never does.
func waitFor(t *testing.T, n *atomic.Int32, want int32) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if n.Load() == want {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("counter = %d, want %d within the deadline", n.Load(), want)
}
