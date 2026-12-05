// Request logging and per-route metrics middleware.

package server

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"

	"github.com/programmism/brainiac/internal/logbuf"
	"github.com/programmism/brainiac/internal/metrics"
)

// accessLogger returns the request-logging middleware. When a log sink is set,
// each request line is teed into it (alongside stderr) so the WebUI Logs tab
// sees access logs — including 4xx like an auth-rejected write — not just the
// 5xx internal errors the app logs via the standard logger. Without a sink it
// falls back to chi's default logger.
func accessLogger(logs *logbuf.Buffer) func(http.Handler) http.Handler {
	// Structured JSON to stdout (Docker's json-file driver rotates it) so the
	// durable request log survives crashes — the 2000-line in-memory ring is only
	// a WebUI convenience now (#258). Each line carries the chi request-id so a
	// request can be correlated across log lines.
	var out io.Writer = os.Stdout
	if logs != nil {
		out = io.MultiWriter(os.Stdout, logs)
	}
	return middleware.RequestLogger(&jsonLogFormatter{w: out})
}

// jsonLogFormatter renders chi's per-request log as one JSON object per line.
type jsonLogFormatter struct{ w io.Writer }

func (f *jsonLogFormatter) NewLogEntry(r *http.Request) middleware.LogEntry {
	return &jsonLogEntry{
		w:      f.w,
		method: r.Method,
		path:   r.URL.Path, // path only — never the query, which can carry secrets
		remote: r.RemoteAddr,
		reqID:  middleware.GetReqID(r.Context()),
	}
}

type jsonLogEntry struct {
	w                           io.Writer
	method, path, remote, reqID string
}

func (e *jsonLogEntry) Write(status, bytes int, _ http.Header, elapsed time.Duration, _ any) {
	e.emit(map[string]any{
		"level":       "info",
		"msg":         "http_request",
		"method":      e.method,
		"path":        e.path,
		"status":      status,
		"bytes":       bytes,
		"duration_ms": float64(elapsed.Microseconds()) / 1000.0,
		"remote":      e.remote,
	})
}

func (e *jsonLogEntry) Panic(v any, _ []byte) {
	e.emit(map[string]any{
		"level":  "error",
		"msg":    "http_panic",
		"method": e.method,
		"path":   e.path,
		"panic":  fmt.Sprint(v),
	})
}

func (e *jsonLogEntry) emit(rec map[string]any) {
	rec["ts"] = time.Now().UTC().Format(time.RFC3339Nano)
	if e.reqID != "" {
		rec["request_id"] = e.reqID
	}
	b, err := json.Marshal(rec)
	if err != nil {
		return
	}
	_, _ = fmt.Fprintln(e.w, string(b))
}

// routeMetrics records per-route latency and per-status request counts (#259). It
// reads the matched chi route pattern (bounded cardinality, e.g. "/api/search")
// after the handler runs, keeping the metrics package router-agnostic.
func routeMetrics(reg *metrics.Registry) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			start := time.Now()
			sw := &statusRecorder{ResponseWriter: w, status: http.StatusOK}
			next.ServeHTTP(sw, r)
			route := chi.RouteContext(r.Context()).RoutePattern()
			reg.ObserveRoute(route, sw.status, time.Since(start).Seconds())
		})
	}
}

// statusRecorder captures the response status code for the metrics middleware.
type statusRecorder struct {
	http.ResponseWriter
	status      int
	wroteHeader bool
}

func (s *statusRecorder) WriteHeader(code int) {
	if !s.wroteHeader {
		s.status = code
		s.wroteHeader = true
	}
	s.ResponseWriter.WriteHeader(code)
}

func (s *statusRecorder) Write(b []byte) (int, error) {
	s.wroteHeader = true // an implicit 200 if WriteHeader was never called
	return s.ResponseWriter.Write(b)
}

// Flush forwards to the underlying writer when it supports flushing, so the
// wrapper doesn't break streaming/SSE handlers.
func (s *statusRecorder) Flush() {
	if f, ok := s.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

// requestLogger is middleware that binds a logger tagged with the chi request-id
// to the request context, so app logs emitted while handling the request carry the
// same request_id as the access log. Register it after middleware.RequestID.
func requestLogger(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		l := slog.With("request_id", middleware.GetReqID(r.Context()))
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), ctxKey{}, l)))
	})
}

// loggerFrom returns the request-scoped logger bound by requestLogger, or the
// default logger outside a request.
func loggerFrom(ctx context.Context) *slog.Logger {
	if l, ok := ctx.Value(ctxKey{}).(*slog.Logger); ok {
		return l
	}
	return slog.Default()
}
