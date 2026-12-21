-- Existing shared rows stay workspace-wide. Selected devices store 'personal' in
-- the legacy column so a draining server can never mistake them for public ones.
ALTER TABLE nodes ADD COLUMN IF NOT EXISTS selected_members BOOLEAN NOT NULL DEFAULT FALSE;

CREATE TABLE IF NOT EXISTS node_members (
    node_id TEXT NOT NULL REFERENCES nodes(id) ON DELETE CASCADE,
    workspace_id TEXT NOT NULL,
    user_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    added_by_user_id TEXT REFERENCES users(id) ON DELETE SET NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    PRIMARY KEY (node_id, user_id),
    FOREIGN KEY (workspace_id, user_id) REFERENCES workspace_members(workspace_id, user_id) ON DELETE CASCADE
);
-- Brand new table, no concurrent build or scan of an existing table.
CREATE INDEX IF NOT EXISTS node_members_workspace_user ON node_members(workspace_id, user_id);

-- Keep the revision independent of daemon heartbeats and metadata updates.
ALTER TABLE nodes ADD COLUMN IF NOT EXISTS sharing_version BIGINT NOT NULL DEFAULT 1;

-- An FK cascade also changes the roster. Invalidate drafts before the invitations
-- disappear so leaving and rejoining cannot make an old draft current again.
CREATE OR REPLACE FUNCTION ton618_device_membership_removed() RETURNS trigger AS $$
BEGIN
    UPDATE nodes SET sharing_version = sharing_version + 1
    WHERE id IN (SELECT node_id FROM node_members
                 WHERE workspace_id = OLD.workspace_id AND user_id = OLD.user_id);
    RETURN OLD;
END;
$$ LANGUAGE plpgsql;
DROP TRIGGER IF EXISTS trg_device_membership_removed ON workspace_members;
CREATE TRIGGER trg_device_membership_removed BEFORE DELETE ON workspace_members
FOR EACH ROW EXECUTE FUNCTION ton618_device_membership_removed();
