-- Per-call recall telemetry for distance and bundle-size analysis.
CREATE TABLE recall_log (
    id             bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    at             timestamptz NOT NULL DEFAULT now(),
    query_hash     bytea NOT NULL CHECK (octet_length(query_hash) = 32),
    project        text NOT NULL,
    latency_us     bigint NOT NULL,
    succeeded      boolean NOT NULL,
    chunk_count    integer NOT NULL,
    node_count     integer NOT NULL,
    edge_count     integer NOT NULL,
    evidence_count integer NOT NULL,
    best_distance  double precision,
    bundle_bytes   bigint
);

CREATE INDEX recall_log_at_idx ON recall_log (at DESC);
