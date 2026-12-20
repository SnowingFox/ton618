-- 070_issue_asks.sql (TON-244): structured "Needs you" asks on native issues.
-- Additive and idempotent: existing needs_you issues without an ask row keep working
-- via the latest captain/crew comment fallback at read time.

CREATE TABLE IF NOT EXISTS issue_asks (
    id               TEXT PRIMARY KEY,
    issue_id         TEXT NOT NULL REFERENCES issues(id) ON DELETE CASCADE,
    workspace_id     TEXT NOT NULL,
    question         TEXT NOT NULL,
    context          TEXT NOT NULL DEFAULT '',
    options          JSONB NOT NULL DEFAULT '[]'::jsonb,
    allow_other      BOOLEAN NOT NULL DEFAULT TRUE,
    for_target       TEXT NOT NULL DEFAULT '',
    status           TEXT NOT NULL DEFAULT 'pending'
                     CHECK (status IN ('pending', 'answered', 'superseded', 'dismissed')),
    previous_status  TEXT NOT NULL DEFAULT '',
    asked_by_kind    TEXT NOT NULL DEFAULT 'system',
    asked_by_id      TEXT NOT NULL DEFAULT '',
    asked_by_name    TEXT NOT NULL DEFAULT '',
    answer           TEXT NOT NULL DEFAULT '',
    answered_by_id   TEXT NOT NULL DEFAULT '',
    answered_by_name TEXT NOT NULL DEFAULT '',
    answered_at      TIMESTAMPTZ,
    created_at       TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at       TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_issue_asks_issue_created
    ON issue_asks (issue_id, created_at DESC, id DESC);

CREATE UNIQUE INDEX IF NOT EXISTS idx_issue_asks_one_pending
    ON issue_asks (issue_id)
    WHERE status = 'pending';
