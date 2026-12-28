// One-shot capture of a relationship and optional endpoint summaries.

package core

import (
	"context"

	"github.com/programmism/brainiac/internal/model"
)

// CaptureInput adds optional endpoint summaries to a link.
type CaptureInput struct {
	LinkInput
	FromSummary string
	ToSummary   string
}

// Capture records optional endpoint summaries and links the endpoints. The
// sub-operations retain their audit entries if a later step fails.
func (c *Core) Capture(ctx context.Context, in CaptureInput) (*model.Edge, error) {
	// Check the verb before remembering anything: the endpoint summaries are
	// written first, so leaving this to Link would refuse the edge and still
	// leave two nodes behind.
	if op, reserved := ReservedRelationOp(in.Type); reserved {
		return nil, ErrReservedRelation{Type: in.Type, Op: op}
	}
	// Before the endpoints, not after: a refusal that has already written two
	// nodes is a refusal that changed the memory.
	if err := validateLinkInput(in.LinkInput); err != nil {
		return nil, err
	}
	for _, endpoint := range []struct{ name, summary string }{
		{in.From, in.FromSummary},
		{in.To, in.ToSummary},
	} {
		if endpoint.summary == "" {
			continue
		}
		if _, err := c.Remember(ctx, RememberInput{
			CanonicalName: endpoint.name, Summary: endpoint.summary, Discriminators: in.Discriminators,
		}); err != nil {
			return nil, err
		}
	}
	edge, err := c.Link(ctx, in.LinkInput)
	if err != nil {
		return nil, err
	}
	c.auditScopedWrite(ctx, "capture", edge.ID, in.Discriminators["project"])
	return edge, nil
}
