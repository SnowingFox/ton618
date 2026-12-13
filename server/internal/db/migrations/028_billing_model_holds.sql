-- TON-66: Official requests reserve credits before they run and settle after, so concurrent
-- streams can't overspend. One row per open hold; settled holds are deleted.
CREATE TABLE IF NOT EXISTS billing_model_holds (
    id            TEXT PRIMARY KEY,               -- the gateway request id
    workspace_id  TEXT NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    user_id       TEXT NOT NULL DEFAULT '',
    micros        BIGINT NOT NULL CHECK (micros >= 0),
    expires_at    TIMESTAMPTZ NOT NULL,
    created_at    TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
CREATE INDEX IF NOT EXISTS idx_billing_model_holds_ws ON billing_model_holds(workspace_id, expires_at);
