-- Who is in a shell of a sandbox, one row per connection on any server (TON-530). Each server refreshes its own rows, so one
-- that a stopped server left behind counts for less than a minute. Read before a shell ends because nobody is in it.
CREATE TABLE IF NOT EXISTS cloud_shell_connections (
    id         TEXT PRIMARY KEY,
    sandbox_id TEXT NOT NULL,
    pid        BIGINT NOT NULL,
    seen_at    TIMESTAMPTZ NOT NULL DEFAULT now(),
    left_at    TIMESTAMPTZ
);
CREATE INDEX IF NOT EXISTS idx_cloud_shell_connections_shell ON cloud_shell_connections (sandbox_id, pid);
