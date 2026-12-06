CREATE TABLE initial_board_observations (
    board_id bigint NOT NULL REFERENCES ats_boards(id) ON DELETE CASCADE,
    provider text NOT NULL,
    board_key text NOT NULL,
    source_url text NOT NULL,
    observations jsonb NOT NULL CHECK (jsonb_typeof(observations) = 'array'),
    captured_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY(board_id, provider, board_key)
);
