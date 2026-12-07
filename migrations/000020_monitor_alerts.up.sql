CREATE TABLE monitor_alerts (
    fingerprint text PRIMARY KEY,
    reason text NOT NULL,
    missed_runs bigint NOT NULL DEFAULT 0,
    subject text NOT NULL,
    owner text NOT NULL,
    action text NOT NULL,
    runbook text NOT NULL,
    first_seen_at timestamptz NOT NULL,
    last_seen_at timestamptz NOT NULL,
    last_emitted_at timestamptz NOT NULL,
    active boolean NOT NULL DEFAULT true
);
CREATE TABLE monitor_alert_outbox (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    payload jsonb NOT NULL,
    created_at timestamptz NOT NULL,
    sent_at timestamptz
);
CREATE INDEX monitor_alert_outbox_pending_idx ON monitor_alert_outbox(id) WHERE sent_at IS NULL;
