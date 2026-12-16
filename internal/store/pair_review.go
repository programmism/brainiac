// The record of reviewed node pairs, so a decided pair never returns to the
// curation queue.

package store

import (
	"context"
	"fmt"
)

// Pair-review outcomes.
const (
	PairMerged      = "merged"
	PairDismissed   = "dismissed"
	PairContradicts = "contradicts"
	PairLinked      = "linked"
)

// RecordPairReview stores a decision about an unordered pair. Re-deciding a
// pair overwrites the previous record, which keeps the queue honest when a
// reviewer changes their mind.
func RecordPairReview(ctx context.Context, db DBTX, aID, bID, outcome, why, author string) error {
	if aID == bID {
		return fmt.Errorf("a pair needs two distinct nodes")
	}
	if aID > bID {
		aID, bID = bID, aID
	}
	_, err := db.Exec(ctx, `
		INSERT INTO reviewed_pairs (a_id, b_id, outcome, why, author)
		VALUES ($1, $2, $3, $4, $5)
		ON CONFLICT (a_id, b_id) DO UPDATE SET
			outcome = EXCLUDED.outcome, why = EXCLUDED.why,
			author = EXCLUDED.author, reviewed_at = now()`,
		aID, bID, outcome, why, nullStr(author))
	return err
}

// ReviewedPairs returns the decided pairs among the given ones, keyed "a|b"
// with the smaller id first. The queue asks once for the page it is building
// rather than per pair.
func ReviewedPairs(ctx context.Context, db DBTX, aIDs, bIDs []string) (map[string]bool, error) {
	out := map[string]bool{}
	if len(aIDs) == 0 {
		return out, nil
	}
	rows, err := db.Query(ctx, `
		SELECT r.a_id, r.b_id
		FROM reviewed_pairs r
		JOIN unnest($1::uuid[], $2::uuid[]) AS want(a, b)
			ON r.a_id = want.a AND r.b_id = want.b`, aIDs, bIDs)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var a, b string
		if err := rows.Scan(&a, &b); err != nil {
			return nil, err
		}
		out[a+"|"+b] = true
	}
	return out, rows.Err()
}

// LinkedPairs returns the pairs among the given ones that a current edge
// already joins, in either direction. A pair with a recorded relationship is
// not a question for a reviewer.
func LinkedPairs(ctx context.Context, db DBTX, aIDs, bIDs []string) (map[string]bool, error) {
	out := map[string]bool{}
	if len(aIDs) == 0 {
		return out, nil
	}
	rows, err := db.Query(ctx, `
		SELECT want.a, want.b
		FROM unnest($1::uuid[], $2::uuid[]) AS want(a, b)
		WHERE EXISTS (
			SELECT 1 FROM edges e
			WHERE e.status = 'current'
			  AND ((e.from_id = want.a AND e.to_id = want.b)
			    OR (e.from_id = want.b AND e.to_id = want.a)))`, aIDs, bIDs)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var a, b string
		if err := rows.Scan(&a, &b); err != nil {
			return nil, err
		}
		out[a+"|"+b] = true
	}
	return out, rows.Err()
}
