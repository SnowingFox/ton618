-- 100_cloud_end_permits.sql (TON-362): a sandbox that somebody used is deleted only with a permit.
--
-- A row is one disk for good: its id is our name for it, unique over all services. Once it has a provider_ref, neither
-- that nor its service changes. What people confirm and what permits a deletion names the row, never the provider's name.
--
-- use_count goes up with every turn, shell, desktop and web edit. 0 = nobody ever used it. Rows from
-- before this version, and rows that an older server still inserts, count as used (the default).
--
-- end_permit says why the disk may be deleted. It is written in the transaction that sets 'killing', for
-- this use (end_permit_use) and this failure (end_permit_failure): 'unused', 'person', 'date' or
-- 'gone' (the provider no longer has it). A 'killing' or 'killed' without one proves nothing about the disk.
--
-- The date of a disk is last_used_at + keep_for. Nothing else moves it. provider_until is when the provider itself
-- would delete a disk from before "keep without an end". It is a warning and never allows a deletion.
--
-- save_* belong to the use save_use: how many regular tries began, how the last one ended ('' = no result, 'saved' = with
-- a proof, 'unproven', 'refused' = because of the work itself), and until when no other try may begin.
--
-- save_failed_at is since when work is not saved, as far as we know, and save_failures numbers these failures: a new one
-- begins when nothing was wrong before, or when a save is refused for another reason. warned_at is when the person was
-- first warned about this failure and this use. What they saw of another one doesn't count.
--
-- spare: no thread uses this row any more, but it still holds a place at the provider: its deletion is permitted
-- and not confirmed yet, a create has no clear answer, or nobody knows whose disk it is. It counts in the limits.
--
-- op_seq and op_until are the claim on a pause or a wake: 'pausing' and 'resuming' belong to the server
-- that raised op_seq, until op_until.

ALTER TABLE cloud_sandboxes
    ADD COLUMN IF NOT EXISTS use_count          BIGINT NOT NULL DEFAULT 1,
    ADD COLUMN IF NOT EXISTS end_permit         TEXT NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS end_permit_use     BIGINT NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS end_permit_failure BIGINT NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS keep_for           INTERVAL NOT NULL DEFAULT INTERVAL '7 days',
    ADD COLUMN IF NOT EXISTS provider_until     TIMESTAMPTZ,
    ADD COLUMN IF NOT EXISTS last_used_at       TIMESTAMPTZ,
    ADD COLUMN IF NOT EXISTS save_failed_at     TIMESTAMPTZ,
    ADD COLUMN IF NOT EXISTS save_failures      BIGINT NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS save_use           BIGINT NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS save_tries         INTEGER NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS save_outcome       TEXT NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS save_until         TIMESTAMPTZ,
    ADD COLUMN IF NOT EXISTS saved_at           TIMESTAMPTZ,
    ADD COLUMN IF NOT EXISTS warned_at          TIMESTAMPTZ,
    ADD COLUMN IF NOT EXISTS pause_error        TEXT NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS op_seq             BIGINT NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS op_until           TIMESTAMPTZ,
    ADD COLUMN IF NOT EXISTS spare              BOOLEAN NOT NULL DEFAULT FALSE;

-- A disk outlives its workspace, and one that nobody knows has none ('').
ALTER TABLE cloud_sandboxes DROP CONSTRAINT IF EXISTS cloud_sandboxes_workspace_id_fkey;

-- The guard. An older server knows no permits: it can't end a used sandbox in the database any
-- more, but two of its cleanups call the provider anyway, so it must be stopped before this version starts.
CREATE OR REPLACE FUNCTION ton618_guard_cloud_sandbox() RETURNS trigger AS $$
BEGIN
    IF OLD.provider_ref <> '' AND (NEW.provider_ref, NEW.service_id) IS DISTINCT FROM (OLD.provider_ref, OLD.service_id) THEN
        RAISE EXCEPTION 'sandbox % is one disk for good', NEW.id USING ERRCODE = 'PT412';
    END IF;
    IF NEW.save_failed_at IS NOT NULL AND (OLD.save_failed_at IS NULL OR (NEW.save_outcome = 'refused' AND NEW.error <> OLD.error)) THEN
        NEW.save_failures := OLD.save_failures + 1;
    END IF;
    IF NEW.save_failed_at IS NULL OR NEW.save_failures <> OLD.save_failures OR NEW.use_count <> OLD.use_count THEN
        NEW.warned_at := NULL;
    END IF;
    IF NEW.state IN ('killing', 'killed', 'failed') AND NEW.state IS DISTINCT FROM OLD.state AND NEW.provider_ref <> '' AND NEW.use_count > 0
       AND (NEW.end_permit = '' OR NEW.end_permit_use <> NEW.use_count
            OR NEW.end_permit_failure <> CASE WHEN NEW.save_failed_at IS NULL THEN 0 ELSE NEW.save_failures END) THEN
        RAISE EXCEPTION 'sandbox % was used and has no permit to end', NEW.id USING ERRCODE = 'PT409';
    END IF;
    -- A use, or the first lease. A turn that already holds the sandbox may finish.
    IF ((NEW.use_count > OLD.use_count AND NEW.last_used_at IS DISTINCT FROM OLD.last_used_at) OR (NEW.busy_holder <> '' AND OLD.busy_holder = ''))
       AND (NEW.state <> 'running' OR OLD.state <> 'running' OR COALESCE(NEW.op_until > clock_timestamp(), FALSE)) THEN
        RAISE EXCEPTION 'sandbox % is not running', NEW.id USING ERRCODE = 'PT411';
    END IF;
    RETURN NEW;
END;
$$ LANGUAGE plpgsql;

CREATE OR REPLACE TRIGGER trg_guard_cloud_sandbox
    BEFORE UPDATE ON cloud_sandboxes FOR EACH ROW EXECUTE FUNCTION ton618_guard_cloud_sandbox();

-- Live rows from before: their last use is the last thing we know for sure. There are few of them.
UPDATE cloud_sandboxes
    SET last_used_at = COALESCE(last_active_at, paused_at, last_running_at, created_at),
        save_failed_at = CASE WHEN state_reason = 'not_pushed' THEN COALESCE(paused_at, updated_at) END
    WHERE last_used_at IS NULL AND state NOT IN ('killed', 'failed');
