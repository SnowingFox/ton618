-- 085_outcomes_preserve_pending_proposals.sql (TON-336): guard pending proposed outcomes against
-- legacy single-proposal superseding during zero-downtime hot-reload overlap or rollback to an
-- older binary (7d06c3fe repo_outcome_create.go ran `UPDATE outcomes SET status = 'dismissed'
-- WHERE captain_id = $1 AND status = 'proposed'` before declining requests).
-- Legitimate owner Dismiss runs via DecideOutcomeTransition, which declines pending approve/track
-- requests FIRST inside the same transaction, so EXISTS is false and owner Dismiss proceeds normally.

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
