-- 032_device_workbench.sql: device checkouts under ~/.galaxia/workbench + thread checkout status (TON-77).
--
-- project_checkouts records where a project's repository is checked out on a target that is not
-- the project's own (a paired desktop, an SSH devbox, the embedded local node). New clones go to
-- ~/.galaxia/workbench/<owner>/<repo>; a checkout found at the old $HOME/<name> location is
-- recorded here and kept (never moved silently), so later turns reuse it without re-probing.
CREATE TABLE IF NOT EXISTS project_checkouts (
    project_id  TEXT NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
    target_id   TEXT NOT NULL,
    path        TEXT NOT NULL,
    legacy      BOOLEAN NOT NULL DEFAULT FALSE,
    created_at  TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at  TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    PRIMARY KEY (project_id, target_id)
);

-- The last checkout phase of a thread (cloning / preparing / ready / error), so a reload shows it.
ALTER TABLE threads ADD COLUMN IF NOT EXISTS checkout_status JSONB;
