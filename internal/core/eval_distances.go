// Compares raw nearest distances between weak positives and queries with absent answers.

package core

import (
	"maps"
	"slices"
	"sort"
)

// EvalDistances holds the closest candidate from each vector list before gates.
type EvalDistances struct {
	Chunk       *float64 `json:"chunk,omitempty"`
	NodeName    *float64 `json:"node_name,omitempty"`
	NodeSummary *float64 `json:"node_summary,omitempty"`
}

// EvalDistanceRange includes missing readings in Queries but excludes them from
// the measured range.
type EvalDistanceRange struct {
	Queries  int      `json:"queries"`
	Measured int      `json:"measured"`
	Min      *float64 `json:"min,omitempty"`
	Max      *float64 `json:"max,omitempty"`
}

// EvalDistanceComparison uses AUC as the fraction of measured positive-negative
// pairs where the positive is nearer, with half credit for ties.
type EvalDistanceComparison struct {
	Lane          string            `json:"lane"`
	NegativeGroup string            `json:"negative_group"`
	WeakPositives EvalDistanceRange `json:"weak_positives"`
	Negatives     EvalDistanceRange `json:"negatives"`
	AUC           *float64          `json:"auc,omitempty"`
}

func compareEvalDistances(results []QueryResult) []EvalDistanceComparison {
	var weak []EvalDistances
	negatives := make(map[string][]EvalDistances)
	for _, query := range results {
		if query.WeakPositive {
			weak = append(weak, query.Distances)
		}
		if query.ExpectedEmpty {
			negatives[query.NegativeGroup] = append(negatives[query.NegativeGroup], query.Distances)
		}
	}
	if len(weak) == 0 {
		return nil
	}
	groups := slices.Sorted(maps.Keys(negatives))
	var comparisons []EvalDistanceComparison
	for _, lane := range []struct {
		name     string
		distance func(EvalDistances) *float64
	}{
		{"chunk", func(d EvalDistances) *float64 { return d.Chunk }},
		{"node_name", func(d EvalDistances) *float64 { return d.NodeName }},
		{"node_summary", func(d EvalDistances) *float64 { return d.NodeSummary }},
	} {
		positive, positiveRange := measuredDistances(weak, lane.distance)
		for _, group := range groups {
			negative, negativeRange := measuredDistances(negatives[group], lane.distance)
			comparisons = append(comparisons, EvalDistanceComparison{
				Lane: lane.name, NegativeGroup: group, WeakPositives: positiveRange, Negatives: negativeRange,
				AUC: distanceAUC(positive, negative),
			})
		}
	}
	return comparisons
}

func measuredDistances(distances []EvalDistances, pick func(EvalDistances) *float64) ([]float64, EvalDistanceRange) {
	var measured []float64
	for _, d := range distances {
		if value := pick(d); value != nil {
			measured = append(measured, *value)
		}
	}
	slices.Sort(measured)
	stats := EvalDistanceRange{Queries: len(distances), Measured: len(measured)}
	if len(measured) > 0 {
		stats.Min = &measured[0]
		stats.Max = &measured[len(measured)-1]
	}
	return measured, stats
}

func distanceAUC(positive, sortedNegative []float64) *float64 {
	if len(positive) == 0 || len(sortedNegative) == 0 {
		return nil
	}
	var wins float64
	for _, distance := range positive {
		firstTie := sort.SearchFloat64s(sortedNegative, distance)
		firstWin := sort.Search(len(sortedNegative), func(i int) bool { return sortedNegative[i] > distance })
		wins += float64(len(sortedNegative)-firstWin) + 0.5*float64(firstWin-firstTie)
	}
	auc := wins / (float64(len(positive)) * float64(len(sortedNegative)))
	return &auc
}
