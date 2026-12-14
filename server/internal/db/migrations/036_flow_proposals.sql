-- 036_flow_proposals.sql: changes to a flow that crew (or the owner) ask for. Only the captain
-- (or the owner) applies them: accepting applies the optional spec and marks the proposal
-- accepted. Kind and state are TEXT validated in Go, so new values need no migration.

CREATE TABLE IF NOT EXISTS flow_proposals (
    id               TEXT PRIMARY KEY,
    flow_id          TEXT NOT NULL REFERENCES flows(id) ON DELETE CASCADE,
    workspace_id     TEXT NOT NULL,
    kind             TEXT NOT NULL DEFAULT 'other',
    summary          TEXT NOT NULL,
    detail           TEXT NOT NULL DEFAULT '',
    step_key         TEXT NOT NULL DEFAULT '',
    spec             JSONB,
    state            TEXT NOT NULL DEFAULT 'pending',
    from_kind        TEXT NOT NULL DEFAULT 'system',
    from_id          TEXT NOT NULL DEFAULT '',
    from_name        TEXT NOT NULL DEFAULT '',
    decided_by_name  TEXT NOT NULL DEFAULT '',
    created_at       TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    decided_at       TIMESTAMPTZ
);

CREATE INDEX IF NOT EXISTS idx_flow_proposals_flow_state ON flow_proposals (flow_id, state, created_at);

-- Step status overrides now use issue statuses; fold the first vocabulary into them.
UPDATE flow_steps SET status_override = CASE status_override
    WHEN 'working' THEN 'in_progress'
    WHEN 'review' THEN 'in_review'
    WHEN 'blocked' THEN 'needs_you'
    WHEN 'failed' THEN 'needs_you'
    WHEN 'skipped' THEN 'cancelled'
    ELSE status_override END
WHERE status_override IN ('working', 'review', 'blocked', 'failed', 'skipped');
