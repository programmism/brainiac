-- Index identifier phrases from the canonical name and each alias. Extracting
-- first prevents ordinary prose or two separate aliases from forming an ID.
CREATE FUNCTION node_identifier_vector(name text, aliases text[]) RETURNS tsvector
LANGUAGE sql IMMUTABLE PARALLEL SAFE AS $$
    SELECT to_tsvector('pg_catalog.simple', coalesce(string_agg(replace(lower(parts[1] COLLATE "C"), '-', ' '), ' '), ''))
    FROM unnest(ARRAY[name] || aliases) AS labels(label)
    CROSS JOIN LATERAL regexp_matches(label COLLATE "C", E'\\m([A-Za-z][A-Za-z0-9]*-[0-9]+)\\M', 'g') AS ids(parts)
$$;

ALTER TABLE nodes ADD COLUMN identifier_tsv tsvector
    GENERATED ALWAYS AS (node_identifier_vector(canonical_name, aliases)) STORED;

CREATE INDEX nodes_identifier_tsv_idx ON nodes USING gin (identifier_tsv)
    WHERE status = 'current';
