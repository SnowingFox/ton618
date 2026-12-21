-- A label or ordinary thread link is editable and many-to-many. The unique
-- primary relationship is indexed concurrently in 080.
ALTER TABLE issues ADD COLUMN IF NOT EXISTS workstream_id TEXT REFERENCES threads(id) ON DELETE SET NULL;
ALTER TABLE issues ADD COLUMN IF NOT EXISTS deleted_private_thread_id TEXT;

-- Capture privacy before the FK actions clear the captain and assignee,
-- including deletes from a draining server generation. Preserve history
-- (children, edits and comments) without publishing orphaned private issues.
CREATE OR REPLACE FUNCTION ton618_preserve_private_issue_scope() RETURNS trigger AS $$
BEGIN
    UPDATE issues SET deleted_private_thread_id = OLD.id
    WHERE deleted_private_thread_id IS NULL
      AND (workstream_id = OLD.id OR captain_id = OLD.id
           OR (captain_id IS NULL AND assigned_thread_id = OLD.id));
    RETURN OLD;
END;
$$ LANGUAGE plpgsql;

CREATE OR REPLACE TRIGGER trg_preserve_private_issue_scope
    BEFORE DELETE ON threads
    FOR EACH ROW WHEN (OLD.visibility = 'private')
    EXECUTE FUNCTION ton618_preserve_private_issue_scope();
