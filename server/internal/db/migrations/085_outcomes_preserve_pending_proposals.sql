-- 085_outcomes_preserve_pending_proposals.sql (TON-336): mixed-version DB guards so hot-reload
-- overlap or rollback to an older binary (7d06c3fe / 503d3e83) stays safe across schema 086:
--
-- 1. trg_outcomes_preserve_pending_proposals: guards pending proposed outcomes against legacy
--    single-proposal superseding (`UPDATE outcomes SET status = 'dismissed' WHERE captain_id = $1
--    AND status = 'proposed'` before declining requests). Legitimate owner Dismiss runs via
--    DecideOutcomeTransition, which declines pending approve/track requests FIRST inside the same
--    transaction, so EXISTS is false and owner Dismiss proceeds normally.
--
-- 2. trg_outcomes_unique_kickoff_claim: enforces that a chat kickoff command
--    (captain_id, kickoff_turn_id, kickoff_steer_id) can be claimed by at most one non-dismissed
--    outcome across mixed binary versions (older binaries exclude 'proposed' in LatestOutcomeKickoff
--    and write kickoff_turn_id + started_from_chat without rechecking). Serialized with a
--    transaction-scoped 2-arg advisory lock; raises SQLSTATE 23505 so a stale writer rolls back
--    cleanly without creating a duplicate claim or duplicate started_from_chat Activity row.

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
BEGIN
    IF NEW.kickoff_turn_id <> '' AND NEW.status <> 'dismissed' THEN
        IF TG_OP = 'INSERT'
           OR OLD.kickoff_turn_id IS DISTINCT FROM NEW.kickoff_turn_id
           OR OLD.kickoff_steer_id IS DISTINCT FROM NEW.kickoff_steer_id
           OR OLD.status = 'dismissed'
        THEN
            PERFORM pg_advisory_xact_lock(
                hashtext('outcome_kickoff'),
                hashtext(NEW.captain_id || ':' || NEW.kickoff_turn_id || ':' || NEW.kickoff_steer_id)
            );
            IF EXISTS (
                SELECT 1 FROM outcomes
                WHERE captain_id = NEW.captain_id
                  AND kickoff_turn_id = NEW.kickoff_turn_id
                  AND kickoff_steer_id = NEW.kickoff_steer_id
                  AND status <> 'dismissed'
                  AND id <> NEW.id
            ) THEN
                RAISE EXCEPTION 'kickoff command already claimed by another outcome'
                    USING ERRCODE = '23505',
                          CONSTRAINT = 'idx_outcomes_unique_kickoff_claim';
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
