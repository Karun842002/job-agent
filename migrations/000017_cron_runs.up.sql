CREATE TABLE cron_runs (
    run_id text PRIMARY KEY,
    job_name text NOT NULL,
    host text NOT NULL,
    due_at timestamptz NOT NULL,
    started_at timestamptz NOT NULL,
    finished_at timestamptz,
    outcome text NOT NULL CHECK (outcome IN ('RUNNING','SUCCESS','FAILED')),
    counts_json jsonb NOT NULL DEFAULT '{}'::jsonb,
    error_class text NOT NULL DEFAULT '',
    trace_id text NOT NULL,
    CHECK ((outcome = 'RUNNING') = (finished_at IS NULL)),
    CHECK (finished_at IS NULL OR finished_at >= started_at)
);
CREATE INDEX cron_runs_job_started_idx ON cron_runs(job_name, started_at DESC);
