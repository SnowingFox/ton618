-- A label or ordinary thread link is editable and many-to-many. The unique
-- primary relationship is indexed concurrently in 080.
ALTER TABLE issues ADD COLUMN IF NOT EXISTS workstream_id TEXT REFERENCES threads(id) ON DELETE SET NULL;
ALTER TABLE issues ADD COLUMN IF NOT EXISTS deleted_private_thread_id TEXT;

-- Old binaries ignore new columns. Before the thread FKs are nulled, move
-- private history out of the live tables altogether. The archive belongs to
-- the original tenant and is removed only when that tenant is deleted.
CREATE TABLE IF NOT EXISTS private_issue_archive (
    id TEXT PRIMARY KEY,
    workspace_id TEXT NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    deleted_private_thread_id TEXT NOT NULL,
    github_issue_url TEXT NOT NULL,
    issue JSONB NOT NULL,
    comments JSONB, events JSONB, asks JSONB, links JSONB,
    outcome_links JSONB, flow_steps JSONB,
    archived_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS idx_private_issue_archive_url
    ON private_issue_archive(workspace_id, github_issue_url) WHERE github_issue_url <> '';

CREATE OR REPLACE FUNCTION ton618_preserve_private_issue_scope() RETURNS trigger AS $$
DECLARE
    archived_ids TEXT[];
BEGIN
    IF NOT EXISTS (SELECT 1 FROM workspaces WHERE id = OLD.workspace_id) THEN
        RETURN OLD;
    END IF;
    WITH marked AS (
        UPDATE issues SET deleted_private_thread_id = OLD.id
        WHERE deleted_private_thread_id IS NULL
          AND (workstream_id = OLD.id OR captain_id = OLD.id
               OR (captain_id IS NULL AND assigned_thread_id = OLD.id))
        RETURNING id
    ) SELECT array_agg(id) INTO archived_ids FROM marked;
    IF archived_ids IS NULL THEN RETURN OLD; END IF;

    INSERT INTO private_issue_archive
        (id, workspace_id, deleted_private_thread_id, github_issue_url, issue,
         comments, events, asks, links, outcome_links, flow_steps)
    SELECT i.id, i.workspace_id, OLD.id, i.github_issue_url, to_jsonb(i),
        (SELECT jsonb_agg(c) FROM issue_comments c WHERE c.issue_id = i.id),
        (SELECT jsonb_agg(e) FROM issue_events e WHERE e.issue_id = i.id),
        (SELECT jsonb_agg(a) FROM issue_asks a WHERE a.issue_id = i.id),
        (SELECT jsonb_agg(l) FROM issue_links l WHERE l.issue_id = i.id),
        (SELECT jsonb_agg(o) FROM outcome_links o WHERE o.issue_id = i.id),
        (SELECT jsonb_agg(f) FROM flow_steps f WHERE f.issue_id = i.id)
    FROM issues i WHERE i.id = ANY(archived_ids);

    DELETE FROM issues WHERE id = ANY(archived_ids);
    RETURN OLD;
END;
$$ LANGUAGE plpgsql;

CREATE OR REPLACE TRIGGER trg_preserve_private_issue_scope
    BEFORE DELETE ON threads
    FOR EACH ROW WHEN (OLD.visibility = 'private')
    EXECUTE FUNCTION ton618_preserve_private_issue_scope();

-- Enforce assignment during rolling upgrades, even for old writers which
-- predate the primary tracker checks. Allow FK cleanup after actual removal.
CREATE OR REPLACE FUNCTION ton618_guard_tracking_issue() RETURNS trigger AS $$
BEGIN
    IF OLD.workstream_id IS NOT NULL AND OLD.captain_id = OLD.workstream_id
       AND OLD.deleted_private_thread_id IS NULL
       AND (TG_OP = 'DELETE' OR NEW.captain_id IS DISTINCT FROM OLD.workstream_id
            OR NEW.assigned_thread_id IS DISTINCT FROM OLD.workstream_id)
       AND EXISTS (SELECT 1 FROM threads WHERE id = OLD.workstream_id)
       AND EXISTS (SELECT 1 FROM workspaces WHERE id = OLD.workspace_id) THEN
        RAISE EXCEPTION 'cannot detach primary tracker' USING ERRCODE = 'PT409';
    END IF;
    IF TG_OP = 'DELETE' THEN RETURN OLD; END IF;
    RETURN NEW;
END;
$$ LANGUAGE plpgsql;
CREATE OR REPLACE TRIGGER trg_guard_tracking_issue
    BEFORE DELETE OR UPDATE OF captain_id, assigned_thread_id ON issues
    FOR EACH ROW EXECUTE FUNCTION ton618_guard_tracking_issue();

-- An old importer can race a private deletion. Check again after the unique
-- constraint has serialized the insert with the deleting transaction.
CREATE OR REPLACE FUNCTION ton618_guard_archived_import() RETURNS trigger AS $$
BEGIN
    IF EXISTS (SELECT 1 FROM private_issue_archive WHERE workspace_id = NEW.workspace_id
               AND github_issue_url = NEW.github_issue_url) THEN
        RAISE EXCEPTION 'unavailable issue' USING ERRCODE = 'PT404';
    END IF;
    RETURN NEW;
END;
$$ LANGUAGE plpgsql;
CREATE OR REPLACE TRIGGER trg_guard_archived_import
    AFTER INSERT OR UPDATE OF github_issue_url ON issues
    FOR EACH ROW WHEN (NEW.github_issue_url <> '') EXECUTE FUNCTION ton618_guard_archived_import();

-- Scope inheritance must also cover inserts from a draining process, imports
-- and concurrent reparenting. Keep the inherited boundary even after detach.
ALTER TABLE issues ADD COLUMN IF NOT EXISTS inherited_private_thread_id TEXT;

CREATE OR REPLACE FUNCTION ton618_inherit_issue_scope() RETURNS trigger AS $$
DECLARE
    owner_id TEXT;
    owner_is_captain BOOLEAN;
BEGIN
    IF NEW.deleted_private_thread_id IS NOT NULL THEN
        RETURN NEW;
    END IF;
    IF TG_OP = 'UPDATE' AND OLD.inherited_private_thread_id IS NOT NULL AND
       (NEW.captain_id IS DISTINCT FROM OLD.captain_id OR
        (OLD.captain_id IS NULL AND NEW.assigned_thread_id IS DISTINCT FROM OLD.assigned_thread_id)) THEN
        RAISE EXCEPTION 'cannot release inherited issue scope' USING ERRCODE = 'PT409';
    END IF;
    IF NEW.parent_issue_id IS NOT NULL THEN
        -- Lock even an unassigned parent before deciding its scope.
        SELECT COALESCE(p.captain_id, p.assigned_thread_id) INTO owner_id
          FROM issues p WHERE p.id = NEW.parent_issue_id AND p.workspace_id = NEW.workspace_id
          FOR SHARE;
        IF NOT FOUND THEN
            RAISE EXCEPTION 'unavailable parent' USING ERRCODE = 'PT404';
        END IF;
        SELECT t.id, t.is_captain INTO owner_id, owner_is_captain
          FROM threads t WHERE t.id = owner_id AND t.visibility = 'private' FOR SHARE;
        IF owner_id IS NOT NULL THEN
            IF (NEW.captain_id IS NOT NULL AND NEW.captain_id <> owner_id) OR
               (NEW.inherited_private_thread_id IS NOT NULL AND NEW.inherited_private_thread_id <> owner_id) THEN
                RAISE EXCEPTION 'incompatible private parent' USING ERRCODE = 'PT409';
            END IF;
            IF owner_is_captain THEN
                NEW.captain_id := owner_id;
            ELSIF NEW.assigned_thread_id IS NULL THEN
                NEW.assigned_thread_id := owner_id;
            END IF;
            NEW.inherited_private_thread_id := owner_id;
        END IF;
    END IF;
    IF NEW.inherited_private_thread_id IS NOT NULL AND NEW.assigned_thread_id IS NOT NULL AND
       NEW.assigned_thread_id <> NEW.inherited_private_thread_id AND NOT EXISTS (
           SELECT 1 FROM threads WHERE id = NEW.assigned_thread_id AND visibility = 'private'
           AND captain_id = NEW.inherited_private_thread_id AND workspace_id = NEW.workspace_id
       ) THEN
        RAISE EXCEPTION 'incompatible private assignee' USING ERRCODE = 'PT409';
    END IF;
    -- Do not silently change the audience of an existing subtree. Move its
    -- children into the same private room first.
    IF TG_OP = 'UPDATE' AND COALESCE(NEW.captain_id, NEW.assigned_thread_id)
        IS DISTINCT FROM COALESCE(OLD.captain_id, OLD.assigned_thread_id)
        AND EXISTS (SELECT 1 FROM threads WHERE id = COALESCE(NEW.captain_id, NEW.assigned_thread_id) AND visibility = 'private')
        AND EXISTS (SELECT 1 FROM issues WHERE parent_issue_id = NEW.id AND
            COALESCE(captain_id, assigned_thread_id) IS DISTINCT FROM COALESCE(NEW.captain_id, NEW.assigned_thread_id)) THEN
        RAISE EXCEPTION 'incompatible child scope' USING ERRCODE = 'PT409';
    END IF;
    RETURN NEW;
END;
$$ LANGUAGE plpgsql;

CREATE OR REPLACE TRIGGER trg_inherit_issue_scope
    BEFORE INSERT OR UPDATE OF captain_id, assigned_thread_id, parent_issue_id ON issues
    FOR EACH ROW EXECUTE FUNCTION ton618_inherit_issue_scope();

-- Rooms survive project removal. Detach their tracking history before
-- the project's ordinary issue cascade runs, including on older binaries.
CREATE OR REPLACE FUNCTION ton618_detach_workstream_project() RETURNS trigger AS $$
BEGIN
    UPDATE issues i SET project_id = NULL
    WHERE i.project_id = OLD.id AND i.workspace_id = OLD.workspace_id
      AND (i.workstream_id IS NOT NULL OR EXISTS (
          SELECT 1 FROM threads t WHERE t.id = i.captain_id AND t.captain_kind = 'workstream'
      ));
    RETURN OLD;
END;
$$ LANGUAGE plpgsql;
CREATE OR REPLACE TRIGGER trg_detach_workstream_project
    BEFORE DELETE ON projects FOR EACH ROW EXECUTE FUNCTION ton618_detach_workstream_project();
