// Operations tools: health, system_status, logs, graph — the read-only half of
// what the WebUI shows an operator, so an agent can diagnose the deployment it
// is writing into instead of asking a human to open a browser.

package mcpserver

import (
	"context"
	"fmt"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/programmism/brainiac/internal/core"
)

// LogSource is the bounded in-memory log ring the app tees its logs into
// (internal/logbuf). Only the HTTP process has one — the stdio MCP binary logs
// to its own stderr — so the logs tool is registered only when one is supplied.
type LogSource interface {
	Lines(limit int) []string
}

type healthIn struct{}

type healthOut struct {
	ChunksHot           int     `json:"chunks_hot"`
	ChunksCold          int     `json:"chunks_cold"`
	Nodes               int     `json:"nodes"`
	NodesHistorical     int     `json:"nodes_historical"`
	Edges               int     `json:"edges"`
	EdgesHistorical     int     `json:"edges_historical"`
	EdgesStale          int     `json:"edges_stale"`
	ReviewQueue         int     `json:"review_queue"`
	EdgesPerNode        float64 `json:"edges_per_node"`
	PercentNodesHistory float64 `json:"percent_nodes_historical"`
	PercentEdgesStale   float64 `json:"percent_edges_stale"`
	VectorIndexBytes    int64   `json:"vector_index_bytes,omitempty"`
}

func healthTool(c *core.Core) mcp.ToolHandlerFor[healthIn, healthOut] {
	return func(ctx context.Context, _ *mcp.CallToolRequest, _ healthIn) (*mcp.CallToolResult, healthOut, error) {
		m, err := c.Health(ctx)
		if err != nil {
			return nil, healthOut{}, err
		}
		out := healthOut{
			ChunksHot: m.ChunksHot, ChunksCold: m.ChunksCold,
			Nodes: m.Nodes, NodesHistorical: m.NodesHistorical,
			Edges: m.Edges, EdgesHistorical: m.EdgesHistorical, EdgesStale: m.EdgesStale,
			ReviewQueue: m.ReviewQueue, EdgesPerNode: m.EdgesPerNode,
			PercentNodesHistory: m.PercentNodesHistory, PercentEdgesStale: m.PercentEdgesStale,
		}
		// Index size is a separate query and non-fatal: a health answer without it
		// still tells the caller what the corpus looks like.
		if n, err := c.IndexSizeBytes(ctx); err == nil {
			out.VectorIndexBytes = n
		}
		return text(fmt.Sprintf("%d nodes, %d edges (%d stale), %d hot chunks, %d awaiting review",
			m.Nodes, m.Edges, m.EdgesStale, m.ChunksHot, m.ReviewQueue)), out, nil
	}
}

type systemStatusIn struct{}

type systemStatusOut struct {
	Status            string   `json:"status"` // ok | warn | critical
	Warnings          []string `json:"warnings,omitempty"`
	UptimeSeconds     int64    `json:"uptime_seconds"`
	Goroutines        int      `json:"goroutines"`
	HeapAllocBytes    uint64   `json:"heap_alloc_bytes"`
	MemLimitBytes     uint64   `json:"mem_limit_bytes,omitempty"`
	MemUsedBytes      uint64   `json:"mem_used_bytes,omitempty"`
	MemUsedPercent    float64  `json:"mem_used_percent,omitempty"`
	DatabaseSizeBytes int64    `json:"database_size_bytes"`
	VectorIndexBytes  int64    `json:"vector_index_bytes"`
	ActiveConnections int      `json:"active_connections"`
	MaxConnections    int      `json:"max_connections"`
	PoolAcquired      int32    `json:"pool_acquired"`
	PoolMax           int32    `json:"pool_max"`
}

func systemStatusTool(c *core.Core) mcp.ToolHandlerFor[systemStatusIn, systemStatusOut] {
	return func(ctx context.Context, _ *mcp.CallToolRequest, _ systemStatusIn) (*mcp.CallToolResult, systemStatusOut, error) {
		m, err := c.SystemMetrics(ctx)
		if err != nil {
			return nil, systemStatusOut{}, err
		}
		out := systemStatusOut{
			Status: m.Status, Warnings: m.Warnings, UptimeSeconds: m.UptimeSeconds,
			Goroutines: m.Process.Goroutines, HeapAllocBytes: m.Process.HeapAllocBytes,
			MemLimitBytes: m.Container.MemLimitBytes, MemUsedBytes: m.Container.MemUsedBytes,
			MemUsedPercent:    m.Container.UsedPercent,
			DatabaseSizeBytes: m.DB.DatabaseSizeBytes, VectorIndexBytes: m.DB.VectorIndexBytes,
			ActiveConnections: m.DB.ActiveConnections, MaxConnections: m.DB.MaxConnections,
			PoolAcquired: m.DB.Pool.Acquired, PoolMax: m.DB.Pool.Max,
		}
		return text(fmt.Sprintf("status %s (%d warning(s)), up %ds", m.Status, len(m.Warnings), m.UptimeSeconds)), out, nil
	}
}

type logsIn struct {
	Limit int `json:"limit,omitempty" jsonschema:"how many of the most recent lines to return (default 100, the ring holds ~2000)"`
}
type logsOut struct {
	Lines []string `json:"lines"`
}

func logsTool(src LogSource) mcp.ToolHandlerFor[logsIn, logsOut] {
	return func(_ context.Context, _ *mcp.CallToolRequest, in logsIn) (*mcp.CallToolResult, logsOut, error) {
		if in.Limit <= 0 {
			in.Limit = 100
		}
		lines := src.Lines(in.Limit)
		return text(fmt.Sprintf("%d log line(s)", len(lines))), logsOut{Lines: lines}, nil
	}
}

type graphIn struct {
	Limit int `json:"limit,omitempty" jsonschema:"maximum number of nodes to return (default 200)"`
}
type graphNodeDTO struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Type string `json:"type,omitempty"`
}
type graphEdgeDTO struct {
	From string `json:"from"`
	To   string `json:"to"`
	Type string `json:"type"`
	Why  string `json:"why,omitempty"`
}
type graphOut struct {
	Nodes []graphNodeDTO `json:"nodes"`
	Edges []graphEdgeDTO `json:"edges"`
}

func graphTool(c *core.Core) mcp.ToolHandlerFor[graphIn, graphOut] {
	return func(ctx context.Context, _ *mcp.CallToolRequest, in graphIn) (*mcp.CallToolResult, graphOut, error) {
		v, err := c.Graph(ctx, in.Limit)
		if err != nil {
			return nil, graphOut{}, err
		}
		out := graphOut{Nodes: make([]graphNodeDTO, 0, len(v.Nodes)), Edges: make([]graphEdgeDTO, 0, len(v.Edges))}
		for _, n := range v.Nodes {
			out.Nodes = append(out.Nodes, graphNodeDTO{ID: n.ID, Name: n.Name, Type: n.Type})
		}
		for _, e := range v.Edges {
			out.Edges = append(out.Edges, graphEdgeDTO{From: e.From, To: e.To, Type: e.Type, Why: e.Why})
		}
		return text(fmt.Sprintf("%d node(s), %d edge(s)", len(out.Nodes), len(out.Edges))), out, nil
	}
}
