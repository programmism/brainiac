-- When the relationship was asserted, as opposed to when the row was written.
-- An edge imported from a document states a fact from the document's date, not
-- from the import's; freshness has to age from the former.
--
-- Existing rows take their write time, which is the best evidence available.
ALTER TABLE edges ADD COLUMN asserted_at timestamptz;
UPDATE edges SET asserted_at = created_at WHERE asserted_at IS NULL;
ALTER TABLE edges ALTER COLUMN asserted_at SET DEFAULT now();
ALTER TABLE edges ALTER COLUMN asserted_at SET NOT NULL;
