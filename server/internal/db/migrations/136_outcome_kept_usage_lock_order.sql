-- +migrate no-transaction
-- 136_outcome_kept_usage_lock_order.sql: whoever writes to plans, issues and threads at the same time locks them in this order
-- (TON-564, lockWorkOf), so that no two writes wait for each other. This is keep_outcome_usage_before of 133 with the new issue of a
-- step locked before its thread, and the trigger on issues under a name that lets it run after trg_inherit_issue_scope, which locks
-- the parent issue. One statement at a time, as in 133. With both triggers there for a moment, a cost is only copied twice into the
-- same row.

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
        IF TG_OP = 'UPDATE' THEN
            IF NEW.issue_id IS DISTINCT FROM OLD.issue_id THEN -- its foreign key needs the new issue: issues before threads
                PERFORM 1 FROM issues WHERE id = NEW.issue_id FOR KEY SHARE;
            END IF;
        END IF;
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

CREATE OR REPLACE TRIGGER zz_issues_change_keeps_outcome_usage BEFORE UPDATE OF assigned_thread_id ON issues FOR EACH ROW
    WHEN (OLD.assigned_thread_id IS DISTINCT FROM NEW.assigned_thread_id) EXECUTE FUNCTION keep_outcome_usage_before();
DROP TRIGGER IF EXISTS issues_change_keeps_outcome_usage ON issues;
