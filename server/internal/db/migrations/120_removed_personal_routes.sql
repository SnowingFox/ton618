-- A deleted endpoint can still be referenced by shared threads and usage.
-- Keep only the IDs needed for access checks, never connection details.
CREATE TABLE IF NOT EXISTS removed_personal_routes (
    id            TEXT PRIMARY KEY,
    workspace_id  TEXT NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    owner_user_id TEXT NOT NULL
);

CREATE OR REPLACE VIEW model_route_owners AS
    SELECT id, workspace_id, owner_user_id, scope FROM provider_configs
    UNION ALL
    SELECT id, workspace_id, owner_user_id, 'personal'::text FROM removed_personal_routes;
