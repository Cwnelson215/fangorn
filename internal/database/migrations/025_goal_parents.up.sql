-- A monthly goal can count toward a long-term goal on the same account: it is
-- that month's chunk of it. Money that fills the monthly goal fills the
-- long-term one too, and stays there once the month closes — see
-- internal/goalfill. Deleting the long-term goal just unlinks its months.
ALTER TABLE goals ADD COLUMN parent_id INTEGER REFERENCES goals(id) ON DELETE SET NULL;
ALTER TABLE goals ADD CONSTRAINT goals_parent_is_monthly CHECK (parent_id IS NULL OR month IS NOT NULL);
CREATE INDEX idx_goals_parent ON goals(parent_id) WHERE parent_id IS NOT NULL;
