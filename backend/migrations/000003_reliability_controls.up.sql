CREATE TABLE rate_limit_buckets (
    scope text NOT NULL,
    key_hash bytea NOT NULL,
    window_started_at timestamptz NOT NULL,
    request_count integer NOT NULL DEFAULT 0 CHECK (request_count >= 0),
    expires_at timestamptz NOT NULL,
    PRIMARY KEY (scope, key_hash, window_started_at)
);

CREATE INDEX rate_limit_buckets_expiry_idx ON rate_limit_buckets(expires_at);

ALTER TABLE outbox_events
    ADD COLUMN IF NOT EXISTS dead_lettered_at timestamptz,
    ADD COLUMN IF NOT EXISTS replay_count integer NOT NULL DEFAULT 0 CHECK (replay_count >= 0);
