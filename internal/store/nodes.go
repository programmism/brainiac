package store

import (
	"encoding/json"

	"github.com/programmism/brainiac/internal/model"
)

// nodeCols is the shared node column list (without embedding).
const nodeCols = "id, canonical_name, aliases, type, status, discriminators, summary, rollup, created_at, last_confirmed_at, confirmations"

// ScopeFilter is the set of identity scope_keys a read spans. An empty filter
// spans ALL scopes (no lens); otherwise a row matches if its scope_key is in the
// set. "" in the set means the global scope.
type ScopeFilter []string

// AllScopes spans every identity scope (used by dedup-free reads and the WebUI).
func AllScopes() ScopeFilter { return ScopeFilter{} }

// ExactScope matches a single scope_key (used by dedup, which compares like with like).
func ExactScope(scopeKey string) ScopeFilter { return ScopeFilter{scopeKey} }

// LensFor is the soft retrieval lens for a project: the project's own scope plus
// global. An empty project means no lens (all scopes) — preserving cross-project
// search for callers that don't specify one (#119).
func LensFor(project string) ScopeFilter {
	if project == "" {
		return AllScopes()
	}
	return ScopeFilter{"", model.ScopeKey(map[string]string{"project": project})}
}

// arg returns the filter as a non-nil []string for the SQL predicate
//
//	(cardinality($n::text[]) = 0 OR scope_key = ANY($n::text[]))
//
// where an empty array means "all scopes".
func (f ScopeFilter) arg() []string {
	if f == nil {
		return []string{}
	}
	return f
}

// rowScanner is satisfied by both pgx.Row and pgx.Rows.
type rowScanner interface {
	Scan(dest ...any) error
}

// scanNode reads the nodeCols projection into a model.Node.
func scanNode(s rowScanner) (model.Node, error) {
	var (
		n       model.Node
		typ     *string
		status  string
		disc    []byte
		summary *string
		rollup  *string
	)
	if err := s.Scan(&n.ID, &n.CanonicalName, &n.Aliases, &typ, &status, &disc, &summary, &rollup, &n.CreatedAt, &n.LastConfirmedAt, &n.Confirmations); err != nil {
		return n, err
	}
	if typ != nil {
		n.Type = *typ
	}
	n.Summary = deref(summary)
	n.Rollup = deref(rollup)
	if err := decryptInto(&n.Summary); err != nil {
		return n, err
	}
	if err := decryptInto(&n.Rollup); err != nil {
		return n, err
	}
	n.Status = model.Status(status)
	n.Discriminators = decodeDiscriminators(disc)
	return n, nil
}

// decodeDiscriminators unmarshals the jsonb discriminators column; an empty or
// "{}" value yields nil (global).
func decodeDiscriminators(b []byte) map[string]string {
	if len(b) == 0 {
		return nil
	}
	m := map[string]string{}
	if err := json.Unmarshal(b, &m); err != nil || len(m) == 0 {
		return nil
	}
	return m
}
