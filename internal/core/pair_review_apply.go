// pair_review_apply.go applies a reviewer's decision about a near pair. Four
// outcomes, and none of them writes anything without a stated reason.

package core

import (
	"context"
	"fmt"

	"github.com/programmism/brainiac/internal/model"
	"github.com/programmism/brainiac/internal/store"
)

// What a reviewer can decide about a near pair.
const (
	PairOutcomeMerge       = "merge"       // one entity written twice
	PairOutcomeDismiss     = "dismiss"     // near, but unrelated; stop asking
	PairOutcomeContradicts = "contradicts" // two entities that disagree
	PairOutcomeLink        = "link"        // a real relationship, now named
)

// PairReviewInput is one decision. Why is required for every outcome: a near
// pair is a number, and a number is not a reason to change the graph.
type PairReviewInput struct {
	AID, BID string
	Outcome  string
	Why      string
	Author   string
	// KeepID names the survivor of a merge; it must be one of the pair.
	KeepID string
	// Type is the relationship for a link outcome.
	Type string
	// Confidence is how sure the reviewer is, 0..1. Nil leaves it unstated.
	// This is where it comes from: a curator saying so. A low value is what
	// "proposed" means, and that is the distinction the column exists for.
	Confidence *float64
}

// ReviewPair applies one decision and records it, so the pair does not come
// back. Nothing here merges on its own — the reviewer names the survivor — and
// nothing writes an edge the reviewer did not ask for.
func (c *Core) ReviewPair(ctx context.Context, in PairReviewInput) error {
	if in.AID == "" || in.BID == "" || in.AID == in.BID {
		return fmt.Errorf("a review needs two distinct node ids")
	}
	if in.Why == "" {
		return fmt.Errorf("a review records why; without one nothing is written")
	}
	if in.Confidence != nil && (*in.Confidence < 0 || *in.Confidence > 1) {
		return fmt.Errorf("confidence runs 0..1, got %g", *in.Confidence)
	}

	var outcome string
	switch in.Outcome {
	case PairOutcomeMerge:
		if in.KeepID != in.AID && in.KeepID != in.BID {
			return fmt.Errorf("merge needs keep_id to be one of the pair")
		}
		drop := in.AID
		if in.KeepID == in.AID {
			drop = in.BID
		}
		if err := c.ApplyMerge(ctx, in.KeepID, drop); err != nil {
			return err
		}
		outcome = store.PairMerged
	case PairOutcomeDismiss:
		outcome = store.PairDismissed
	case PairOutcomeContradicts:
		if err := c.linkReviewedPair(ctx, in, "contradicts"); err != nil {
			return err
		}
		outcome = store.PairContradicts
	case PairOutcomeLink:
		if in.Type == "" {
			return fmt.Errorf("link needs a relationship type")
		}
		if err := c.linkReviewedPair(ctx, in, in.Type); err != nil {
			return err
		}
		outcome = store.PairLinked
	default:
		return fmt.Errorf("unknown outcome %q: use merge, dismiss, contradicts or link", in.Outcome)
	}

	if err := store.RecordPairReview(ctx, c.pool, in.AID, in.BID, outcome, in.Why, in.Author); err != nil {
		return fmt.Errorf("record the review: %w", err)
	}
	c.audit(ctx, "review_pair", in.AID+" "+outcome+" "+in.BID, "")
	return nil
}

// linkReviewedPair writes the edge the reviewer asked for, through Link, so the
// reserved-verb guard and the scope rules apply here exactly as everywhere else.
func (c *Core) linkReviewedPair(ctx context.Context, in PairReviewInput, typ string) error {
	from, err := c.pairEndpoint(ctx, in.AID)
	if err != nil {
		return err
	}
	to, err := c.pairEndpoint(ctx, in.BID)
	if err != nil {
		return err
	}
	// Link resolves its ends by name in one scope, so two nodes that share a
	// name — which is what a cross-scope pair is — would collapse into a single
	// endpoint and write an edge from a node to itself. Those two are either one
	// entity or two, and merge and dismiss are the outcomes that say which (#474).
	if from.CanonicalName == to.CanonicalName {
		return fmt.Errorf("%q names both sides of this pair: decide it with merge or dismiss, "+
			"because a relationship between them cannot be written by name", from.CanonicalName)
	}
	_, err = c.Link(ctx, LinkInput{
		From: from.CanonicalName, Type: typ, To: to.CanonicalName,
		Why: in.Why, Author: in.Author, Confidence: in.Confidence,
		Discriminators: from.Discriminators,
	})
	return err
}

func (c *Core) pairEndpoint(ctx context.Context, id string) (*model.Node, error) {
	n, err := store.GetNodeByID(ctx, c.pool, id)
	if err != nil {
		return nil, fmt.Errorf("load pair endpoint: %w", err)
	}
	if n == nil {
		return nil, fmt.Errorf("node %q not found", id)
	}
	return n, nil
}
