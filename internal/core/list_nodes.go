// list_nodes.go answers "what is in here": the browse path, as opposed to
// search and recall, which both need a question first (#489).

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

// ErrNodeCursor denotes a cursor a caller did not get from a previous page.
var ErrNodeCursor = errors.New("invalid node cursor")

// How many entities one page of a listing holds.
const (
	DefaultNodeListLimit = 50
	MaxNodeListLimit     = 200
)

// ListNodesInput narrows a listing. Every field is optional; nothing set lists
// the whole memory, newest first, one page at a time.
type ListNodesInput struct {
	// Project narrows to that project plus global, the lens recall uses.
	Project string
	// Type narrows to one node type, exactly as stored.
	Type string
	// Name keeps the entities whose canonical name or an alias contains it,
	// case ignored. This is a filter box, not a search: no embedding, no
	// ranking, no spelling tolerance.
	Name   string
	Limit  int
	Cursor string
}

// NodeListItem is one entity in a listing with its current relationship count.
type NodeListItem struct {
	model.Node
	EdgeCount int `json:"edge_count"`
}

// NodeList is one page of a listing. NextCursor is empty on the last page.
type NodeList struct {
	Nodes      []NodeListItem `json:"nodes"`
	NextCursor string         `json:"next_cursor,omitempty"`
}

// ListNodes returns one page of the entities a caller may see, newest first.
//
// It is deliberately not a search: a reader opening the memory for the first
// time has no query to type, and an agent paging over the corpus wants a stable
// order, not a ranking. The page is keyset-paged on (created_at, id) rather than
// offset-paged, so a write during the walk cannot make a row repeat or vanish.
func (c *Core) ListNodes(ctx context.Context, in ListNodesInput) (*NodeList, error) {
	limit := in.Limit
	if limit <= 0 {
		limit = DefaultNodeListLimit
	}
	if limit > MaxNodeListLimit {
		limit = MaxNodeListLimit
	}
	after, afterID, err := decodeNodeCursor(in.Cursor)
	if err != nil {
		return nil, err
	}
	_, wall := c.readScope(ctx, in.Project)

	// One row more than the page, to learn whether another page exists without
	// a second count query.
	nodes, err := store.ListNodes(ctx, c.pool, store.NodeFilter{
		Project: in.Project, Type: in.Type, Name: in.Name,
		AfterTime: after, AfterID: afterID, Limit: limit + 1,
	}, wall)
	if err != nil {
		return nil, fmt.Errorf("list nodes: %w", err)
	}
	out := &NodeList{Nodes: []NodeListItem{}}
	if len(nodes) > limit {
		last := nodes[limit-1]
		out.NextCursor = encodeNodeCursor(last.CreatedAt, last.ID)
		nodes = nodes[:limit]
	}
	ids := make([]string, len(nodes))
	for i, n := range nodes {
		ids[i] = n.ID
	}
	counts, err := store.CurrentEdgeCounts(ctx, c.pool, ids, wall)
	if err != nil {
		return nil, fmt.Errorf("edge counts: %w", err)
	}
	for _, n := range nodes {
		out.Nodes = append(out.Nodes, NodeListItem{Node: n, EdgeCount: counts[n.ID]})
	}
	return out, nil
}

// The cursor is the last row's sort key, written plainly rather than encoded:
// a reader of a URL can see what it is, and a caller cannot mistake it for
// something they may compute from.
func encodeNodeCursor(at time.Time, id string) string {
	return at.UTC().Format(time.RFC3339Nano) + "|" + id
}

func decodeNodeCursor(cursor string) (*time.Time, string, error) {
	if cursor == "" {
		return nil, "", nil
	}
	at, id, ok := strings.Cut(cursor, "|")
	if !ok || id == "" {
		return nil, "", fmt.Errorf("%w: expected <time>|<id>", ErrNodeCursor)
	}
	parsed, err := time.Parse(time.RFC3339Nano, at)
	if err != nil {
		return nil, "", fmt.Errorf("%w: %v", ErrNodeCursor, err)
	}
	return &parsed, id, nil
}
