ALTER TABLE board_poll_schedule ADD COLUMN scheduled_since timestamptz;
UPDATE board_poll_schedule s SET scheduled_since = LEAST(s.next_due_at, COALESCE((SELECT min(r.started_at) FROM board_poll_runs r WHERE r.board_id=s.board_id), s.next_due_at));
ALTER TABLE board_poll_schedule ALTER COLUMN scheduled_since SET DEFAULT now();
ALTER TABLE board_poll_schedule ALTER COLUMN scheduled_since SET NOT NULL;
