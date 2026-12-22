-- One batch of crew work per captain (TON-357): from the moment one of its crew starts while none
-- works, until none works any more. The owner gets one summary per batch.
--
-- A trigger keeps it, so every way a crew stops counts the same (finish, fail, cancel, release,
-- archive, delete, another captain), also when a draining older server writes the change.
CREATE TABLE IF NOT EXISTS crew_batches (
    id              TEXT PRIMARY KEY DEFAULT gen_random_uuid()::text,
    captain_id      TEXT NOT NULL REFERENCES threads(id) ON DELETE CASCADE,
    opened_at       TIMESTAMPTZ NOT NULL DEFAULT clock_timestamp(),
    finished_at     TIMESTAMPTZ,
    -- A finished-work or failure report of this batch reached the captain: its answer may be the
    -- summary, so later work never joins this batch.
    reported_at     TIMESTAMPTZ,
    -- The captain turn that told the owner. It counts only for the batch whose report it answered.
    summary_turn_id TEXT,
    summarized_at   TIMESTAMPTZ,
    -- The one "all finished" wake of a batch nobody summarised: due, taken by a server, delivered.
    wake_due_at     TIMESTAMPTZ,
    wake_claimed_at TIMESTAMPTZ,
    wake_sent_at    TIMESTAMPTZ
);
CREATE UNIQUE INDEX IF NOT EXISTS idx_crew_batches_one_open ON crew_batches (captain_id) WHERE finished_at IS NULL;
CREATE INDEX IF NOT EXISTS idx_crew_batches_captain ON crew_batches (captain_id, opened_at DESC);
CREATE INDEX IF NOT EXISTS idx_crew_batches_wake_due ON crew_batches (wake_due_at) WHERE wake_due_at IS NOT NULL AND wake_sent_at IS NULL;

CREATE TABLE IF NOT EXISTS crew_batch_members (
    batch_id   TEXT NOT NULL REFERENCES crew_batches(id) ON DELETE CASCADE,
    -- No foreign key: a deleted crew thread was still part of the batch.
    thread_id  TEXT NOT NULL,
    thread_code TEXT NOT NULL DEFAULT '',
    title      TEXT NOT NULL DEFAULT '',
    -- working | finished | failed | archived | released | deleted
    state      TEXT NOT NULL DEFAULT 'working',
    changed_at TIMESTAMPTZ NOT NULL DEFAULT clock_timestamp(),
    PRIMARY KEY (batch_id, thread_id)
);

-- The captain a thread works for right now, or NULL. Crew that an integration thread started report
-- back there, so they are not part of the captain's batch (TON-75).
CREATE OR REPLACE FUNCTION ton618_works_for(captain TEXT, status TEXT, archived BOOLEAN, origin TEXT, is_captain BOOLEAN)
RETURNS TEXT AS $$
    SELECT CASE WHEN captain IS NOT NULL AND captain <> '' AND NOT archived AND NOT is_captain AND origin IS NULL
        AND status IN ('running', 'awaiting_approval', 'awaiting_question', 'awaiting_plan') THEN captain END;
$$ LANGUAGE sql IMMUTABLE;

-- Batch changes of one captain happen one at a time. An advisory lock, not the captain's own row:
-- deleting a captain locks its row first and its crew after, the opposite order of a crew that stops.
CREATE OR REPLACE FUNCTION ton618_lock_crew_batch(captain TEXT) RETURNS void AS $$
    SELECT pg_advisory_xact_lock(hashtextextended('crew-batch:' || captain, 0));
$$ LANGUAGE sql;

CREATE OR REPLACE FUNCTION ton618_crew_starts(captain TEXT, crew TEXT, code TEXT, crew_title TEXT) RETURNS void AS $$
DECLARE
    batch TEXT;
BEGIN
    PERFORM ton618_lock_crew_batch(captain);
    SELECT id INTO batch FROM crew_batches WHERE captain_id = captain AND finished_at IS NULL;
    IF batch IS NULL THEN
        -- Work went on before anyone heard that it had ended: the same batch continues.
        UPDATE crew_batches SET finished_at = NULL, wake_due_at = NULL
         WHERE id = (SELECT id FROM crew_batches WHERE captain_id = captain ORDER BY opened_at DESC LIMIT 1)
           AND wake_due_at IS NOT NULL AND wake_claimed_at IS NULL AND wake_sent_at IS NULL
           AND reported_at IS NULL AND summarized_at IS NULL
        RETURNING id INTO batch;
    END IF;
    IF batch IS NULL THEN
        BEGIN
            INSERT INTO crew_batches (captain_id) VALUES (captain) RETURNING id INTO batch;
        EXCEPTION WHEN foreign_key_violation THEN
            RETURN; -- The captain is being deleted; its crew's own write must still succeed.
        END;
    END IF;
    INSERT INTO crew_batch_members (batch_id, thread_id, thread_code, title) VALUES (batch, crew, code, crew_title)
    ON CONFLICT (batch_id, thread_id) DO UPDATE
        SET state = 'working', thread_code = EXCLUDED.thread_code, title = EXCLUDED.title, changed_at = clock_timestamp();
END;
$$ LANGUAGE plpgsql;

CREATE OR REPLACE FUNCTION ton618_crew_stops(captain TEXT, crew TEXT, outcome TEXT) RETURNS void AS $$
DECLARE
    batch TEXT;
BEGIN
    PERFORM ton618_lock_crew_batch(captain);
    SELECT id INTO batch FROM crew_batches WHERE captain_id = captain AND finished_at IS NULL;
    IF batch IS NULL THEN
        RETURN;
    END IF;
    UPDATE crew_batch_members SET state = outcome, changed_at = clock_timestamp() WHERE batch_id = batch AND thread_id = crew;
    -- Read after the lock, so of two crew that stop at once exactly one sees nobody left.
    IF NOT EXISTS (
        SELECT 1 FROM threads t
         WHERE t.captain_id = captain AND ton618_works_for(t.captain_id, t.status, t.archived, t.origin_thread_id, t.is_captain) IS NOT NULL
    ) THEN
        UPDATE crew_batches
           SET finished_at = clock_timestamp(),
               wake_due_at = CASE WHEN summarized_at IS NULL THEN clock_timestamp() END
         WHERE id = batch;
    END IF;
END;
$$ LANGUAGE plpgsql;

CREATE OR REPLACE FUNCTION ton618_track_crew_batch() RETURNS trigger AS $$
DECLARE
    before TEXT;
    after TEXT;
BEGIN
    IF TG_OP <> 'INSERT' THEN
        before := ton618_works_for(OLD.captain_id, OLD.status, OLD.archived, OLD.origin_thread_id, OLD.is_captain);
    END IF;
    IF TG_OP <> 'DELETE' THEN
        after := ton618_works_for(NEW.captain_id, NEW.status, NEW.archived, NEW.origin_thread_id, NEW.is_captain);
    END IF;
    IF before IS NOT DISTINCT FROM after THEN
        RETURN NULL;
    END IF;
    -- Both captains of a crew that changes hands are locked first, in one fixed order: two crew that
    -- swap captains at once must not wait for each other.
    PERFORM ton618_lock_crew_batch(captain)
       FROM (SELECT DISTINCT unnest(ARRAY[before, after]) AS captain ORDER BY 1) AS both_sides WHERE captain IS NOT NULL;
    IF before IS NOT NULL THEN
        PERFORM ton618_crew_stops(before, OLD.id, CASE
            WHEN TG_OP = 'DELETE' THEN 'deleted'
            WHEN NEW.archived THEN 'archived'
            WHEN NEW.captain_id IS DISTINCT FROM OLD.captain_id THEN 'released'
            WHEN NEW.status = 'error' THEN 'failed'
            ELSE 'finished' END);
    END IF;
    IF after IS NOT NULL THEN
        PERFORM ton618_crew_starts(after, NEW.id, COALESCE(NEW.code, ''), COALESCE(NEW.title, ''));
    END IF;
    RETURN NULL;
END;
$$ LANGUAGE plpgsql;

CREATE OR REPLACE TRIGGER trg_track_crew_batch
    AFTER INSERT OR DELETE OR UPDATE OF status, archived, captain_id, origin_thread_id, is_captain ON threads
    FOR EACH ROW EXECUTE FUNCTION ton618_track_crew_batch();

-- Crew already at work when this runs belong to a batch too.
SELECT ton618_crew_starts(t.captain_id, t.id, COALESCE(t.code, ''), COALESCE(t.title, ''))
  FROM threads t
 WHERE ton618_works_for(t.captain_id, t.status, t.archived, t.origin_thread_id, t.is_captain) IS NOT NULL;

-- Why a finished captain turn stays out of the owner's chat. NULL = show it, which is also what every
-- older turn and every turn of an older server gets. Metadata-only, no table rewrite.
ALTER TABLE turns ADD COLUMN IF NOT EXISTS hidden_reason TEXT;
