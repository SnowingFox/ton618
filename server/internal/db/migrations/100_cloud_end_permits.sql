-- 100_cloud_end_permits.sql (TON-362): a sandbox that somebody used is deleted only with a permit.
--
-- use_count goes up with every turn, shell, desktop and web edit. 0 = nobody ever used it. Rows from
-- before this version, and rows that an older server still inserts, count as used (the default).
--
-- end_permit says why the disk may be deleted. It is written in the transaction that sets 'killing', for
-- this provider sandbox (end_permit_ref) and this use (end_permit_use): 'unused', 'person', 'date' or
-- 'gone' (the provider no longer has it). A 'killing' or 'killed' without one proves nothing about the disk.
--
-- keep_until is the date: keep_for after the last use, or after the first save that failed (save_failed_at),
-- until a complete push, and never less than 72 hours after the first warning. Only the trigger below computes it. provider_until is when the provider itself
-- would delete a disk from before "keep without an end". It is a warning and never allows a deletion.
--
-- save_* belong to the use save_use: how many regular tries began, how the last one ended ('' = no result,
-- 'saved', 'refused' = because of the work itself), and until when no other try may begin. warned_at is when
-- the person was first told that work is not saved.
--
-- spare: no thread uses this row any more, but it still holds a place at the provider: its deletion is permitted
-- and not confirmed yet, a create has no clear answer, or nobody knows whose disk it is. It counts in the limits.
--
-- op_seq and op_until are the claim on a pause or a wake: 'pausing' and 'resuming' belong to the server
-- that raised op_seq, until op_until. op_kind 'last_save' is a wake for the last save.

ALTER TABLE cloud_sandboxes
    ADD COLUMN IF NOT EXISTS use_count      BIGINT NOT NULL DEFAULT 1,
    ADD COLUMN IF NOT EXISTS end_permit     TEXT NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS end_permit_ref TEXT NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS end_permit_use BIGINT NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS keep_for       INTERVAL NOT NULL DEFAULT INTERVAL '7 days',
    ADD COLUMN IF NOT EXISTS keep_until     TIMESTAMPTZ,
    ADD COLUMN IF NOT EXISTS provider_until TIMESTAMPTZ,
    ADD COLUMN IF NOT EXISTS last_used_at   TIMESTAMPTZ,
    ADD COLUMN IF NOT EXISTS save_failed_at TIMESTAMPTZ,
    ADD COLUMN IF NOT EXISTS save_use       BIGINT NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS save_tries     INTEGER NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS save_outcome   TEXT NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS save_until     TIMESTAMPTZ,
    ADD COLUMN IF NOT EXISTS saved_at       TIMESTAMPTZ,
    ADD COLUMN IF NOT EXISTS warned_at      TIMESTAMPTZ,
    ADD COLUMN IF NOT EXISTS pause_error    TEXT NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS op_seq         BIGINT NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS op_until       TIMESTAMPTZ,
    ADD COLUMN IF NOT EXISTS op_kind        TEXT NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS spare          BOOLEAN NOT NULL DEFAULT FALSE;

-- A disk outlives its workspace, and one that nobody knows has none ('').
ALTER TABLE cloud_sandboxes DROP CONSTRAINT IF EXISTS cloud_sandboxes_workspace_id_fkey;

-- The date and the guard. An older server knows no permits: it can't end a used sandbox in the database any
-- more, but two of its cleanups call the provider anyway, so it must be stopped before this version starts.
CREATE OR REPLACE FUNCTION ton618_guard_cloud_sandbox() RETURNS trigger AS $$
DECLARE
    late BOOLEAN := OLD.keep_until IS NOT NULL AND OLD.keep_until <= clock_timestamp();
BEGIN
    -- A person has at least three days from the first warning. It nearly always comes long before that matters.
    IF (NEW.save_failed_at, NEW.last_used_at, NEW.warned_at) IS DISTINCT FROM (OLD.save_failed_at, OLD.last_used_at, OLD.warned_at) THEN
        NEW.keep_until := GREATEST(COALESCE(NEW.save_failed_at, NEW.last_used_at) + NEW.keep_for,
            CASE WHEN NEW.save_failed_at IS NOT NULL THEN NEW.warned_at + INTERVAL '72 hours' END);
    END IF;
    IF NEW.state IN ('killing', 'killed', 'failed') AND NEW.state IS DISTINCT FROM OLD.state AND NEW.provider_ref <> '' AND NEW.use_count > 0
       AND (NEW.end_permit = '' OR NEW.end_permit_ref <> NEW.provider_ref OR NEW.end_permit_use <> NEW.use_count) THEN
        RAISE EXCEPTION 'sandbox % was used and has no permit to end', NEW.id USING ERRCODE = 'PT409';
    END IF;
    -- A use, or the first lease. A turn that already holds the sandbox may finish.
    IF (NEW.use_count > OLD.use_count AND NEW.last_used_at IS DISTINCT FROM OLD.last_used_at) OR (NEW.busy_holder <> '' AND OLD.busy_holder = '') THEN
        IF NEW.state <> 'running' OR OLD.state <> 'running' OR COALESCE(NEW.op_until > clock_timestamp(), FALSE) THEN
            RAISE EXCEPTION 'sandbox % is not running', NEW.id USING ERRCODE = 'PT411';
        ELSIF late THEN
            RAISE EXCEPTION 'sandbox % is past its date', NEW.id USING ERRCODE = 'PT410';
        END IF;
    END IF;
    IF NEW.state = 'resuming' AND OLD.state <> 'resuming' AND late AND NEW.op_kind <> 'last_save' THEN
        RAISE EXCEPTION 'sandbox % is past its date', NEW.id USING ERRCODE = 'PT410';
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
