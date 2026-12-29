-- 143_cloud_snapshot_build_cause.sql (TON-614): who is confirmed to have caused a snapshot build and how they were signed in (as
-- turns.caused_by and caused_via), '' when that isn't known. A Git host may give its code only to such a person.
ALTER TABLE cloud_snapshots ADD COLUMN IF NOT EXISTS build_caused_by TEXT NOT NULL DEFAULT '',
	ADD COLUMN IF NOT EXISTS build_caused_via TEXT NOT NULL DEFAULT '';

-- What was stored before is not used any more: it was looked through less strictly for sign-ins, and some of it is of a thread's
-- branch. It is deleted at its provider, and the next cloud thread builds the project's snapshot. A few rows per workspace.
UPDATE cloud_snapshots SET pending_deletes = pending_deletes || jsonb_build_array(jsonb_build_object('serviceId', service_id, 'ref', snapshot_ref, 'attempts', 0)),
	snapshot_ref = '', snapshot_bytes = 0, build_finished_at = NULL, status = CASE WHEN status IN ('queued', 'building') THEN status ELSE 'none' END
	WHERE snapshot_ref <> '';
