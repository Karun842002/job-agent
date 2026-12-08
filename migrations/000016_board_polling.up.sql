-- Scheduling state is separate from immutable poll outcomes and snapshots.
CREATE TABLE board_poll_schedule (
    board_id bigint PRIMARY KEY REFERENCES ats_boards(id) ON DELETE RESTRICT,
    next_due_at timestamptz NOT NULL DEFAULT now(),
    lease_token text,
    lease_expires_at timestamptz,
    consecutive_failures integer NOT NULL DEFAULT 0 CHECK (consecutive_failures >= 0),
    dead_lettered_at timestamptz,
    CHECK ((lease_token IS NULL) = (lease_expires_at IS NULL))
);
CREATE INDEX board_poll_due_idx ON board_poll_schedule(next_due_at) WHERE dead_lettered_at IS NULL;

CREATE TABLE board_poll_runs (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    board_id bigint NOT NULL REFERENCES ats_boards(id) ON DELETE RESTRICT,
    lease_token text NOT NULL UNIQUE,
    started_at timestamptz NOT NULL,
    finished_at timestamptz NOT NULL,
    source_mode text NOT NULL CHECK (source_mode IN ('mock', 'cached', 'live')),
    step_mode text NOT NULL CHECK (step_mode IN ('LIVE', 'AUDIT', 'OFF')),
    outcome text NOT NULL,
    retry_class text NOT NULL,
    trace_id text NOT NULL,
    company_tier text NOT NULL,
    CHECK (finished_at >= started_at)
);
CREATE INDEX board_poll_runs_board_idx ON board_poll_runs(board_id, finished_at DESC);

CREATE TABLE board_poll_snapshots (
    run_id bigint PRIMARY KEY REFERENCES board_poll_runs(id) ON DELETE RESTRICT,
    payload bytea NOT NULL,
    content_sha256 text NOT NULL,
    captured_at timestamptz NOT NULL,
    is_live_observation boolean NOT NULL
);

CREATE TABLE poll_browser_exceptions (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    board_id bigint NOT NULL REFERENCES ats_boards(id) ON DELETE RESTRICT,
    url text NOT NULL,
    source text NOT NULL,
    reason text NOT NULL,
    fingerprint text NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    resolved_at timestamptz
);
CREATE UNIQUE INDEX poll_browser_exception_pending_idx ON poll_browser_exceptions(fingerprint) WHERE resolved_at IS NULL;

-- History can be deleted under the configured data lifecycle, but existing
-- records cannot be rewritten after they have been recorded.
CREATE FUNCTION reject_poll_history_update() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
    RAISE EXCEPTION 'poll history is immutable';
END;
$$;
CREATE TRIGGER board_poll_runs_no_update BEFORE UPDATE ON board_poll_runs
FOR EACH ROW EXECUTE FUNCTION reject_poll_history_update();
CREATE TRIGGER board_poll_snapshots_no_update BEFORE UPDATE ON board_poll_snapshots
FOR EACH ROW EXECUTE FUNCTION reject_poll_history_update();
