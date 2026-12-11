// Node name text, write-time indexing, and the maintenance sweep.

package core

import (
	"context"
	"fmt"
	"log/slog"
	"strings"

	"github.com/programmism/brainiac/internal/model"
	"github.com/programmism/brainiac/internal/store"
)

func nodeNameText(node model.Node) string {
	var parts, aliases []string
	for _, field := range []string{node.Type, node.CanonicalName} {
		if strings.TrimSpace(field) != "" {
			parts = append(parts, field)
		}
	}
	for _, alias := range node.Aliases {
		if strings.TrimSpace(alias) != "" {
			aliases = append(aliases, alias)
		}
	}
	if len(aliases) > 0 {
		parts = append(parts, strings.Join(aliases, ", "))
	}
	return strings.Join(parts, " · ")
}

// refreshNodeNames indexes committed graph writes. Name vectors are a derived
// retrieval aid, so an unavailable embedder leaves them for the maintenance sweep.
func (c *Core) refreshNodeNames(ctx context.Context, nodes ...model.Node) {
	if c.embedder == nil || len(nodes) == 0 {
		return
	}
	if _, err := c.writeNodeNameEmbeddings(ctx, nodes); err != nil {
		slog.WarnContext(ctx, "could not refresh node name embeddings", "nodes", len(nodes))
	}
}

// ReembedNodeNames rebuilds name vectors across all scopes and statuses, even
// for nodes with no summary. Returns the number of writes before any failure.
func (c *Core) ReembedNodeNames(ctx context.Context) (int, error) {
	if c.embedder == nil {
		return 0, fmt.Errorf("re-embed node names: no embedder configured")
	}

	updated := 0
	for after := ""; ; {
		nodes, err := store.NodeNamesForReembed(ctx, c.pool, after, reembedBatch)
		if err != nil {
			return updated, fmt.Errorf("read node names: %w", err)
		}
		n, err := c.writeNodeNameEmbeddings(ctx, nodes)
		updated += n
		if err != nil || len(nodes) < reembedBatch {
			return updated, err
		}
		after = nodes[len(nodes)-1].ID
	}
}

func (c *Core) writeNodeNameEmbeddings(ctx context.Context, nodes []model.Node) (int, error) {
	texts := make([]string, 0, len(nodes))
	inputs := make([]model.Node, 0, len(nodes))
	for _, node := range nodes {
		if text := nodeNameText(node); text != "" {
			texts = append(texts, text)
			inputs = append(inputs, node)
		}
	}
	embs, err := c.embedTexts(ctx, texts)
	if err != nil {
		return 0, fmt.Errorf("embed node names: %w", err)
	}
	updated := 0
	for i, node := range inputs {
		if len(embs[i]) == 0 {
			return updated, fmt.Errorf("embed node name %s: empty embedding", node.ID)
		}
		written, err := store.UpdateNodeNameEmbedding(ctx, c.pool, node, embs[i])
		if err != nil {
			return updated, fmt.Errorf("write node name embedding %s: %w", node.ID, err)
		}
		if written {
			updated++
		}
	}
	return updated, nil
}
