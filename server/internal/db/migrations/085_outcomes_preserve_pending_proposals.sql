-- 085_outcomes_preserve_pending_proposals.sql (TON-336): mixed-version DB guards so hot-reload
-- overlap or rollback to an older binary (e2ebaef5) stays safe and error-free across schema 086:
--
-- 1. trg_outcomes_preserve_pending_proposals: guards pending proposed outcomes against legacy
--    single-proposal superseding (`UPDATE outcomes SET status = 'dismissed' WHERE captain_id = $1
--    AND status = 'proposed'` before declining requests). Legitimate owner Dismiss runs via
--    DecideOutcomeTransition, which declines pending approve/track requests FIRST inside the same
--    transaction, so EXISTS is false and owner Dismiss proceeds normally.
--
-- 2. trg_outcomes_guard_terminal_status: prevents stale legacy writes from resurrecting terminal
--    outcomes: a dismissed proposal can NEVER transition to another status (e.g. dismissed ->
--    stopped), and a stopped/completed outcome can NEVER transition back to awaiting_approval.
--    Raises SQLSTATE 23505. Stale lifecycle writes (e.g. old Stop after Dismiss) map 23505 to
--    HTTP 409 Conflict on both old (e2ebaef5) and new writers. Note: old e2ebaef5
--    handleRequestOutcomeBudget discards the UpdateOutcome error (`_ = s.db.UpdateOutcome(...)`),
--    so during the drain window a stale old-binary budget request after Stop/Complete returns
--    HTTP 200 with status unchanged, 0 pending requests (declined by trigger #4 below), and 1
--    budget_requested Activity row (accepted legacy drain-window behaviour: no 500, no reopen,
--    no pending request). New-binary stale budget requests return HTTP 409 atomically.
--
-- 3. trg_outcomes_unique_kickoff_claim + trg_outcome_events_sync_kickoff: enforces that a chat
--    kickoff command (captain_id, kickoff_turn_id, kickoff_steer_id) is claimed by at most one
--    non-dismissed outcome across mixed binary versions WITHOUT returning HTTP 500 or misattributing
--    proposals to unrelated earlier commands. On a colliding create/proposal claim, clears all
--    three kickoff columns (leaving the row unlinked) and suppresses its mismatched
--    started_from_chat Activity row.
--
-- 4. trg_outcome_requests_guard_closed: prevents stale legacy writers from leaving pending
--    outcome_requests on an already-closed (stopped/completed/dismissed) outcome by converting
--    any pending insert to state='declined', decided_by_name='closed' (accepted drain-window
--    behaviour for old e2ebaef5 budget handlers that return 200 after discarding the status-update
--    error). New-binary handlers reject closed outcomes with HTTP 409 before inserting.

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

CREATE OR REPLACE FUNCTION guard_outcome_terminal_status()
RETURNS trigger
LANGUAGE plpgsql
AS $$
BEGIN
    IF OLD.status = 'dismissed' AND NEW.status <> 'dismissed' THEN
        RAISE EXCEPTION 'dismissed outcome cannot transition to %', NEW.status
            USING ERRCODE = '23505',
                  CONSTRAINT = 'idx_outcomes_terminal_status_guard';
    END IF;
    IF OLD.status IN ('stopped', 'completed') AND NEW.status = 'awaiting_approval' THEN
        RAISE EXCEPTION 'closed outcome (%) cannot transition to awaiting_approval', OLD.status
            USING ERRCODE = '23505',
                  CONSTRAINT = 'idx_outcomes_terminal_status_guard';
    END IF;
    RETURN NEW;
END;
$$;

DROP TRIGGER IF EXISTS trg_outcomes_guard_terminal_status ON outcomes;
CREATE TRIGGER trg_outcomes_guard_terminal_status
    BEFORE UPDATE OF status ON outcomes
    FOR EACH ROW
    WHEN (OLD.status IN ('dismissed', 'stopped', 'completed') AND NEW.status <> OLD.status)
    EXECUTE FUNCTION guard_outcome_terminal_status();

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
                NEW.kickoff_thread_id := '';
                NEW.kickoff_turn_id := '';
                NEW.kickoff_steer_id := '';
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
BEGIN
    IF NEW.kind = 'started_from_chat' THEN
        IF NOT EXISTS (
            SELECT 1 FROM outcomes o
            WHERE o.id = NEW.outcome_id
              AND o.kickoff_turn_id <> ''
              AND o.kickoff_thread_id = COALESCE(NEW.data->>'threadId', '')
              AND o.kickoff_turn_id = COALESCE(NEW.data->>'turnId', '')
              AND o.kickoff_steer_id = COALESCE(NEW.data->>'steerId', '')
        ) THEN
            RETURN NULL;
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

-- Accepted legacy drain-window behaviour: old e2ebaef5 handleRequestOutcomeBudget inserts the
-- request + budget_requested event, discards the 23505 from trg_outcomes_guard_terminal_status,
-- and returns HTTP 200. Converting pending inserts on closed outcomes to state='declined'
-- (decided_by_name='closed') guarantees 0 pending requests and no reopen (no 500), leaving only
-- the 1 declined request row and 1 Activity event; new writers reject with 409 before inserting.
CREATE OR REPLACE FUNCTION guard_outcome_request_on_closed_outcome()
RETURNS trigger
LANGUAGE plpgsql
AS $$
BEGIN
    IF NEW.state = 'pending' THEN
        IF EXISTS (
            SELECT 1 FROM outcomes
            WHERE id = NEW.outcome_id
              AND status IN ('stopped', 'completed', 'dismissed')
        ) THEN
            NEW.state := 'declined';
            NEW.decided_by_name := 'closed';
            NEW.decided_at := NOW();
        END IF;
    END IF;
    RETURN NEW;
END;
$$;

DROP TRIGGER IF EXISTS trg_outcome_requests_guard_closed ON outcome_requests;
CREATE TRIGGER trg_outcome_requests_guard_closed
    BEFORE INSERT ON outcome_requests
    FOR EACH ROW
    WHEN (NEW.state = 'pending')
    EXECUTE FUNCTION guard_outcome_request_on_closed_outcome();
