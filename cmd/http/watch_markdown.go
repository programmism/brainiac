package main

import (
	"context"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"time"

	"github.com/fsnotify/fsnotify"

	"github.com/programmism/brainiac/internal/config"
	"github.com/programmism/brainiac/internal/core"
	"github.com/programmism/brainiac/internal/doctext"
)

// watchDebounce is how long the watcher waits for the filesystem to go quiet
// before sweeping. An editor's save is several events (write, rename, chmod), and
// copying a folder in is hundreds — one sweep after the burst is both cheaper and
// more correct than one per event, since a sweep mid-copy would ingest half a tree.
const watchDebounce = 2 * time.Second

// watchEventBuffer is the queue between fsnotify and the debouncer. Events are
// only a "something changed" signal — the sweep re-reads every dir anyway — so a
// full buffer drops the extra signal instead of blocking fsnotify's own channel
// (whose overflow would cost real events).
const watchEventBuffer = 64

// watchMarkdown ingests markdown dirs on filesystem change instead of on a timer
// (#436): a file dropped into ./data/docs appears in memory seconds later rather
// than at the next interval. Opt-in via WATCH_MARKDOWN; off by default.
//
// It reuses markdownSweep, so a change triggers exactly the incremental multi-root
// pass autoImport runs — including deletion propagation when INGEST_PRUNE_DELETED
// is on. Sweeping every dir (rather than just the one that changed) is what keeps
// deletion propagation correct: the prune step compares against a seen-set that has
// to cover all roots (#391).
//
// initialSweep does one pass at startup so files added while the process was down
// are picked up; the caller passes false when autoImport is also enabled and has
// already done it.
func watchMarkdown(ctx context.Context, c *core.Core, cfg *config.Config, initialSweep bool) {
	sweep := markdownSweep(ctx, c, cfg)
	if initialSweep {
		sweep()
	}

	w, err := fsnotify.NewWatcher()
	if err != nil {
		log.Printf("watch-markdown: cannot start watcher: %v (falling back to no watch)", err)
		return
	}
	defer func() { _ = w.Close() }()

	dirs := markdownDirs(cfg)
	watched := 0
	for _, d := range dirs {
		watched += addTree(w, d)
	}
	if watched == 0 {
		log.Printf("watch-markdown: none of %v exist yet; nothing to watch", dirs)
		return
	}
	log.Printf("watch-markdown enabled: %d dir(s) under %v, %s debounce", watched, dirs, watchDebounce)

	events := make(chan string, watchEventBuffer)
	go relayEvents(ctx, w, events)
	debounceSweeps(ctx, events, watchDebounce, sweep)
}

// relayEvents forwards interesting fsnotify events onto a plain channel, keeping
// the fsnotify plumbing (recursion, op filtering, error logging) out of the
// debounce loop so that loop stays testable with a synthetic channel.
func relayEvents(ctx context.Context, w *fsnotify.Watcher, out chan<- string) {
	for {
		select {
		case <-ctx.Done():
			return
		case ev, ok := <-w.Events:
			if !ok {
				return
			}
			// fsnotify is not recursive: a newly created subdirectory has to be
			// added by hand, or files written into it later are invisible.
			if ev.Has(fsnotify.Create) && isDir(ev.Name) {
				addTree(w, ev.Name)
			}
			if !relevant(ev) {
				continue
			}
			select {
			case out <- ev.Name:
			default: // a burst is already queued; the sweep coalesces it anyway
			}
		case err, ok := <-w.Errors:
			if !ok {
				return
			}
			log.Printf("watch-markdown: %v", err)
		}
	}
}

// relevant filters the events worth a sweep: content changes to files the doctext
// layer can actually ingest (#234), plus create/remove/rename of anything without a
// file extension — which is how a directory being moved in or out shows up, and the
// only signal that a whole tree appeared. Chmod is ignored (it never changes text).
func relevant(ev fsnotify.Event) bool {
	if ev.Op == fsnotify.Chmod {
		return false
	}
	if doctext.Supported(ev.Name) {
		return true
	}
	return filepath.Ext(ev.Name) == "" && ev.Has(fsnotify.Create|fsnotify.Remove|fsnotify.Rename)
}

// debounceSweeps calls sweep once per quiet period: every event restarts the timer,
// so a burst of writes collapses into a single ingest that runs once the burst ends.
func debounceSweeps(ctx context.Context, events <-chan string, debounce time.Duration, sweep func()) {
	var timer *time.Timer
	var fire <-chan time.Time
	defer func() {
		if timer != nil {
			timer.Stop()
		}
	}()
	for {
		select {
		case <-ctx.Done():
			return
		case _, ok := <-events:
			if !ok {
				return
			}
			if timer != nil {
				timer.Stop()
			}
			timer = time.NewTimer(debounce)
			fire = timer.C
		case <-fire:
			fire = nil
			sweep()
		}
	}
}

// addTree watches root and every directory under it, returning how many were added.
// A missing root is not an error: the folder may simply not exist yet (the same
// posture markdown ingest takes), and the operator can create it later.
func addTree(w *fsnotify.Watcher, root string) int {
	added := 0
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil // unreadable subtree — skip it, keep watching the rest
		}
		if !d.IsDir() {
			return nil
		}
		if aerr := w.Add(path); aerr != nil {
			log.Printf("watch-markdown: cannot watch %s: %v", path, aerr)
			return nil
		}
		added++
		return nil
	})
	if err != nil {
		log.Printf("watch-markdown: cannot walk %s: %v", root, err)
	}
	return added
}

func isDir(path string) bool {
	fi, err := os.Stat(path)
	return err == nil && fi.IsDir()
}
