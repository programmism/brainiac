-- How sure the writer is, 0..1, and NULL when nobody said. The point of the
-- column is to tell a curator's assertion from a machine's suggestion: a low
-- confidence is what "proposed" means. Every edge written before this says
-- nothing, which is the honest value for them.
ALTER TABLE edges ADD COLUMN confidence double precision
    CHECK (confidence IS NULL OR (confidence >= 0 AND confidence <= 1));

-- The record of pair reviews. Without it a dismissed pair returns to the queue
-- on the next pass, and a reviewer re-decides the same two entities for ever.
-- The pair is stored with the smaller id first so it is one row either way.
CREATE TABLE reviewed_pairs (
    a_id        uuid NOT NULL REFERENCES nodes(id) ON DELETE CASCADE,
    b_id        uuid NOT NULL REFERENCES nodes(id) ON DELETE CASCADE,
    outcome     text NOT NULL CHECK (outcome IN ('merged', 'dismissed', 'contradicts', 'linked')),
    why         text NOT NULL,
    author      text,
    reviewed_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (a_id, b_id),
    CHECK (a_id < b_id)
);
