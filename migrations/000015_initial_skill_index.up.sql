-- Older initial captures contain title/location only and cannot satisfy skills.
ALTER TABLE initial_board_observations ADD COLUMN skill_index_version integer NOT NULL DEFAULT 0;
ALTER TABLE initial_board_observations ALTER COLUMN skill_index_version SET DEFAULT 1;
