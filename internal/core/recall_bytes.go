// recall_bytes.go holds the answer itself to a size, in the unit the read log
// measures. The item budgets live in recall.go.

package core

import "encoding/json"

// trimToByteBudget drops whole items from the bottom of the rank order until
// the bundle fits MaxRecallBytes, and says so when the budget bound the answer
// — including the case where the bundle is still over it and nothing more may
// be cut, which is the case a reader most needs told.
//
// The order is what the answer can least afford to lose, least first: a
// neighbour hint is a distance rather than a reason somebody wrote down, a
// relationship is supporting evidence and already budgeted, a passage is often
// the answer itself, and an entity is what the question was about. The first
// passage and the first entity always survive, so an answer that found
// something never comes back empty.
//
// No text is cut mid-item. An item large enough to blow this budget on its own
// is a data problem rather than a bundle problem, and nothing in a working
// corpus comes within two orders of magnitude of it.
func trimToByteBudget(res *RecallResult) {
	if res == nil || bundleBytes(res) <= MaxRecallBytes {
		return
	}
	// Said once, up front: the budget bound this answer. An oversized bundle
	// that nothing may be cut from still bound it, and that is the case a
	// reader most needs told.
	res.BytesTruncated = true
	drops := []func() bool{
		func() bool { return dropLast(&res.RelatedEntities) },
		func() bool { return dropLast(&res.Edges) },
		func() bool { return dropDownTo(&res.Chunks, 1) },
		func() bool { return dropDownTo(&res.Nodes, 1) },
	}
	for _, drop := range drops {
		for bundleBytes(res) > MaxRecallBytes {
			if !drop() {
				break
			}
		}
		if bundleBytes(res) <= MaxRecallBytes {
			return
		}
	}
}

// bundleBytes measures the bundle exactly as the read log does, so a cap here
// and a measurement there can never mean two different things. A bundle that
// will not marshal is reported as fitting: the trim is not the place to fail.
func bundleBytes(res *RecallResult) int {
	encoded, err := json.Marshal(res)
	if err != nil {
		return 0
	}
	return len(encoded)
}

func dropLast[T any](items *[]T) bool { return dropDownTo(items, 0) }

// dropDownTo removes the lowest-ranked item unless that would take the list
// below keep.
func dropDownTo[T any](items *[]T, keep int) bool {
	if len(*items) <= keep {
		return false
	}
	*items = (*items)[:len(*items)-1]
	return true
}
