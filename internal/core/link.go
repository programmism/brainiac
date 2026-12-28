package core

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/programmism/brainiac/internal/model"
	"github.com/programmism/brainiac/internal/store"
)

// validateLinkInput refuses what a caller got wrong, before anything is
// written. It is a function rather than two lines inside Link because Capture
// creates the endpoints first and must refuse before it does: otherwise a
// rejected capture leaves two nodes behind and says it failed.
//
// The reason is the point of the memory, not a nicety: an edge without it
// records that two things are related and loses why anybody said so (§4.3).
// The check lives in the core so every way in meets it — the HTTP route
// enforced it alone, while the MCP tools and the CLI wrote reasonless edges
// without complaint (#521). Whitespace is not a reason.
func validateLinkInput(in LinkInput) error {
	if in.From == "" || in.To == "" || in.Type == "" {
		return invalidInput{"link requires from, to, and type"}
	}
	if strings.TrimSpace(in.Why) == "" {
		return invalidInput{"link requires a why: a relationship without its reason is not worth storing"}
	}
	return nil
}

// LinkInput describes an edge to create between two nodes named by canonical
// name. Missing endpoints are created. Why + provenance + author are the value
// triple (§4.3).
type LinkInput struct {
	From          string
	Type          string
	To            string
	Why           string
	SourceURI     string
	SourceLocator map[string]any
	Author        string
	// Discriminators scope both endpoints' identity (project, env, …). Empty =
	// global. An endpoint is looked for in that scope first and globally second,
	// so a project fact can point at a shared entity (#116/#117, #470).
	Discriminators map[string]string
	// AssertedAt is when the claim was made, for a relationship read out of a
	// dated source. Zero means now. A repeat never moves it; only a caller
	// naming the date corrects it.
	AssertedAt time.Time
	// Confidence is how sure the writer is, 0..1, or nil when nobody said.
	Confidence *float64
}

// ErrReservedRelation is returned when a link names a verb that an operation
// already records. It names that operation, so a caller can switch to it.
type ErrReservedRelation struct {
	Type string
	Op   string
}

func (e ErrReservedRelation) Error() string {
	return fmt.Sprintf("%q is recorded by the %s operation, not by a link: "+
		"use %s so the replaced or merged side is handled too", e.Type, e.Op, e.Op)
}

// Link creates an edge and any missing endpoints in one transaction.
// Each new endpoint uses its canonical name as a fallback summary.
func (c *Core) Link(ctx context.Context, in LinkInput) (*model.Edge, error) {
	in.Type = normalizeType(in.Type) // canonicalize separator/case variants (#156)
	if err := validateLinkInput(in); err != nil {
		return nil, err
	}
	// A verb that an operation already records must not become a plain edge:
	// the edge alone would miss what the operation also does — retiring the
	// replaced node, keeping a merged node's aliases — and leave the graph
	// saying a replacement happened while both sides stay current.
	if op, reserved := ReservedRelationOp(in.Type); reserved {
		return nil, ErrReservedRelation{Type: in.Type, Op: op}
	}
	if err := model.ValidateDiscriminators(in.Discriminators); err != nil {
		return nil, err
	}
	disc, err := c.pinWrite(ctx, in.Discriminators)
	if err != nil {
		return nil, err
	}
	in.Discriminators = disc
	edge := &model.Edge{
		Type:          in.Type,
		Why:           in.Why,
		SourceURI:     in.SourceURI,
		SourceLocator: in.SourceLocator,
		Author:        in.Author,
		AssertedAt:    in.AssertedAt,
		Confidence:    in.Confidence,
	}
	if err := c.insertLink(ctx, in, edge); err != nil {
		return nil, err
	}
	c.audit(ctx, "link", in.From+" -"+in.Type+"-> "+in.To, in.Discriminators["project"])
	return edge, nil
}

// insertLink prepares embeddings only when a scoped lookup misses. A miss
// rolls back the transaction before calling the embedder. Each distinct name
// can request an embedding once, and the final transaction rechecks identity.
func (c *Core) insertLink(ctx context.Context, in LinkInput, edge *model.Edge) error {
	scope := model.ScopeKey(in.Discriminators)
	embeddings := make(map[string][]float32, 2)
	if c.embedder == nil {
		embeddings[in.From], embeddings[in.To] = nil, nil
	}
	// A global endpoint is only in reach when the caller may read global at all.
	global := scope != "" && c.mayResolveGlobal(ctx)
	for {
		err := store.WithTx(ctx, c.pool, func(db store.DBTX) error {
			from, err := ensureNode(ctx, db, in.From, scope, global, in.Discriminators, embeddings)
			if err != nil {
				return fmt.Errorf("resolve from-node: %w", err)
			}
			to, err := ensureNode(ctx, db, in.To, scope, global, in.Discriminators, embeddings)
			if err != nil {
				return fmt.Errorf("resolve to-node: %w", err)
			}
			edge.FromID = from.ID
			edge.ToID = to.ID
			return store.InsertEdge(ctx, db, edge)
		})
		var missing endpointNeedsEmbedding
		if !errors.As(err, &missing) {
			return err
		}
		name := string(missing)
		emb, err := c.embedSummary(ctx, name)
		if err != nil {
			return fmt.Errorf("prepare link endpoint %q: %w", name, err)
		}
		embeddings[name] = emb
	}
}

type endpointNeedsEmbedding string

func (e endpointNeedsEmbedding) Error() string { return "endpoint needs an embedding: " + string(e) }

// ensureNode resolves a current node in scope or inserts a name-only summary
// with its prepared embedding. The endpoint name supplies the entire text.
func ensureNode(ctx context.Context, db store.DBTX, name, scope string, global bool, disc map[string]string, embeddings map[string][]float32) (*model.Node, error) {
	n, err := store.GetNodeByCanonicalNameScoped(ctx, db, name, scope)
	if err != nil {
		return nil, err
	}
	if n != nil {
		return n, nil
	}
	// The scope has no node by that name — look globally before making one. A
	// vendor, a standard or a shared tool is stored once, without a project, and
	// a project fact has to be able to point at it; creating a scoped copy
	// instead splits the entity's neighbourhood in two (#470).
	//
	// The project's own node always wins, and nothing resolves the other way: a
	// global link never reaches into a project. A walled caller that cannot read
	// global does not reach it either (#472).
	if global {
		global, err := store.GetNodeByCanonicalNameScoped(ctx, db, name, "")
		if err != nil {
			return nil, err
		}
		if global != nil {
			return global, nil
		}
	}
	// A new endpoint counts against the namespace node quota (#186); count within
	// the tx so the two endpoints of one link see each other.
	if err := checkNodeQuota(ctx, db); err != nil {
		return nil, err
	}
	emb, ready := embeddings[name]
	if !ready {
		return nil, endpointNeedsEmbedding(name)
	}
	n = &model.Node{
		CanonicalName:    name,
		Discriminators:   disc,
		Summary:          name,
		SummaryEmbedding: emb,
	}
	if nodeNameText(*n) != "" {
		n.NameEmbedding = emb // both document inputs are the canonical name
	}
	if err := store.InsertNode(ctx, db, n); err != nil {
		if errors.Is(err, store.ErrNodeExists) {
			// Concurrent create won the race — reuse the existing node (#220).
			existing, lookupErr := store.GetNodeByCanonicalNameScoped(ctx, db, name, scope)
			if lookupErr != nil || existing != nil {
				return existing, lookupErr
			}
		}
		return nil, err
	}
	return n, nil
}
