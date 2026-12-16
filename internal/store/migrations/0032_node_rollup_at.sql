-- 0032_node_rollup_at — when a node's rollup was written (#481). The rollup
-- itself (0007) says what the current state is; without a time there is no way
-- to tell a rollup that still covers the node from one written before half its
-- relationships existed, so the consolidation report listed every hub forever.
--
-- NULL for rollups written before this column, which is the honest reading:
-- nobody recorded when they were written, so they are treated as not yet
-- answered rather than given an invented timestamp.
ALTER TABLE nodes ADD COLUMN rollup_at timestamptz;
