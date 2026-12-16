-- How many times a writer restated something already in memory. A restatement
-- is the only confirmation signal that costs nobody anything, and without a
-- count there is no way to tell a fact asserted once from one asserted weekly.
--
-- Existing rows start at zero: nothing was counted before, and inventing a
-- number for them would be worse than admitting that.
ALTER TABLE nodes ADD COLUMN confirmations integer NOT NULL DEFAULT 0;
ALTER TABLE edges ADD COLUMN confirmations integer NOT NULL DEFAULT 0;
