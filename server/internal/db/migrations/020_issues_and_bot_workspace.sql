-- 020_issues_and_bot_workspace.sql:
-- Native issues tracker (issues, issue_links, issue_comments), project issue prefixes,
-- deterministic thread short codes (TH-<n>), and bot workspace configuration (bot_config).

-- 1. Workspace sequential counters for threads and project-less issues
ALTER TABLE workspaces ADD COLUMN IF NOT EXISTS next_thread_number INTEGER NOT NULL DEFAULT 1;
ALTER TABLE workspaces ADD COLUMN IF NOT EXISTS next_issue_number INTEGER NOT NULL DEFAULT 1;

-- 2. Project issue prefix & per-project issue counter
ALTER TABLE projects ADD COLUMN IF NOT EXISTS issue_prefix TEXT NOT NULL DEFAULT '';
ALTER TABLE projects ADD COLUMN IF NOT EXISTS next_issue_number INTEGER NOT NULL DEFAULT 1;

-- Backfill existing projects.issue_prefix deterministically from name (fallback PRJ),
-- deduplicating collisions within each workspace.
DO $$
DECLARE
    rec RECORD;
    cleaned TEXT;
    words TEXT[];
    w TEXT;
    base_prefix TEXT;
    candidate TEXT;
    suffix INTEGER;
BEGIN
    FOR rec IN
        SELECT id, workspace_id, name
        FROM projects
        WHERE issue_prefix = ''
        ORDER BY created_at ASC, id ASC
    LOOP
        cleaned := BTRIM(UPPER(REGEXP_REPLACE(COALESCE(rec.name, ''), '[^A-Za-z0-9]+', ' ', 'g')));
        base_prefix := '';

        IF cleaned <> '' THEN
            words := STRING_TO_ARRAY(cleaned, ' ');
            IF ARRAY_LENGTH(words, 1) >= 3 THEN
                FOREACH w IN ARRAY words LOOP
                    IF LENGTH(base_prefix) < 4 AND w <> '' THEN
                        base_prefix := base_prefix || SUBSTRING(w FROM 1 FOR 1);
                    END IF;
                END LOOP;
            ELSIF ARRAY_LENGTH(words, 1) = 2 THEN
                base_prefix := SUBSTRING(words[1] FROM 1 FOR 2) || SUBSTRING(words[2] FROM 1 FOR 2);
            ELSE
                base_prefix := SUBSTRING(words[1] FROM 1 FOR 3);
            END IF;
        END IF;

        -- Issue prefixes must begin with [A-Z] and have length 2..8.
        base_prefix := REGEXP_REPLACE(base_prefix, '^[0-9]+', '');
        IF LENGTH(base_prefix) < 2 THEN
            base_prefix := SUBSTRING(REGEXP_REPLACE(UPPER(COALESCE(rec.name, '')), '[^A-Z]+', '', 'g') FROM 1 FOR 3);
        END IF;
        IF LENGTH(base_prefix) < 2 THEN
            base_prefix := 'PRJ';
        END IF;

        candidate := base_prefix;
        suffix := 2;
        WHILE EXISTS (
            SELECT 1
            FROM projects
            WHERE workspace_id = rec.workspace_id
              AND issue_prefix = candidate
              AND id <> rec.id
        ) LOOP
            candidate := SUBSTRING(base_prefix FROM 1 FOR GREATEST(1, 8 - LENGTH(suffix::TEXT))) || suffix::TEXT;
            suffix := suffix + 1;
        END LOOP;

        UPDATE projects SET issue_prefix = candidate WHERE id = rec.id;
    END LOOP;
END $$;

CREATE UNIQUE INDEX IF NOT EXISTS idx_projects_workspace_issue_prefix
    ON projects (workspace_id, issue_prefix)
    WHERE issue_prefix <> '';

-- 3. Thread short codes (TH-<n>) and bot configuration JSONB
ALTER TABLE threads ADD COLUMN IF NOT EXISTS code TEXT NOT NULL DEFAULT '';
ALTER TABLE threads ADD COLUMN IF NOT EXISTS bot_config JSONB;

-- Backfill existing threads.code per workspace ordered by (created_at ASC, id ASC)
-- and advance workspaces.next_thread_number to max + 1.
DO $$
DECLARE
    ws RECORD;
    thr RECORD;
    seq_num INTEGER;
BEGIN
    FOR ws IN SELECT id, next_thread_number FROM workspaces LOOP
        seq_num := GREATEST(ws.next_thread_number, 1);

        SELECT GREATEST(
            seq_num,
            COALESCE(MAX(
                CASE WHEN code ~ '^TH-[0-9]+$' THEN SUBSTRING(code FROM 4)::INTEGER + 1 ELSE 1 END
            ), 1)
        )
        INTO seq_num
        FROM threads
        WHERE workspace_id = ws.id AND code <> '';

        FOR thr IN
            SELECT id
            FROM threads
            WHERE workspace_id = ws.id AND code = ''
            ORDER BY created_at ASC, id ASC
        LOOP
            UPDATE threads SET code = 'TH-' || seq_num::TEXT WHERE id = thr.id;
            seq_num := seq_num + 1;
        END LOOP;

        UPDATE workspaces SET next_thread_number = seq_num WHERE id = ws.id;
    END LOOP;
END $$;

CREATE UNIQUE INDEX IF NOT EXISTS idx_threads_workspace_code
    ON threads (workspace_id, code)
    WHERE code <> '';

-- 4. Native issues table
CREATE TABLE IF NOT EXISTS issues (
    id                  TEXT PRIMARY KEY,
    workspace_id        TEXT NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    project_id          TEXT REFERENCES projects(id) ON DELETE CASCADE,
    captain_id          TEXT REFERENCES threads(id) ON DELETE SET NULL,
    code                TEXT NOT NULL,
    number              INTEGER NOT NULL,
    title               TEXT NOT NULL,
    description         TEXT NOT NULL DEFAULT '',
    status              TEXT NOT NULL DEFAULT 'todo'
                        CHECK (status IN ('todo', 'in_progress', 'in_review', 'done', 'cancelled')),
    priority            TEXT NOT NULL DEFAULT 'none'
                        CHECK (priority IN ('none', 'low', 'medium', 'high', 'urgent')),
    parent_issue_id     TEXT REFERENCES issues(id) ON DELETE SET NULL,
    assigned_thread_id  TEXT REFERENCES threads(id) ON DELETE SET NULL,
    labels              JSONB NOT NULL DEFAULT '[]'::jsonb,
    github_issue_url    TEXT NOT NULL DEFAULT '',
    github_issue_number INTEGER NOT NULL DEFAULT 0,
    created_at          TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at          TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    UNIQUE (workspace_id, code)
);

CREATE INDEX IF NOT EXISTS idx_issues_workspace_project_status
    ON issues (workspace_id, project_id, status);
CREATE INDEX IF NOT EXISTS idx_issues_captain_id
    ON issues (captain_id)
    WHERE captain_id IS NOT NULL;
CREATE INDEX IF NOT EXISTS idx_issues_parent_issue_id
    ON issues (parent_issue_id)
    WHERE parent_issue_id IS NOT NULL;
CREATE INDEX IF NOT EXISTS idx_issues_assigned_thread_id
    ON issues (assigned_thread_id)
    WHERE assigned_thread_id IS NOT NULL;
CREATE UNIQUE INDEX IF NOT EXISTS idx_issues_workspace_github_url
    ON issues (workspace_id, github_issue_url)
    WHERE github_issue_url <> '';

-- 5. Links between issues and threads or pull requests
CREATE TABLE IF NOT EXISTS issue_links (
    id         TEXT PRIMARY KEY,
    issue_id   TEXT NOT NULL REFERENCES issues(id) ON DELETE CASCADE,
    kind       TEXT NOT NULL CHECK (kind IN ('thread', 'pr')),
    thread_id  TEXT REFERENCES threads(id) ON DELETE CASCADE,
    repo       TEXT NOT NULL DEFAULT '',
    pr_number  INTEGER NOT NULL DEFAULT 0,
    pr_url     TEXT NOT NULL DEFAULT '',
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_issue_links_issue_id
    ON issue_links (issue_id);
CREATE INDEX IF NOT EXISTS idx_issue_links_thread_id
    ON issue_links (thread_id)
    WHERE thread_id IS NOT NULL;
CREATE UNIQUE INDEX IF NOT EXISTS idx_issue_links_issue_thread
    ON issue_links (issue_id, thread_id)
    WHERE thread_id IS NOT NULL;
CREATE UNIQUE INDEX IF NOT EXISTS idx_issue_links_issue_pr_url
    ON issue_links (issue_id, pr_url)
    WHERE pr_url <> '';

-- 6. Comments on issues
CREATE TABLE IF NOT EXISTS issue_comments (
    id          TEXT PRIMARY KEY,
    issue_id    TEXT NOT NULL REFERENCES issues(id) ON DELETE CASCADE,
    author_kind TEXT NOT NULL DEFAULT 'user' CHECK (author_kind IN ('user', 'thread', 'bot')),
    author_id   TEXT NOT NULL DEFAULT '',
    author_name TEXT NOT NULL DEFAULT '',
    body        TEXT NOT NULL,
    created_at  TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at  TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_issue_comments_issue_created
    ON issue_comments (issue_id, created_at ASC);
