// The one write that changes a node's identity scope, shared by the verbs that
// need it: disambiguate (adds axes), move (changes the project axis).

package core

import (
	"context"
	"errors"
	"fmt"

	"github.com/programmism/brainiac/internal/model"
	"github.com/programmism/brainiac/internal/store"
)

// errIdentityTaken says a current node already holds the identity a re-scope
// would move into. The callers wrap it, because what to do next differs: a
// disambiguate that collides is a merge, a move that collides is neither.
var errIdentityTaken = errors.New("identity already taken in the target scope")

// rescopeNode rewrites a node's discriminators inside a transaction and reports
// whether anything changed. It refuses, with errIdentityTaken, when a current
// node already occupies the resulting (name, scope) — two entities must never
// be folded into one by a re-scope, which keeps no history of the collision.
//
// The check is read-then-write, so a concurrent writer can still win the race;
// the partial unique index on current nodes (0010) catches that, and the error
// it raises is mapped to the same errIdentityTaken by the store.
func rescopeNode(ctx context.Context, db store.DBTX, node *model.Node, disc map[string]string) (bool, error) {
	newScope := model.ScopeKey(disc)
	if newScope == model.ScopeKey(node.Discriminators) {
		return false, nil
	}
	// Only a current node can collide: identity uniqueness is enforced over
	// current rows (0010), and a historical row is a past version of the entity,
	// which is allowed to sit beside the current one.
	if node.Status == model.StatusCurrent {
		existing, err := store.GetNodeByCanonicalNameScoped(ctx, db, node.CanonicalName, newScope)
		if err != nil {
			return false, fmt.Errorf("collision check: %w", err)
		}
		if existing != nil && existing.ID != node.ID {
			return false, errIdentityTaken
		}
	}
	if err := store.UpdateNodeScope(ctx, db, node.ID, disc); err != nil {
		if errors.Is(err, store.ErrNodeExists) {
			return false, errIdentityTaken
		}
		return false, fmt.Errorf("update scope: %w", err)
	}
	node.Discriminators = disc
	return true, nil
}
