package core

import (
	"context"
	"hash/fnv"
	"math"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/programmism/brainiac/internal/plugins"
)

// angleEmbedder gives the test exact control over cosine distances: a fixture text
// is placed at a chosen angle in the plane of dims 0/1, so the distance between two
// fixtures is exactly 1-cos(Δθ). Anything not in the fixture map falls back to a
// one-hot in dims 2..767 — orthogonal to every fixture and to every other unknown
// text, so an unintended lookup miss shows up as "did not merge", never as a
// coincidental merge.
type angleEmbedder struct{ angles map[string]float64 }

func (angleEmbedder) Dims() int { return 768 }

func (e angleEmbedder) Embed(_ context.Context, text string) ([]float32, error) {
	v := make([]float32, 768)
	if theta, ok := e.angles[text]; ok {
		v[0] = float32(math.Cos(theta))
		v[1] = float32(math.Sin(theta))
		return v, nil
	}
	h := fnv.New32a()
	_, _ = h.Write([]byte(text))
	v[2+h.Sum32()%766] = 1
	return v, nil
}

func (e angleEmbedder) EmbedBatch(ctx context.Context, texts []string) ([][]float32, error) {
	out := make([][]float32, len(texts))
	for i, t := range texts {
		v, err := e.Embed(ctx, t)
		if err != nil {
			return nil, err
		}
		out[i] = v
	}
	return out, nil
}

// atDistance is the angle whose cosine distance from angle 0 is exactly d.
func atDistance(d float64) float64 { return math.Acos(1 - d) }

// TestBatchResolvesSemanticDuplicates drives the semantic half of cross-document
// entity resolution (#437): "Postgres" and "PostgreSQL" share no normalized name or
// alias, so the exact pass leaves both, but their identity embeddings are close
// enough to merge — while an unrelated entity stays its own proposal.
func TestBatchResolvesSemanticDuplicates(t *testing.T) {
	c, pool := newTestCore(t)
	defer pool.Close()
	ctx := context.Background()
	c.extractReview = true // proposals awaiting review — the batch resolver's domain
	c.embedder = angleEmbedder{angles: map[string]float64{
		"PostgreSQL": 0,
		"Postgres":   atDistance(0.02), // well inside BatchSemanticMergeThreshold
	}}

	if _, _, err := c.applyExtraction(ctx, plugins.Extraction{Entities: []plugins.Entity{
		{Name: "PostgreSQL", Type: "system"},
		{Name: "Postgres", Type: "system"},
		{Name: "Redis", Type: "system"},
	}}, "doc://x", nil, false); err != nil {
		t.Fatalf("apply: %v", err)
	}

	merged, err := c.resolveBatchDuplicates(ctx, []string{""})
	if err != nil {
		t.Fatalf("resolve: %v", err)
	}
	if merged != 1 {
		t.Fatalf("merged = %d, want 1 (Postgres/PostgreSQL are one entity)", merged)
	}
	if n := countNodesByStatus(ctx, t, pool, "proposed"); n != 2 {
		t.Fatalf("proposed nodes = %d, want 2 (survivor + Redis)", n)
	}
	if n := countNodesByStatus(ctx, t, pool, "historical"); n != 1 {
		t.Fatalf("retired duplicates = %d, want 1", n)
	}

	// The survivor carries both spellings, so either one still resolves to it.
	var canonical string
	var aliases []string
	if err := pool.QueryRow(ctx, `
		SELECT canonical_name, aliases FROM nodes
		WHERE status='proposed' AND canonical_name <> 'Redis'`).Scan(&canonical, &aliases); err != nil {
		t.Fatalf("load survivor: %v", err)
	}
	names := append([]string{canonical}, aliases...)
	if !containsStr(names, "Postgres") || !containsStr(names, "PostgreSQL") {
		t.Fatalf("survivor name+aliases = %v, want both spellings", names)
	}
}

// TestSemanticMergeGuards covers the three guards that keep a fuzzy signal from
// merging distinct entities (#437), plus the scope rule inherited from #431. Each
// case puts two proposals close enough to merge on distance alone and checks that
// the guard still refuses.
func TestSemanticMergeGuards(t *testing.T) {
	t.Run("type disagreement", func(t *testing.T) {
		c, pool := newTestCore(t)
		defer pool.Close()
		ctx := context.Background()
		c.extractReview = true
		c.embedder = angleEmbedder{angles: map[string]float64{
			"Ares": 0, "Aries": atDistance(0.02),
		}}
		if _, _, err := c.applyExtraction(ctx, plugins.Extraction{Entities: []plugins.Entity{
			{Name: "Ares", Type: "service"},
			{Name: "Aries", Type: "person"},
		}}, "doc://x", nil, false); err != nil {
			t.Fatalf("apply: %v", err)
		}
		assertNoMerge(ctx, t, c, pool, 2, "a service must never merge into a person")
	})

	t.Run("distance above the batch threshold", func(t *testing.T) {
		c, pool := newTestCore(t)
		defer pool.Close()
		ctx := context.Background()
		c.extractReview = true
		// 0.12 is inside the review-time SemanticDupThreshold (0.15) but outside the
		// tighter auto-merge threshold — it stays a proposal for Consolidate instead.
		c.embedder = angleEmbedder{angles: map[string]float64{
			"Billing": 0, "Invoicing": atDistance(0.12),
		}}
		if _, _, err := c.applyExtraction(ctx, plugins.Extraction{Entities: []plugins.Entity{
			{Name: "Billing"}, {Name: "Invoicing"},
		}}, "doc://x", nil, false); err != nil {
			t.Fatalf("apply: %v", err)
		}
		if 0.12 <= BatchSemanticMergeThreshold || 0.12 >= SemanticDupThreshold {
			t.Fatalf("fixture distance 0.12 must sit between %v and %v", BatchSemanticMergeThreshold, SemanticDupThreshold)
		}
		assertNoMerge(ctx, t, c, pool, 2, "0.12 is outside the auto-merge threshold")
	})

	t.Run("non-mutual nearest neighbour", func(t *testing.T) {
		c, pool := newTestCore(t)
		defer pool.Close()
		ctx := context.Background()
		c.extractReview = true
		// OrderSvc's nearest is OrderService (0.06, under the threshold), but
		// OrderService's nearest is OrdersApi (0.02) — so only that mutual pair merges
		// and OrderSvc is not dragged into the cluster.
		beta := atDistance(0.06)
		c.embedder = angleEmbedder{angles: map[string]float64{
			"OrderSvc":     0,
			"OrderService": beta,
			"OrdersApi":    beta + atDistance(0.02),
		}}
		if _, _, err := c.applyExtraction(ctx, plugins.Extraction{Entities: []plugins.Entity{
			{Name: "OrderSvc"}, {Name: "OrderService"}, {Name: "OrdersApi"},
		}}, "doc://x", nil, false); err != nil {
			t.Fatalf("apply: %v", err)
		}
		merged, err := c.resolveBatchDuplicates(ctx, []string{""})
		if err != nil {
			t.Fatalf("resolve: %v", err)
		}
		if merged != 1 {
			t.Fatalf("merged = %d, want 1 (only the mutual pair)", merged)
		}
		var survives bool
		if err := pool.QueryRow(ctx,
			`SELECT EXISTS (SELECT 1 FROM nodes WHERE status='proposed' AND canonical_name='OrderSvc')`).Scan(&survives); err != nil {
			t.Fatalf("check OrderSvc: %v", err)
		}
		if !survives {
			t.Fatal("OrderSvc was merged although its nearest neighbour preferred another node")
		}
	})

	t.Run("different scopes", func(t *testing.T) {
		c, pool := newTestCore(t)
		defer pool.Close()
		ctx := context.Background()
		c.extractReview = true
		c.embedder = angleEmbedder{angles: map[string]float64{
			"Gateway": 0, "API Gateway": atDistance(0.01),
		}}
		if _, _, err := c.applyExtraction(ctx, plugins.Extraction{
			Entities: []plugins.Entity{{Name: "Gateway"}},
		}, "doc://a", map[string]string{"project": "alpha"}, false); err != nil {
			t.Fatalf("apply alpha: %v", err)
		}
		if _, _, err := c.applyExtraction(ctx, plugins.Extraction{
			Entities: []plugins.Entity{{Name: "API Gateway"}},
		}, "doc://b", map[string]string{"project": "beta"}, false); err != nil {
			t.Fatalf("apply beta: %v", err)
		}
		merged, err := c.resolveBatchDuplicates(ctx, []string{"project=alpha", "project=beta"})
		if err != nil {
			t.Fatalf("resolve: %v", err)
		}
		if merged != 0 {
			t.Fatalf("merged = %d, want 0 (different projects are different entities)", merged)
		}
		if n := countNodesByStatus(ctx, t, pool, "proposed"); n != 2 {
			t.Fatalf("proposed nodes = %d, want 2", n)
		}
	})
}

func assertNoMerge(ctx context.Context, t *testing.T, c *Core, pool *pgxpool.Pool, want int, why string) {
	t.Helper()
	merged, err := c.resolveBatchDuplicates(ctx, []string{""})
	if err != nil {
		t.Fatalf("resolve: %v", err)
	}
	if merged != 0 {
		t.Fatalf("merged = %d, want 0 — %s", merged, why)
	}
	if n := countNodesByStatus(ctx, t, pool, "proposed"); n != want {
		t.Fatalf("proposed nodes = %d, want %d — %s", n, want, why)
	}
}
