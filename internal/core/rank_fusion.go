// Reciprocal-rank fusion for ranked chunk and node retrieval lanes.

package core

import (
	"cmp"
	"slices"
)

// rrfK is the rank offset. A larger value flattens the contribution of top ranks.
const rrfK = 60

// rrfFuse scores each ID once per lane using its first rank in that lane. The
// first record supplies the payload and wins score ties in encounter order.
// An optional bonus is applied once per ID before selecting the top k.
func rrfFuse[T any](k int, id func(T) string, bonus func(T) float64, lanes ...[]T) []T {
	if k <= 0 {
		return nil
	}
	type rankedHit struct {
		hit      T
		score    float64
		lastLane int
	}
	var ranked []rankedHit
	index := make(map[string]int)
	for lane, hits := range lanes {
		for rank, hit := range hits {
			key := id(hit)
			contribution := 1.0 / float64(rrfK+rank+1)
			if i, ok := index[key]; ok {
				if ranked[i].lastLane != lane {
					ranked[i].score += contribution
					ranked[i].lastLane = lane
				}
				continue
			}
			index[key] = len(ranked)
			ranked = append(ranked, rankedHit{hit: hit, score: contribution, lastLane: lane})
		}
	}
	if len(ranked) == 0 {
		return nil
	}
	if bonus != nil {
		for i := range ranked {
			ranked[i].score += bonus(ranked[i].hit)
		}
	}
	slices.SortStableFunc(ranked, func(a, b rankedHit) int { return cmp.Compare(b.score, a.score) })
	out := make([]T, min(k, len(ranked)))
	for i := range out {
		out[i] = ranked[i].hit
	}
	return out
}
