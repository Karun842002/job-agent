CREATE TABLE provider_rate_budget (
    provider text PRIMARY KEY,
    next_allowed_at timestamptz NOT NULL
);
