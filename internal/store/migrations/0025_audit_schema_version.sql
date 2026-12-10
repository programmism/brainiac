-- Version 1 covers existing rows and inserts from older binaries during upgrades.
-- New writers explicitly supply their version.
ALTER TABLE audit_log ADD COLUMN schema_version integer NOT NULL DEFAULT 1;
