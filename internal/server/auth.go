// Authentication middleware: the shared bearer token and per-token principals.

package server

import (
	"crypto/subtle"
	"net/http"
	"strings"
	"time"

	"github.com/programmism/brainiac/internal/core"
)

type stringError string

func (e stringError) Error() string { return string(e) }

const (
	errMissingQ         = stringError("missing required query parameter 'q'")
	errMissingNodeRef   = stringError("missing required query parameter 'name' or 'id'")
	errNodeNotFound     = stringError("entity not found")
	errUnauthorized     = stringError("unauthorized")
	errNotFound         = stringError("not found")
	errMethodNotAllowed = stringError("method not allowed")
	errRateLimited      = stringError("rate limit exceeded")
)

// bearerAuth requires a matching `Authorization: Bearer <token>` header.
func bearerAuth(token string) func(http.Handler) http.Handler {
	want := []byte("Bearer " + token)
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			got := []byte(r.Header.Get("Authorization"))
			if subtle.ConstantTimeCompare(got, want) != 1 {
				writeError(r.Context(), w, http.StatusUnauthorized, errUnauthorized)
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}

// PrincipalMatcher resolves a presented bearer token to its principal at a given
// time, or nil. Implemented by config.PrincipalAuthenticator (and a reloadable
// wrapper for hot revocation/rotation, #269). Passing now lets the matcher honor
// per-token expiry against the wall clock.
type PrincipalMatcher interface {
	Match(token string, now time.Time) *core.Principal
}

// principalAuth (Layer 2, #120) requires a bearer token the matcher recognizes
// and binds that principal to the request context for core enforcement. The
// matcher's comparison is constant-time and honors expiry/revocation (#269).
func principalAuth(m PrincipalMatcher) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			// Capabilities stays public so the WebUI can discover that a token is
			// required before it has one (booleans only, no memory data).
			if r.Method == http.MethodGet && r.URL.Path == "/api/capabilities" {
				next.ServeHTTP(w, r)
				return
			}
			match := m.Match(bearerToken(r.Header.Get("Authorization")), time.Now())
			if match == nil {
				writeError(r.Context(), w, http.StatusUnauthorized, errUnauthorized)
				return
			}
			next.ServeHTTP(w, r.WithContext(core.WithPrincipal(r.Context(), match)))
		})
	}
}

// bearerToken extracts the token from an "Authorization: Bearer <token>" header,
// or "" if the scheme isn't Bearer. The scheme check isn't constant-time, but it
// leaks only the scheme, never token bytes — the matcher compares the token in
// constant time.
func bearerToken(header string) string {
	const prefix = "Bearer "
	if !strings.HasPrefix(header, prefix) {
		return ""
	}
	return header[len(prefix):]
}
