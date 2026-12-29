-- 143_cloud_snapshot_per_project.sql (TON-614): a snapshot belongs to one project, and a project has one. Two projects of the same
-- repository have different setups, so none starts from the other's.
--
-- build_caused_by and build_caused_via: who is confirmed to have caused the build, and how they were signed in (as turns.caused_by
-- and caused_via), '' when that isn't known. A Git host may give its code only to such a person. pending_*: the same, and whose Git
-- access it uses, of the build that is wanted after the running one (pending_trigger).
ALTER TABLE cloud_snapshots
	ADD COLUMN IF NOT EXISTS project_id TEXT NOT NULL DEFAULT '',
	ADD COLUMN IF NOT EXISTS build_caused_by TEXT NOT NULL DEFAULT '',
	ADD COLUMN IF NOT EXISTS build_caused_via TEXT NOT NULL DEFAULT '',
	ADD COLUMN IF NOT EXISTS pending_user_id TEXT NOT NULL DEFAULT '',
	ADD COLUMN IF NOT EXISTS pending_caused_by TEXT NOT NULL DEFAULT '',
	ADD COLUMN IF NOT EXISTS pending_caused_via TEXT NOT NULL DEFAULT '';

-- What was stored before belongs to a repository or to a thread's branch, and was looked through less strictly for sign-ins. It is
-- deleted at its provider, and the next cloud thread builds its project's snapshot. A few rows per workspace.
INSERT INTO cloud_snapshot_deletes (workspace_id, service_id, ref)
	SELECT workspace_id, service_id, snapshot_ref FROM cloud_snapshots WHERE project_id = '' AND btrim(snapshot_ref) <> ''
	UNION SELECT c.workspace_id, p->>'serviceId', p->>'ref' FROM cloud_snapshots c, jsonb_array_elements(c.pending_deletes) p
		WHERE c.project_id = '' AND btrim(COALESCE(p->>'ref', '')) <> '' AND p->>'serviceId' IS NOT NULL
	ON CONFLICT (service_id, ref) DO NOTHING;
DELETE FROM cloud_snapshots WHERE project_id = '';

-- An older server that runs again can't add a row then: its threads start without a snapshot.
ALTER TABLE cloud_snapshots DROP CONSTRAINT IF EXISTS cloud_snapshots_workspace_id_repo_branch_key;
CREATE UNIQUE INDEX IF NOT EXISTS idx_cloud_snapshots_project ON cloud_snapshots(project_id);
