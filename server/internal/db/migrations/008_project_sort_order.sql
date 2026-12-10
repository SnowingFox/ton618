-- 008_project_sort_order.sql:
-- User-defined sidebar order for projects. Projects never reorder on thread activity;
-- new projects append to the end. Existing rows are numbered by creation time.

ALTER TABLE projects ADD COLUMN IF NOT EXISTS sort_order INTEGER NOT NULL DEFAULT 0;

UPDATE projects AS p
SET sort_order = ranked.rn
FROM (
    SELECT id, ROW_NUMBER() OVER (PARTITION BY workspace_id ORDER BY created_at ASC, id ASC) AS rn
    FROM projects
) AS ranked
WHERE p.id = ranked.id AND p.sort_order = 0;

CREATE INDEX IF NOT EXISTS idx_projects_workspace_sort ON projects(workspace_id, sort_order);
