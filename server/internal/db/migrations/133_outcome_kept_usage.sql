-- +migrate no-transaction
-- 133_outcome_kept_usage.sql: what was spent for an outcome stays in its sum (TON-555). The sum is computed from the usage of the
-- threads that work for it. Before such a usage goes, or its thread stops working for the outcome, it is copied here. Triggers do
-- that, because the ways are many: a deleted thread, issue, project or flow, turns that are taken back, a changed plan, another
-- assignee. Only unlinking a thread takes its cost out. An older server that still runs ignores this table.
--
-- One statement at a time: each trigger locks its table, and a turn that stores its usage writes to two of them. In one transaction
-- the two would wait for each other. Every statement can run again, and a trigger that is there alone does no harm.

CREATE TABLE IF NOT EXISTS outcome_kept_usage (
    outcome_id         TEXT NOT NULL REFERENCES outcomes(id) ON DELETE CASCADE,
    usage_id           TEXT NOT NULL, -- of turn_usage, which may be gone
    thread_id          TEXT NOT NULL, -- may be gone
    model_key          TEXT NOT NULL DEFAULT '',
    input_tokens       BIGINT NOT NULL DEFAULT 0,
    output_tokens      BIGINT NOT NULL DEFAULT 0,
    cache_read_tokens  BIGINT NOT NULL DEFAULT 0,
    cache_write_tokens BIGINT NOT NULL DEFAULT 0,
    cost_usd           DOUBLE PRECISION NOT NULL DEFAULT 0,
    created_at         TIMESTAMPTZ NOT NULL,
    PRIMARY KEY (outcome_id, usage_id)
);

-- outcomes_of_thread: the outcomes a thread works for right now. It is linked to them, on a step of their plan, or assigned to an
-- issue of their plan. The captain's own chat never counts.
CREATE OR REPLACE FUNCTION outcomes_of_thread(tid TEXT) RETURNS TABLE (outcome_id TEXT, since TIMESTAMPTZ) LANGUAGE sql VOLATILE AS $$
    SELECT o.id, o.spend_since FROM outcomes o WHERE o.captain_id <> tid AND o.spend_since IS NOT NULL AND o.id IN (
        SELECT l.outcome_id FROM outcome_links l WHERE l.thread_id = tid
        UNION SELECT p.id FROM flow_steps s JOIN outcomes p ON p.flow_id = s.flow_id WHERE s.thread_id = tid
        UNION SELECT p.id FROM issues i JOIN flow_steps s ON s.issue_id = i.id JOIN outcomes p ON p.flow_id = s.flow_id WHERE i.assigned_thread_id = tid)
$$;

-- keep_usage_row copies one usage for every outcome its thread works for.
CREATE OR REPLACE FUNCTION keep_usage_row(u turn_usage) RETURNS VOID LANGUAGE sql VOLATILE AS $$
    INSERT INTO outcome_kept_usage (outcome_id, usage_id, thread_id, model_key, input_tokens, output_tokens, cache_read_tokens, cache_write_tokens, cost_usd, created_at)
    SELECT o.outcome_id, u.id, u.thread_id, COALESCE((SELECT NULLIF(TRIM(t.model_key), '') FROM turns t WHERE t.id = u.turn_id), NULLIF(TRIM(u.model_key), ''),
            (SELECT NULLIF(TRIM(th.model_key), '') FROM threads th WHERE th.id = u.thread_id), ''),
        u.input_tokens, u.output_tokens, u.cache_read_tokens, u.cache_write_tokens, u.cost_usd, u.created_at
    FROM outcomes_of_thread(u.thread_id) o WHERE u.created_at >= o.since
    ON CONFLICT (outcome_id, usage_id) DO UPDATE SET input_tokens = EXCLUDED.input_tokens, output_tokens = EXCLUDED.output_tokens,
        cache_read_tokens = EXCLUDED.cache_read_tokens, cache_write_tokens = EXCLUDED.cache_write_tokens, cost_usd = EXCLUDED.cost_usd
$$;

-- keep_thread_usage does that for all usage of a thread. The thread's row is locked first, as whoever writes a usage, takes turns
-- back or unlinks does, and every statement after it reads anew: nothing is written between the copy and the change it is for.
-- Whoever changes a plan or an issue holds that row already, so deletions lock those before the threads too (lockWorkOf).
CREATE OR REPLACE FUNCTION keep_thread_usage(tid TEXT) RETURNS VOID LANGUAGE plpgsql AS $$
BEGIN
    IF tid IS NOT NULL AND EXISTS (SELECT 1 FROM outcomes_of_thread(tid)) THEN
        PERFORM 1 FROM threads WHERE id = tid FOR NO KEY UPDATE;
        PERFORM keep_usage_row(u) FROM turn_usage u WHERE u.thread_id = tid;
    END IF;
END $$;

-- keep_issue_usage does it for the thread an issue is assigned to. The issue can go to another one until that thread is locked.
CREATE OR REPLACE FUNCTION keep_issue_usage(iid TEXT) RETURNS VOID LANGUAGE plpgsql AS $$
DECLARE
    tid TEXT;
    kept TEXT;
BEGIN
    LOOP
        SELECT assigned_thread_id INTO tid FROM issues WHERE id = iid;
        EXIT WHEN tid IS NULL OR tid = kept;
        PERFORM keep_thread_usage(tid);
        kept := tid;
    END LOOP;
END $$;

CREATE OR REPLACE FUNCTION keep_outcome_usage_before() RETURNS TRIGGER LANGUAGE plpgsql AS $$
BEGIN
    CASE TG_TABLE_NAME
    WHEN 'threads' THEN PERFORM keep_thread_usage(OLD.id);
    WHEN 'turn_usage' THEN
        PERFORM 1 FROM threads WHERE id = OLD.thread_id FOR NO KEY UPDATE;
        IF FOUND THEN -- else it goes with its thread, which has kept it already
            PERFORM keep_usage_row(OLD);
        END IF;
    WHEN 'issues' THEN PERFORM keep_thread_usage(OLD.assigned_thread_id);
    WHEN 'flow_steps' THEN
        PERFORM keep_thread_usage(OLD.thread_id);
        PERFORM keep_issue_usage(OLD.issue_id);
    WHEN 'flows' THEN -- its steps go with it, and the outcome forgets it, in no certain order
        PERFORM keep_thread_usage(s.thread_id), keep_issue_usage(s.issue_id) FROM flow_steps s WHERE s.flow_id = OLD.id ORDER BY s.id;
    END CASE;
    IF TG_OP = 'DELETE' THEN
        RETURN OLD;
    END IF;
    RETURN NEW;
END $$;

CREATE OR REPLACE TRIGGER threads_keep_outcome_usage BEFORE DELETE ON threads FOR EACH ROW EXECUTE FUNCTION keep_outcome_usage_before();
CREATE OR REPLACE TRIGGER turn_usage_keep_outcome_usage BEFORE DELETE ON turn_usage FOR EACH ROW EXECUTE FUNCTION keep_outcome_usage_before();
CREATE OR REPLACE TRIGGER flows_keep_outcome_usage BEFORE DELETE ON flows FOR EACH ROW EXECUTE FUNCTION keep_outcome_usage_before();
CREATE OR REPLACE TRIGGER flow_steps_keep_outcome_usage BEFORE DELETE ON flow_steps FOR EACH ROW EXECUTE FUNCTION keep_outcome_usage_before();
CREATE OR REPLACE TRIGGER flow_steps_change_keeps_outcome_usage BEFORE UPDATE OF thread_id, issue_id ON flow_steps FOR EACH ROW
    WHEN (OLD.thread_id IS DISTINCT FROM NEW.thread_id OR OLD.issue_id IS DISTINCT FROM NEW.issue_id) EXECUTE FUNCTION keep_outcome_usage_before();
CREATE OR REPLACE TRIGGER issues_keep_outcome_usage BEFORE DELETE ON issues FOR EACH ROW EXECUTE FUNCTION keep_outcome_usage_before();
CREATE OR REPLACE TRIGGER issues_change_keeps_outcome_usage BEFORE UPDATE OF assigned_thread_id ON issues FOR EACH ROW
    WHEN (OLD.assigned_thread_id IS DISTINCT FROM NEW.assigned_thread_id) EXECUTE FUNCTION keep_outcome_usage_before();
