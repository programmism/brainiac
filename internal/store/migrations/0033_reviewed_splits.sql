-- The record of split reviews: "no, this node is one entity", kept so the
-- answer sticks. A merge candidate could already be dismissed (reviewed_pairs);
-- a split candidate could not, so a correct answer had nowhere to go and the
-- section listed the same hubs on every pass.
--
-- types holds the repeated relationship types the reviewer was looking at. The
-- node returns to the report when a type repeats that this decision did not
-- cover — not when an existing one gains another target, because a hub does
-- that daily and the answer would be undone at once.
CREATE TABLE reviewed_splits (
    node_id     uuid PRIMARY KEY REFERENCES nodes(id) ON DELETE CASCADE,
    types       text[] NOT NULL,
    why         text NOT NULL,
    author      text,
    reviewed_at timestamptz NOT NULL DEFAULT now()
);
