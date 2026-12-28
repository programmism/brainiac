// Move an entity to another project — the correction for a fact saved under the
// wrong scope (#483).

package core

import (
	"context"
	"errors"
	"fmt"

	"github.com/programmism/brainiac/internal/model"
	"github.com/programmism/brainiac/internal/store"
)

// MoveTarget says where a move puts the entity: a named project, or the global
// pool. Two fields rather than one string, because an omitted argument and an
// empty one decode the same — a caller that forgot the target would otherwise
// silently publish the entity to everyone.
type MoveTarget struct {
	Project string `json:"project,omitempty"`
	Global  bool   `json:"global,omitempty"`
}

func (t MoveTarget) validate() error {
	if t.Global && t.Project != "" {
		return fmt.Errorf("move takes either a project or the global pool, not both")
	}
	if !t.Global && t.Project == "" {
		return fmt.Errorf("move needs a target: a project name, or the global pool stated outright")
	}
	return nil
}

// MoveResult reports what the move did, and what it left behind.
type MoveResult struct {
	Node *model.Node `json:"-"`
	// From and To are project names; empty means the global pool.
	From string `json:"from"`
	To   string `json:"to"`
	// Moved is false when the entity already lived there.
	Moved bool `json:"moved"`
	// CrossingEdges counts the entity's relationships whose other end is now in a
	// different, named project. No write produces one — a project link resolves
	// its endpoint in that project or globally — so each is a relationship this
	// move pulled away from its neighbourhood. An edge to a global entity is not
	// counted: every project may reach the global pool.
	CrossingEdges int `json:"crossing_edges"`
	// SameNameElsewhere lists the projects (empty = global) that also hold a
	// current entity of this name. The move did not touch them; it may have made
	// them a cross-scope pair for the librarian to raise.
	SameNameElsewhere []string `json:"same_name_elsewhere,omitempty"`
}

// MoveNode re-scopes one entity onto another project axis, keeping its
// relationships — they reference it by id and follow it untouched.
//
// Operator-only. Re-scoping the project axis moves an entity across the
// isolation wall, which no principal may do even to its own node (#265); a
// principal that could would be writing into a namespace it does not own.
//
// It refuses when the target project already holds a current entity of that
// name. That case is not a move: it asks for two entities to become one, and a
// re-scope keeps no history of a collision. A merge will not cross two projects
// either (#474) — the two were separate because somebody said so.
func (c *Core) MoveNode(ctx context.Context, nodeID string, to MoveTarget) (*MoveResult, error) {
	if nodeID == "" {
		return nil, fmt.Errorf("move requires a node id")
	}
	if err := to.validate(); err != nil {
		return nil, err
	}
	if PrincipalFrom(ctx) != nil {
		return nil, fmt.Errorf("%w: moving an entity between projects is an operator action", ErrForbiddenNamespace)
	}
	if to.Project != "" {
		if err := model.ValidateDiscriminators(map[string]string{"project": to.Project}); err != nil {
			return nil, err
		}
	}

	res := &MoveResult{To: to.Project}
	err := store.WithTx(ctx, c.pool, func(db store.DBTX) error {
		node, err := c.assertNodeWritable(ctx, db, nodeID)
		if err != nil {
			return err
		}
		res.From = node.Discriminators["project"]
		moved, err := rescopeNode(ctx, db, node, retarget(node.Discriminators, to.Project))
		if err != nil {
			if errors.Is(err, errIdentityTaken) {
				return fmt.Errorf("cannot move %q to %s: an entity of that name is already there — "+
					"a move relocates one entity, it never folds two. %s",
					node.CanonicalName, Where(to.Project), foldAdvice(to.Project))
			}
			return err
		}
		res.Node, res.Moved = node, moved
		return nil
	})
	if err != nil {
		return nil, err
	}

	// Read-only follow-ups, outside the move's transaction: they describe what
	// the memory now looks like and must not be able to fail the move.
	if n, err := store.CountEdgesCrossingProjects(ctx, c.pool, res.Node.ID, to.Project); err == nil {
		res.CrossingEdges = n
	}
	if others, err := store.FindCurrentNodesByName(ctx, c.pool, res.Node.CanonicalName, nil, store.NoWall()); err == nil {
		for _, o := range others {
			if o.ID != res.Node.ID {
				res.SameNameElsewhere = append(res.SameNameElsewhere, o.Discriminators["project"])
			}
		}
	}
	if res.Moved {
		c.audit(ctx, "move_node", res.Node.CanonicalName+": "+Where(res.From)+" -> "+Where(res.To), res.To)
	}
	return res, nil
}

// retarget returns disc with the project axis set to `to`, or dropped entirely
// when `to` is empty (the global pool). The other identity axes — env, client,
// whatever disambiguate wrote — survive the move: they say what this entity is,
// not where it is kept.
func retarget(disc map[string]string, to string) map[string]string {
	out := map[string]string{}
	for k, v := range disc {
		if k != "project" {
			out[k] = v
		}
	}
	if to != "" {
		out["project"] = to
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// foldAdvice is the way out when the target name is taken and the two really are
// one entity. A merge may cross between a project and the global pool but never
// between two projects (#474), so the route into a project runs through global:
// move this entity there, merge the two, then move the survivor on.
func foldAdvice(toProject string) string {
	if toProject == "" {
		return "If they are the same entity, merge them: a merge may cross between a project and the global pool."
	}
	return "If they are the same entity, move this one to the global pool, merge them there, then move the survivor."
}

// Where names a project for a human, including the nameless one. Exported so an
// adapter phrases a move the same way the refusal does.
func Where(project string) string {
	if project == "" {
		return "the global pool"
	}
	return fmt.Sprintf("project %q", project)
}
