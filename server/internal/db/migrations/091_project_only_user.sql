-- 091_project_only_user.sql (TON-369): a project only one person sees. It is made from a Git folder
-- whose remote is missing or can't be reached with that person's account. '' = everybody in the
-- workspace, which is what every existing project stays.
-- Metadata-only (constant default): no table rewrite. Older binaries never read the column.
ALTER TABLE projects ADD COLUMN IF NOT EXISTS only_user_id TEXT NOT NULL DEFAULT '';

-- Its threads are private and have no editors, whoever writes the row: a person, an agent, an
-- automation, a chat connection, or an older binary that is still draining.
CREATE OR REPLACE FUNCTION keep_only_user_project_threads_private() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF EXISTS (SELECT 1 FROM projects WHERE id = NEW.project_id AND only_user_id <> '') THEN
        NEW.visibility := 'private';
        NEW.editor_user_ids := '{}';
    END IF;
    RETURN NEW;
END;
$$;

DROP TRIGGER IF EXISTS trg_threads_only_user_project ON threads;
CREATE TRIGGER trg_threads_only_user_project
    BEFORE INSERT OR UPDATE OF project_id, visibility, editor_user_ids ON threads
    FOR EACH ROW WHEN (NEW.project_id IS NOT NULL)
    EXECUTE FUNCTION keep_only_user_project_threads_private();
