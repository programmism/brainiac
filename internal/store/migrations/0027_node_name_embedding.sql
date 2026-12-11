-- Recall can rank node identity text independently of the summary.
ALTER TABLE nodes ADD COLUMN name_embedding halfvec(768);

CREATE INDEX nodes_name_embedding_idx
    ON nodes USING hnsw (name_embedding halfvec_cosine_ops)
    WHERE status = 'current';
