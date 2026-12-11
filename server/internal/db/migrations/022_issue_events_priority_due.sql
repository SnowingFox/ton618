-- 022_issue_events_priority_due.sql:
-- Issue activity timeline (issue_events), a due date, the needs_you status, and the
-- urgent/high/normal/low priority scale. Additive and idempotent: the CHECK constraints
-- become supersets of the old and new values so a still-draining older server binary
-- (hot reload) keeps writing valid rows.

-- 1. Due date
ALTER TABLE issues ADD COLUMN IF NOT EXISTS due_at TIMESTAMPTZ;

-- 2. Status and priority CHECK constraints: replace whatever exists with named supersets.
DO $$
DECLARE
    c RECORD;
BEGIN
    FOR c IN
        SELECT conname
        FROM pg_constraint
        WHERE conrelid = 'issues'::regclass
          AND contype = 'c'
          AND (pg_get_constraintdef(oid) LIKE '%status%' OR pg_get_constraintdef(oid) LIKE '%priority%')
          AND conname NOT IN ('issues_status_check_v2', 'issues_priority_check_v2')
    LOOP
        EXECUTE format('ALTER TABLE issues DROP CONSTRAINT %I', c.conname);
    END LOOP;

    IF NOT EXISTS (SELECT 1 FROM pg_constraint WHERE conrelid = 'issues'::regclass AND conname = 'issues_status_check_v2') THEN
        ALTER TABLE issues ADD CONSTRAINT issues_status_check_v2
            CHECK (status IN ('needs_you', 'todo', 'in_progress', 'in_review', 'done', 'cancelled'));
    END IF;
    IF NOT EXISTS (SELECT 1 FROM pg_constraint WHERE conrelid = 'issues'::regclass AND conname = 'issues_priority_check_v2') THEN
        ALTER TABLE issues ADD CONSTRAINT issues_priority_check_v2
            CHECK (priority IN ('urgent', 'high', 'normal', 'low', 'none', 'medium'));
    END IF;
END $$;

-- 3. Fold legacy priorities into the four-level scale.
UPDATE issues SET priority = 'normal' WHERE priority IN ('none', 'medium');
ALTER TABLE issues ALTER COLUMN priority SET DEFAULT 'normal';

-- 4. Activity timeline. kind/actor_kind are validated in Go so new kinds need no migration.
CREATE TABLE IF NOT EXISTS issue_events (
    id           TEXT PRIMARY KEY,
    issue_id     TEXT NOT NULL REFERENCES issues(id) ON DELETE CASCADE,
    workspace_id TEXT NOT NULL,
    kind         TEXT NOT NULL,
    actor_kind   TEXT NOT NULL DEFAULT 'system',
    actor_id     TEXT NOT NULL DEFAULT '',
    actor_name   TEXT NOT NULL DEFAULT '',
    from_value   TEXT NOT NULL DEFAULT '',
    to_value     TEXT NOT NULL DEFAULT '',
    data         JSONB,
    comment_id   TEXT REFERENCES issue_comments(id) ON DELETE CASCADE,
    created_at   TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_issue_events_issue_created
    ON issue_events (issue_id, created_at, id);

-- 5. Backfill: one created event per issue and one commented event per comment.
INSERT INTO issue_events (id, issue_id, workspace_id, kind, actor_kind, created_at)
SELECT 'bf-created-' || i.id, i.id, i.workspace_id, 'created', 'system', i.created_at
FROM issues i
ON CONFLICT (id) DO NOTHING;

INSERT INTO issue_events (id, issue_id, workspace_id, kind, actor_kind, actor_id, actor_name, comment_id, created_at)
SELECT 'bf-comment-' || c.id, c.issue_id, i.workspace_id, 'commented',
       CASE WHEN c.author_kind IN ('user', 'thread', 'bot') THEN c.author_kind ELSE 'user' END,
       c.author_id, c.author_name, c.id, c.created_at
FROM issue_comments c
JOIN issues i ON i.id = c.issue_id
ON CONFLICT (id) DO NOTHING;
