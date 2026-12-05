// Per-token principal identities (#120): config shape, token hashing, and the authenticator the HTTP layer matches against.

package config

import (
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"time"

	"github.com/programmism/brainiac/internal/core"
)

// PrincipalConfig maps one bearer token to a hard-isolation identity (#120): the
// project namespaces it may read and the single namespace its writes are pinned
// to. Token is a secret — prefer PRINCIPAL_TOKEN_<NAME> in the environment.
type PrincipalConfig struct {
	Name  string   `yaml:"name"`
	Read  []string `yaml:"read"`  // project namespaces; "" or "global" = shared/global
	Write string   `yaml:"write"` // single write target namespace
	Token string   `yaml:"token,omitempty"`
	// TokenSHA256 is the hash-at-rest alternative to Token (#269): store the
	// SHA-256 (hex) of the bearer token instead of the secret itself, so a leaked
	// config.yaml never contains a live credential. Exactly one of Token /
	// TokenSHA256 must be set. Generate with `brainiac token hash`.
	TokenSHA256 string `yaml:"token_sha256,omitempty"`
	// Expires is an optional RFC3339 timestamp after which the token stops
	// authenticating (#269); empty = never. Enforced per request against the wall
	// clock, so expiry is "hot" — no restart needed.
	Expires string `yaml:"expires,omitempty"`
	// Revoked, when true, hard-disables the token (#269). Combined with SIGHUP
	// reload (HTTP) this is hot revocation without a restart.
	Revoked bool `yaml:"revoked,omitempty"`
	// MaxNodes / MaxChunks cap the namespace's row counts (#186). 0 = unlimited.
	MaxNodes  int `yaml:"max_nodes,omitempty"`
	MaxChunks int `yaml:"max_chunks,omitempty"`
}

// resolvedTokenHash returns the SHA-256 the presented bearer token is compared
// against: the decoded token_sha256, or SHA-256(token). ok is false when neither
// is set or token_sha256 is not 32 bytes of hex.
func (p PrincipalConfig) resolvedTokenHash() (sum [32]byte, ok bool) {
	switch {
	case p.TokenSHA256 != "":
		b, err := hex.DecodeString(p.TokenSHA256)
		if err != nil || len(b) != len(sum) {
			return sum, false
		}
		copy(sum[:], b)
		return sum, true
	case p.Token != "":
		return sha256.Sum256([]byte(p.Token)), true
	default:
		return sum, false
	}
}

// expiresAt parses the optional Expires timestamp; a zero time means "never".
func (p PrincipalConfig) expiresAt() (time.Time, error) {
	if p.Expires == "" {
		return time.Time{}, nil
	}
	return time.Parse(time.RFC3339, p.Expires)
}

// PrincipalsEnabled reports whether hard isolation (Layer 2) is configured.
func (c *Config) PrincipalsEnabled() bool { return len(c.Principals) > 0 }

func (p PrincipalConfig) corePrincipal() *core.Principal {
	return &core.Principal{Name: p.Name, Read: p.ReadNamespaces(), Write: p.Write, MaxNodes: p.MaxNodes, MaxChunks: p.MaxChunks}
}

// PrincipalAuthenticator resolves a presented bearer token to its principal,
// honoring hash-at-rest, expiry and revocation (#269). It is immutable after
// BuildAuthenticator and safe for concurrent use; hot reload swaps the whole
// value (see the HTTP server's SIGHUP handler).
type PrincipalAuthenticator struct {
	entries []principalEntry
}

type principalEntry struct {
	hash    [32]byte // SHA-256 the presented token is compared against
	p       *core.Principal
	expires time.Time // zero = never
	revoked bool
}

// BuildAuthenticator compiles the roster into a matcher for per-request auth, or
// nil when hard isolation is off. It assumes the config already passed Validate,
// so token hashes resolve and timestamps parse; anything malformed is skipped
// defensively (it can then never authenticate).
func (c *Config) BuildAuthenticator() *PrincipalAuthenticator {
	if !c.PrincipalsEnabled() {
		return nil
	}
	a := &PrincipalAuthenticator{entries: make([]principalEntry, 0, len(c.Principals))}
	for _, p := range c.Principals {
		sum, ok := p.resolvedTokenHash()
		if !ok {
			continue
		}
		exp, err := p.expiresAt()
		if err != nil {
			continue
		}
		a.entries = append(a.entries, principalEntry{hash: sum, p: p.corePrincipal(), expires: exp, revoked: p.Revoked})
	}
	return a
}

// Match returns the principal for a presented bearer token at time now, or nil
// if no token matches or the match is revoked/expired. Comparison is
// constant-time over the whole roster so timing never reveals which token, if
// any, was close.
func (a *PrincipalAuthenticator) Match(token string, now time.Time) *core.Principal {
	if a == nil || token == "" {
		return nil
	}
	sum := sha256.Sum256([]byte(token))
	var match *core.Principal
	for i := range a.entries {
		e := &a.entries[i]
		hit := subtle.ConstantTimeCompare(e.hash[:], sum[:]) == 1
		if hit && !e.revoked && (e.expires.IsZero() || now.Before(e.expires)) {
			match = e.p
		}
	}
	return match
}

// Len reports how many principals the matcher holds (0 after a reload emptied the
// roster).
func (a *PrincipalAuthenticator) Len() int {
	if a == nil {
		return 0
	}
	return len(a.entries)
}

// PrincipalByName returns the configured principal with the given name as a core
// principal, or nil.
func (c *Config) PrincipalByName(name string) *core.Principal {
	for _, p := range c.Principals {
		if p.Name == name {
			return &core.Principal{Name: p.Name, Read: p.ReadNamespaces(), Write: p.Write, MaxNodes: p.MaxNodes, MaxChunks: p.MaxChunks}
		}
	}
	return nil
}

// PrincipalByToken returns the configured principal whose bearer token matches, or
// nil. Used by MCP to bind its process-wide principal from a secret token — so
// knowing a principal's NAME is not enough to assume its identity (#266). Honors
// hash-at-rest, expiry and revocation (#269), evaluated once at process start.
func (c *Config) PrincipalByToken(token string) *core.Principal {
	return c.BuildAuthenticator().Match(token, time.Now())
}

// ReadNamespaces returns the principal's read set with the "global" alias
// normalized to "" (the empty-discriminator scope the core matches on).
func (p PrincipalConfig) ReadNamespaces() []string {
	out := make([]string, 0, len(p.Read))
	for _, ns := range p.Read {
		if ns == "global" {
			ns = ""
		}
		out = append(out, ns)
	}
	return out
}
