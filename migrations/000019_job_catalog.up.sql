CREATE TABLE jobs (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    company_id bigint NOT NULL REFERENCES companies(id),
    source_class text NOT NULL CHECK (source_class IN ('live','offline')),
    title text NOT NULL,
    location text NOT NULL DEFAULT '',
    canonical_url text NOT NULL DEFAULT '',
    state text NOT NULL DEFAULT 'open' CHECK (state IN ('open','closed')),
    first_seen_at timestamptz NOT NULL,
    last_seen_at timestamptz NOT NULL,
    last_changed_at timestamptz NOT NULL,
    current_hash text NOT NULL
);
CREATE TABLE source_jobs (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    board_id bigint NOT NULL REFERENCES ats_boards(id),
    source_class text NOT NULL CHECK (source_class IN ('live','offline')),
    source_job_id text NOT NULL,
    job_id bigint NOT NULL REFERENCES jobs(id),
    last_seen_run_id bigint NOT NULL REFERENCES board_poll_runs(id),
    missing_complete_snapshots integer NOT NULL DEFAULT 0,
    missing_since timestamptz,
    UNIQUE(board_id,source_class,source_job_id)
);
CREATE TABLE job_versions (
    job_id bigint NOT NULL REFERENCES jobs(id),
    version integer NOT NULL,
    content_hash text NOT NULL,
    snapshot_run_id bigint NOT NULL REFERENCES board_poll_runs(id),
    content jsonb NOT NULL,
    created_at timestamptz NOT NULL,
    PRIMARY KEY(job_id,version)
);
CREATE TABLE duplicate_candidates (
    job_a bigint NOT NULL REFERENCES jobs(id),
    job_b bigint NOT NULL REFERENCES jobs(id),
    reason text NOT NULL,
    status text NOT NULL DEFAULT 'pending' CHECK (status IN ('pending','dismissed')),
    created_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY(job_a,job_b), CHECK(job_a<job_b)
);
CREATE TABLE catalog_ingested_snapshots (
    run_id bigint PRIMARY KEY REFERENCES board_poll_snapshots(run_id),
    ingested_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX jobs_search_idx ON jobs(company_id,state,last_seen_at DESC);
CREATE TABLE board_catalog_state (
    board_id bigint PRIMARY KEY REFERENCES ats_boards(id),
    last_live_at timestamptz,
    last_offline_at timestamptz
);
CREATE TABLE catalog_pending_attempts (
    run_id bigint PRIMARY KEY REFERENCES board_poll_snapshots(run_id),
    attempted_at timestamptz NOT NULL
);
