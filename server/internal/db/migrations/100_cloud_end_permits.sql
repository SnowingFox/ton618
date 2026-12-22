-- 100_cloud_end_permits.sql (TON-362): a sandbox that somebody used is deleted only with a permit.
--
-- use_count goes up with every turn, shell, desktop and web edit. 0 = nobody ever used it. Rows from
-- before this version, and rows that an older server still inserts, count as used (the default).
--
-- end_permit says why the disk may be deleted. It is written in the transaction that sets 'killing',
-- for this provider sandbox (end_permit_ref) and this use (end_permit_use):
--   'unused'  nobody ever used it
--   'person'  a person chose to delete it without saving
--   'date'    keep_until is reached
--   'gone'    the provider says that it no longer exists. Nothing is deleted.
-- A 'killing' or 'killed' without a permit proves nothing about the disk.
--
-- save_tries counts the failed or unfinished saves of the use save_tries_use, for all servers and all reasons
-- to end a sandbox. pause_error is why the provider refused the last pause ('' = it did not). saved_at is when
-- the sandbox's work was last pushed or copied to the server.
--
-- op_seq and op_until are the claim on a pause or a wake: 'pausing' and 'resuming' belong to the server
-- that raised op_seq, until op_until. Only it may write how that ended. After op_until another server takes
-- over. An answer that comes later carries an old op_seq and changes nothing.

ALTER TABLE cloud_sandboxes
    ADD COLUMN IF NOT EXISTS use_count      BIGINT NOT NULL DEFAULT 1,
    ADD COLUMN IF NOT EXISTS end_permit     TEXT NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS end_permit_ref TEXT NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS end_permit_use BIGINT NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS keep_until     TIMESTAMPTZ,
    ADD COLUMN IF NOT EXISTS save_tries     INTEGER NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS save_tries_use BIGINT NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS pause_error    TEXT NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS saved_at       TIMESTAMPTZ,
    ADD COLUMN IF NOT EXISTS op_seq         BIGINT NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS op_until       TIMESTAMPTZ;

-- An older server knows no permits. It can't end a used sandbox in the database any more. Two of its
-- cleanups call the provider anyway, so it must be stopped before this version starts.
CREATE OR REPLACE FUNCTION ton618_guard_cloud_sandbox_end() RETURNS trigger AS $$
BEGIN
    IF NEW.provider_ref <> '' AND NEW.use_count > 0
       AND (NEW.end_permit = '' OR NEW.end_permit_ref <> NEW.provider_ref OR NEW.end_permit_use <> NEW.use_count) THEN
        RAISE EXCEPTION 'sandbox % was used and has no permit to end', NEW.id USING ERRCODE = 'PT409';
    END IF;
    RETURN NEW;
END;
$$ LANGUAGE plpgsql;

CREATE OR REPLACE TRIGGER trg_guard_cloud_sandbox_end
    BEFORE UPDATE OF state ON cloud_sandboxes
    FOR EACH ROW WHEN (NEW.state IN ('killing', 'killed', 'failed') AND NEW.state IS DISTINCT FROM OLD.state)
    EXECUTE FUNCTION ton618_guard_cloud_sandbox_end();
