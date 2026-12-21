-- 085_outcomes_preserve_pending_proposals.sql (TON-336): mixed-version DB guards so hot-reload
-- overlap or rollback to an older binary (f1deb8f8) stays safe and error-free across schema 086:
--
-- 1. trg_outcomes_preserve_pending_proposals: guards pending proposed outcomes against legacy
--    single-proposal superseding (`UPDATE outcomes SET status = 'dismissed' WHERE captain_id = $1
--    AND status = 'proposed'` before declining requests). Legitimate owner Dismiss runs via
--    DecideOutcomeTransition, which declines pending approve/track requests FIRST inside the same
--    transaction, so EXISTS is false and owner Dismiss proceeds normally.
--
-- 2. trg_outcomes_unique_kickoff_claim + trg_outcome_events_sync_kickoff: enforces that a chat
--    kickoff command (captain_id, kickoff_turn_id, kickoff_steer_id) is claimed by at most one
--    non-dismissed outcome across mixed binary versions WITHOUT turning stale legacy writes
--    (f1deb8f8 LatestOutcomeKickoff excludes 'proposed' and writes kickoff via UPDATE outside the
--    INSERT unique handler) into HTTP 500s. Serialized per captain via a transaction-scoped 2-arg
--    advisory lock:
--    - On a duplicate claim during proposal/creation, re-assigns to the newest unclaimed kickoff
--      command on the same captain (if any), else clears the kickoff columns; trg_outcome_events_sync_kickoff
--      then rewrites or suppresses the follow-up started_from_chat Activity row so outcomes and
--      Activity always match 1:1.
--    - On reopening a previously dismissed outcome whose kickoff is now held by another active
--      outcome, raises SQLSTATE 23505 so historical Activity stays consistent.

CREATE OR REPLACE FUNCTION preserve_proposed_outcomes_with_pending_requests()
RETURNS trigger
LANGUAGE plpgsql
AS $$
BEGIN
    IF OLD.status = 'proposed' AND NEW.status = 'dismissed' THEN
        IF EXISTS (
            SELECT 1 FROM outcome_requests
            WHERE outcome_id = NEW.id
              AND state = 'pending'
              AND kind IN ('approve', 'track')
        ) THEN
            RETURN NULL;
        END IF;
    END IF;
    RETURN NEW;
END;
$$;

DROP TRIGGER IF EXISTS trg_outcomes_preserve_pending_proposals ON outcomes;
CREATE TRIGGER trg_outcomes_preserve_pending_proposals
    BEFORE UPDATE OF status ON outcomes
    FOR EACH ROW
    WHEN (OLD.status = 'proposed' AND NEW.status = 'dismissed')
    EXECUTE FUNCTION preserve_proposed_outcomes_with_pending_requests();

CREATE OR REPLACE FUNCTION enforce_unique_outcome_kickoff_claim()
RETURNS trigger
LANGUAGE plpgsql
AS $$
DECLARE
    next_thread_id TEXT;
    next_turn_id   TEXT;
    next_steer_id  TEXT;
BEGIN
    IF NEW.kickoff_turn_id <> '' AND NEW.status <> 'dismissed' THEN
        IF TG_OP = 'INSERT'
           OR OLD.kickoff_turn_id IS DISTINCT FROM NEW.kickoff_turn_id
           OR OLD.kickoff_steer_id IS DISTINCT FROM NEW.kickoff_steer_id
           OR OLD.status = 'dismissed'
        THEN
            PERFORM pg_advisory_xact_lock(
                hashtext('outcome_kickoff_captain'),
                hashtext(NEW.captain_id)
            );
            IF EXISTS (
                SELECT 1 FROM outcomes
                WHERE captain_id = NEW.captain_id
                  AND kickoff_turn_id = NEW.kickoff_turn_id
                  AND kickoff_steer_id = NEW.kickoff_steer_id
                  AND status <> 'dismissed'
                  AND id <> NEW.id
            ) THEN
                IF TG_OP = 'UPDATE' AND OLD.status = 'dismissed' THEN
                    RAISE EXCEPTION 'kickoff command already claimed by another outcome'
                        USING ERRCODE = '23505',
                              CONSTRAINT = 'idx_outcomes_unique_kickoff_claim';
                END IF;

                SELECT k.thread_id, k.turn_id, k.steer_id
                  INTO next_thread_id, next_turn_id, next_steer_id
                FROM (
                    SELECT t.thread_id, t.id AS turn_id, '' AS steer_id, t.started_at AS at
                    FROM turns t
                    WHERE t.thread_id = NEW.captain_id
                      AND t.intent = 'outcome_new'
                      AND t.started_at >= NOW() - interval '7 days'
                    UNION ALL
                    SELECT b.thread_id, b.turn_id, COALESCE(b.payload->>'steerId', ''), b.created_at
                    FROM thread_blocks b
                    WHERE b.thread_id = NEW.captain_id
                      AND b.kind = 'steer'
                      AND b.turn_id IS NOT NULL
                      AND b.payload->>'intent' = 'outcome_new'
                      AND b.created_at >= NOW() - interval '7 days'
                ) k
                WHERE NOT EXISTS (
                    SELECT 1 FROM outcomes o
                    WHERE o.captain_id = NEW.captain_id
                      AND o.kickoff_turn_id = k.turn_id
                      AND o.kickoff_steer_id = k.steer_id
                      AND o.status <> 'dismissed'
                      AND o.id <> NEW.id
                )
                ORDER BY k.at DESC
                LIMIT 1;

                IF FOUND THEN
                    NEW.kickoff_thread_id := next_thread_id;
                    NEW.kickoff_turn_id := next_turn_id;
                    NEW.kickoff_steer_id := next_steer_id;
                ELSE
                    NEW.kickoff_thread_id := '';
                    NEW.kickoff_turn_id := '';
                    NEW.kickoff_steer_id := '';
                END IF;
            END IF;
        END IF;
    END IF;
    RETURN NEW;
END;
$$;

DROP TRIGGER IF EXISTS trg_outcomes_unique_kickoff_claim ON outcomes;
CREATE TRIGGER trg_outcomes_unique_kickoff_claim
    BEFORE INSERT OR UPDATE OF kickoff_turn_id, kickoff_steer_id, status ON outcomes
    FOR EACH ROW
    WHEN (NEW.kickoff_turn_id <> '' AND NEW.status <> 'dismissed')
    EXECUTE FUNCTION enforce_unique_outcome_kickoff_claim();

CREATE OR REPLACE FUNCTION sync_outcome_kickoff_activity_event()
RETURNS trigger
LANGUAGE plpgsql
AS $$
DECLARE
    o_thread_id TEXT;
    o_turn_id   TEXT;
    o_steer_id  TEXT;
    k_at        TIMESTAMPTZ;
BEGIN
    IF NEW.kind = 'started_from_chat' THEN
        SELECT kickoff_thread_id, kickoff_turn_id, kickoff_steer_id
          INTO o_thread_id, o_turn_id, o_steer_id
        FROM outcomes
        WHERE id = NEW.outcome_id;

        IF NOT FOUND OR COALESCE(o_turn_id, '') = '' THEN
            RETURN NULL;
        END IF;

        IF COALESCE(NEW.data->>'turnId', '') IS DISTINCT FROM o_turn_id
           OR COALESCE(NEW.data->>'steerId', '') IS DISTINCT FROM o_steer_id
           OR COALESCE(NEW.data->>'threadId', '') IS DISTINCT FROM o_thread_id
        THEN
            NEW.data := jsonb_build_object(
                'threadId', o_thread_id,
                'turnId', o_turn_id,
                'steerId', o_steer_id
            );
            IF o_steer_id = '' THEN
                SELECT t.started_at INTO k_at
                FROM turns t
                WHERE t.id = o_turn_id;
            ELSE
                SELECT b.created_at INTO k_at
                FROM thread_blocks b
                WHERE b.thread_id = o_thread_id
                  AND b.turn_id = o_turn_id
                  AND b.kind = 'steer'
                  AND COALESCE(b.payload->>'steerId', '') = o_steer_id
                ORDER BY b.created_at DESC
                LIMIT 1;
            END IF;
            IF k_at IS NOT NULL THEN
                NEW.created_at := k_at;
            END IF;
        END IF;
    END IF;
    RETURN NEW;
END;
$$;

DROP TRIGGER IF EXISTS trg_outcome_events_sync_kickoff ON outcome_events;
CREATE TRIGGER trg_outcome_events_sync_kickoff
    BEFORE INSERT ON outcome_events
    FOR EACH ROW
    WHEN (NEW.kind = 'started_from_chat')
    EXECUTE FUNCTION sync_outcome_kickoff_activity_event();
