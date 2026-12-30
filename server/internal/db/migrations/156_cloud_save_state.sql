-- What a save knows about the work in a sandbox, as fields (TON-639): {"error", "pushed": all|not|unknown, "files", "reason"}.
-- It counts only while its "error" is the row's error. A server from before this one writes only the error, and then nothing is known.
-- The error itself stays as it is: another text would be another problem, whose 72 hours begin again (100_cloud_end_permits.sql).
ALTER TABLE cloud_sandboxes ADD COLUMN IF NOT EXISTS save_state JSONB NOT NULL DEFAULT '{}'::jsonb;

-- Sandboxes that wait now: their texts are ours, so what they say is known. The guard's trigger sees the same error, so no warning is
-- forgotten and none begins. "Everything but .env was pushed" stays unknown: its names can't be read out of the sentence for sure.
UPDATE cloud_sandboxes SET save_state = jsonb_build_object('error', error,
        'pushed', CASE WHEN error LIKE 'Everything was pushed when ton618 last looked%' THEN 'all' WHEN error LIKE 'Work in it isn''t pushed%' THEN 'not' ELSE 'unknown' END)
    WHERE state_reason = 'waits_for_person' AND error <> '' AND state NOT IN ('killed', 'failed');
