CREATE TABLE discovery_schedule_cursor (
    singleton boolean PRIMARY KEY DEFAULT true CHECK (singleton),
    last_seed_id bigint NOT NULL DEFAULT 0 CHECK (last_seed_id >= 0)
);
INSERT INTO discovery_schedule_cursor(singleton) VALUES (true);
