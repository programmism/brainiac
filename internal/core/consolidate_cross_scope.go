// Report-only duplicate findings across project scopes.

package core

import (
	"context"

	"github.com/programmism/brainiac/internal/store"
)

// CrossScopeDuplicate is an informational match across project boundaries.
type CrossScopeDuplicate struct {
	Reason string                 `json:"reason"`
	Nodes  []store.CrossScopeNode `json:"nodes"`
}

func (c *Core) crossScopeDuplicates(ctx context.Context) ([]CrossScopeDuplicate, error) {
	// This graph-wide diagnostic is only available to unwalled callers.
	if PrincipalFrom(ctx) != nil {
		return nil, nil
	}
	groups, err := store.FindCrossScopeDuplicates(ctx, c.pool)
	if err != nil {
		return nil, err
	}
	groups, err = c.dropDecidedCrossScope(ctx, groups)
	if err != nil {
		return nil, err
	}
	findings := make([]CrossScopeDuplicate, 0, len(groups))
	for _, group := range groups {
		findings = append(findings, CrossScopeDuplicate{Reason: "cross-scope", Nodes: group})
	}
	return findings, nil
}
