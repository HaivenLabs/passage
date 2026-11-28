DROP TABLE IF EXISTS rate_limit_buckets;

ALTER TABLE outbox_events
    DROP COLUMN IF EXISTS dead_lettered_at,
    DROP COLUMN IF EXISTS replay_count;
