// Hot reload of per-principal tokens: the swappable authenticator and its watcher.

package main

import (
	"context"
	"log"
	"os"
	"os/signal"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/programmism/brainiac/internal/config"
	"github.com/programmism/brainiac/internal/core"
)

// reloadableAuth is a server.PrincipalMatcher backed by an atomically swappable
// authenticator, so SIGHUP can install a new roster while requests are in flight
// (#269).
type reloadableAuth struct {
	p atomic.Pointer[config.PrincipalAuthenticator]
}

func (r *reloadableAuth) store(a *config.PrincipalAuthenticator) { r.p.Store(a) }

func (r *reloadableAuth) Match(token string, now time.Time) *core.Principal {
	return r.p.Load().Match(token, now)
}

// watchReload swaps the live principal roster on each SIGHUP until ctx is done.
// A config that fails to load/validate, or that removed every principal, is
// rejected with a log line and the previous roster stays in force (isolation can
// never silently turn off mid-flight).
func watchReload(ctx context.Context, r *reloadableAuth) {
	hup := make(chan os.Signal, 1)
	signal.Notify(hup, syscall.SIGHUP)
	defer signal.Stop(hup)
	for {
		select {
		case <-ctx.Done():
			return
		case <-hup:
			ncfg, err := config.Load(configPath())
			if err != nil {
				log.Printf("SIGHUP reload rejected (config invalid, keeping current roster): %v", err)
				continue
			}
			na := ncfg.BuildAuthenticator()
			if na == nil {
				log.Printf("SIGHUP reload rejected: roster is now empty; keeping current one (restart to disable isolation)")
				continue
			}
			r.store(na)
			log.Printf("SIGHUP: reloaded %d principal(s) — revocations/rotations/expiry now live", na.Len())
		}
	}
}
