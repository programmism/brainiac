// Command brainiac-http is the deployable app: on boot it loads config,
// connects to Postgres, applies migrations, and serves the HTTP surface
// (health endpoints now; REST/WebUI in #19/#21). A thin adapter over core.
//
// The `healthcheck` subcommand lets the distroless container health-probe
// itself without a shell.
package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/programmism/brainiac/internal/applog"
	"github.com/programmism/brainiac/internal/config"
	"github.com/programmism/brainiac/internal/core"
	"github.com/programmism/brainiac/internal/logbuf"
	"github.com/programmism/brainiac/internal/mcpserver"
	"github.com/programmism/brainiac/internal/plugins/density"
	"github.com/programmism/brainiac/internal/plugins/ollama"
	"github.com/programmism/brainiac/internal/server"
	"github.com/programmism/brainiac/internal/store"
)

func main() {
	if len(os.Args) > 1 {
		switch os.Args[1] {
		case "healthcheck":
			os.Exit(runHealthcheck())
		case "version", "--version":
			fmt.Printf("brainiac-http %s\n", core.Version)
			return
		}
	}
	if err := run(); err != nil {
		log.Fatalf("fatal: %v", err)
	}
}

func run() error {
	// The in-memory ring backs the WebUI Logs tab (#166); config.Load doesn't log,
	// so nothing is lost by configuring the logger from cfg immediately after.
	logs := logbuf.New(0)

	cfg, err := config.Load(configPath())
	if err != nil {
		return err
	}

	// Structured JSON (or text) to stdout, teed into the ring (#258). Docker's
	// json-file driver rotates stdout, so the durable app log survives a crash;
	// the ring is only a WebUI convenience. Bridges stdlib log.Printf, so every
	// existing call site emits the same structured records.
	applog.Setup(os.Stdout, logs, cfg.Logging.Format, cfg.Logging.Level)

	// Optional app-level encryption (#377/#403); no-op when ENCRYPTION_KEY is unset.
	// Retired keys stay readable for rotation until `kb reencrypt` migrates them.
	encKey, err := cfg.ChunkEncryptionKey()
	if err != nil {
		return err
	}
	retiredKeys, err := cfg.RetiredEncryptionKeys()
	if err != nil {
		return err
	}
	if err := store.SetChunkCiphers(encKey, retiredKeys...); err != nil {
		return err
	}

	ctx := context.Background()
	log.Printf("brainiac-http %s: connecting to %s", core.Version, config.RedactedDSN(cfg.Storage.DSN))
	pool, err := store.ConnectWithRetry(ctx, cfg.Storage.DSN, 60*time.Second)
	if err != nil {
		return fmt.Errorf("connect db: %w", err)
	}
	defer pool.Close()

	log.Printf("brainiac-http %s: applying migrations", core.Version)
	if err := store.Migrate(ctx, pool); err != nil {
		return fmt.Errorf("migrate: %w", err)
	}

	embedder := ollama.New(cfg.Embedding.BaseURL, cfg.Embedding.Model, cfg.Embedding.Dims, ollama.WithBatchSize(cfg.Embedding.BatchSize), ollama.WithMaxConcurrency(cfg.Embedding.MaxConcurrency))
	c := core.New(pool, embedder, density.New(), append(extractorOptions(cfg), retrievalOption(cfg))...)

	writable := cfg.Clients.WebUI == "interactive"
	if writable && cfg.HTTP.AuthToken == "" {
		log.Printf("warning: clients.webui=interactive but AUTH_TOKEN is unset — write endpoints stay DISABLED")
	}
	var auth server.PrincipalMatcher
	var reloadable *reloadableAuth
	if a := cfg.BuildAuthenticator(); a != nil {
		reloadable = &reloadableAuth{}
		reloadable.store(a)
		auth = reloadable
		log.Printf("hard isolation ON: %d principal(s) — /api requires a principal token, reads walled per namespace (#120)", a.Len())
	}
	embedderCheck := ollamaChecker(cfg.Embedding.BaseURL, cfg.Embedding.Model)
	// The embedder readiness caveat (still-downloading / unreachable model, #250) is
	// surfaced in the startup banner below, once, so it lands next to the WebUI URL.
	if cfg.RateLimitEnabled() {
		log.Printf("rate limiting ON: %g req/s per client, burst %d (#270)", cfg.HTTP.RateLimitRPS, cfg.EffectiveRateLimitBurst())
	}
	if cfg.Embedding.MaxConcurrency > 0 {
		log.Printf("embed concurrency capped at %d in-flight round-trips to Ollama (#270)", cfg.Embedding.MaxConcurrency)
	}
	// MCP over streamable HTTP (#440), opt-in via MCP_HTTP. Config validation
	// guarantees AuthToken is set and no principals are configured here, so this is
	// a single Layer-1 surface gated by the bearer token in server.New. No Import
	// omits only the ingest tool over HTTP (stdio MCP + CLI keep it, v1 scope).
	// Logs is this process's ring buffer, the same one the WebUI's Logs tab reads.
	var mcpHandler http.Handler
	if cfg.HTTP.MCP {
		mcpSrv := mcpserver.New(c, mcpserver.Options{Logs: logs})
		mcpHandler = mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return mcpSrv }, nil)
		log.Printf("MCP over HTTP ON: POST/GET /mcp behind AUTH_TOKEN — clients can register an HTTP transport that auto-reconnects (#440)")
	}
	handler := server.New(pool, embedderCheck, c, server.Options{
		Writable:       writable,
		AuthToken:      cfg.HTTP.AuthToken,
		Auth:           auth,
		Logs:           logs,
		RateLimitRPS:   cfg.HTTP.RateLimitRPS,
		RateLimitBurst: cfg.EffectiveRateLimitBurst(),
		MCP:            mcpHandler,
	})
	srv := &http.Server{
		Addr:              cfg.HTTP.Addr,
		Handler:           handler,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      60 * time.Second,
		IdleTimeout:       120 * time.Second,
	}

	// Graceful shutdown on SIGINT/SIGTERM.
	shutdownCtx, stop := signal.NotifyContext(ctx, syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	go func() {
		<-shutdownCtx.Done()
		log.Printf("shutting down")
		toCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_ = srv.Shutdown(toCtx)
	}()

	// Hot principal reload on SIGHUP (#269): re-read config and swap the roster
	// atomically, so a revocation, rotation, or expiry edit takes effect without a
	// restart. Only wired under hard isolation. A config that no longer validates —
	// or that dropped principals entirely — is rejected, keeping the live roster.
	if reloadable != nil {
		go watchReload(shutdownCtx, reloadable)
	}

	// Optional background auto-import: drop files in ./data/docs and they appear.
	if d := cfg.AutoImportInterval(); d > 0 {
		go autoImport(shutdownCtx, c, cfg, d)
	}

	// Optional background connector sync (#428): opt-in via SYNC_INTERVAL, re-ingests
	// the configured remote connectors on a timer (the in-process form of `kb sync`).
	// Off by default, so the minimal single-user stack is unchanged.
	if d := cfg.SyncInterval(); d > 0 {
		go autoSync(shutdownCtx, c, cfg, d)
	}

	// Optional background librarian pass: opt-in via CURATE_INTERVAL, proposes and
	// logs the review queue on a timer and applies nothing. Off by default — the
	// queue is for a person to read, and the first pass over a corpus nobody has
	// swept is long.
	if d := cfg.CurateInterval(); d > 0 {
		go autoCurate(shutdownCtx, c, d)
	}

	// Optional filesystem watch (#436): opt-in via WATCH_MARKDOWN, re-ingests the
	// markdown dirs on change instead of waiting for the next auto-import tick. Off
	// by default. The startup sweep is left to autoImport when that is also on, so
	// boot does not ingest twice.
	if cfg.Ingest.WatchMarkdown {
		go watchMarkdown(shutdownCtx, c, cfg, cfg.AutoImportInterval() <= 0)
	}

	logStartupBanner(cfg, writable, embedderCheck)
	if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}
