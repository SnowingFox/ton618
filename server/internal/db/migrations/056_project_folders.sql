-- 056_project_folders.sql: one project, several local folders (TON-194).
--
-- A project is an ordered list of at most 10 folders. The first is the PRIMARY: the thread's
-- working directory, the only folder a worktree is made for. The others are extra roots the
-- agent may read and edit in place (Claude Code --add-dir, Codex writable roots, listed in the
-- brief for every harness).
--
-- The primary folder's paths stay where they always were: projects.target_id + projects.cwd on
-- the project's home machine and project_checkouts on the person's other machines (TON-161). So a
-- single-folder project reads and runs exactly as before, and a build that predates this table
-- (a draining peer during a zero-downtime reload) keeps working on the same rows. Extra folders
-- keep one path per machine in project_folder_paths; a folder without a path on a machine is
-- "Not on <machine>" there.
CREATE TABLE IF NOT EXISTS project_folders (
    id          TEXT PRIMARY KEY,
    project_id  TEXT NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
    position    INTEGER NOT NULL DEFAULT 0,
    name        TEXT NOT NULL DEFAULT '',
    is_primary  BOOLEAN NOT NULL DEFAULT FALSE,
    -- The repository an extra folder came from (kept when it is demoted from primary, so making
    -- it primary again restores projects.repo_url). Empty for the primary: projects.repo_url.
    repo_url    TEXT NOT NULL DEFAULT '',
    created_at  TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at  TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE UNIQUE INDEX IF NOT EXISTS project_folders_one_primary ON project_folders (project_id) WHERE is_primary;
CREATE INDEX IF NOT EXISTS project_folders_project_position ON project_folders (project_id, position, created_at);

CREATE TABLE IF NOT EXISTS project_folder_paths (
    folder_id   TEXT NOT NULL REFERENCES project_folders(id) ON DELETE CASCADE,
    target_id   TEXT NOT NULL,
    path        TEXT NOT NULL,
    created_at  TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at  TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    PRIMARY KEY (folder_id, target_id)
);

-- Backfill: every existing project gets its one primary folder, named after the last segment of
-- its path (the project name for "~" or a cloud project), so nothing changes for it. Idempotent:
-- the id is derived from the project id, and projects that already have a primary are skipped.
INSERT INTO project_folders (id, project_id, position, name, is_primary, created_at, updated_at)
SELECT 'pf-' || p.id,
       p.id,
       0,
       COALESCE(NULLIF(NULLIF(regexp_replace(rtrim(btrim(p.cwd), '/'), '^.*/', ''), ''), '~'), p.name),
       TRUE,
       p.created_at,
       p.created_at
FROM projects p
WHERE NOT EXISTS (SELECT 1 FROM project_folders f WHERE f.project_id = p.id AND f.is_primary)
ON CONFLICT DO NOTHING;
