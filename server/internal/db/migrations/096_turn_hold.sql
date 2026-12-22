-- 096_turn_hold.sql (TON-386): new turns are held while an update is installed.
--
-- turn_hold has one row. While it is on, no turn is created on any server that shares this database.
-- Messages, crew updates, automations and timers wait in thread_queued_messages and run after it.
--
-- The rules live in the functions below: the limits, what a second hold does, and the log. The
-- server's own Hold and Resume call them, and so can a deploy script that has no sign-in:
--   SELECT * FROM turn_hold_start('deploy script', 60, 'install 1.4.2');
--   SELECT * FROM turn_hold_start('deploy script', 60, 'install 1.4.2', change_end => TRUE);
--   SELECT * FROM turn_hold_status;
--   SELECT * FROM turn_hold_end('deploy script');
-- They give nobody a new right: they run with the caller's own rights (no SECURITY DEFINER), and
-- only the role that owns them may call them (EXECUTE is revoked from PUBLIC). That role can change
-- every table here anyway. The web and the CLI stay with the server operator.

CREATE TABLE IF NOT EXISTS turn_hold (
    id           BOOLEAN PRIMARY KEY DEFAULT TRUE CHECK (id),
    started_at   TIMESTAMPTZ,
    started_by   TEXT NOT NULL DEFAULT '',  -- a user id, or what a script calls itself
    reason       TEXT NOT NULL DEFAULT '',
    held_until   TIMESTAMPTZ,
    ended_at     TIMESTAMPTZ,
    ended_by     TEXT NOT NULL DEFAULT '',
    ended_reason TEXT NOT NULL DEFAULT ''   -- 'resumed' | 'expired'
);
INSERT INTO turn_hold (id) VALUES (TRUE) ON CONFLICT (id) DO NOTHING;

-- Every change of the hold, by whoever made it. One server reports each entry (reported_at).
CREATE TABLE IF NOT EXISTS turn_hold_log (
    id            BIGSERIAL PRIMARY KEY,
    at            TIMESTAMPTZ NOT NULL DEFAULT clock_timestamp(),
    action        TEXT NOT NULL,            -- 'hold' | 'change_end' | 'resume' | 'expired'
    by_whom       TEXT NOT NULL DEFAULT '',
    reason        TEXT NOT NULL DEFAULT '',
    held_until    TIMESTAMPTZ,
    running_turns INTEGER NOT NULL DEFAULT 0,
    reported_at   TIMESTAMPTZ
);

-- held marks what waits for the hold; options are the settings it was sent with. start_error: it
-- could not start afterwards. It is kept for its sender and no longer blocks.
ALTER TABLE thread_queued_messages
    ADD COLUMN IF NOT EXISTS held        BOOLEAN NOT NULL DEFAULT FALSE,
    ADD COLUMN IF NOT EXISTS options     JSONB,
    ADD COLUMN IF NOT EXISTS start_error TEXT NOT NULL DEFAULT '';

-- The queued messages a turn was made of.
ALTER TABLE turns ADD COLUMN IF NOT EXISTS queued_ids TEXT[] NOT NULL DEFAULT '{}';

-- A crew update, from before its turn counts as ended until the thread it is for has it (as a turn, a
-- message to a running turn, or a queued message). A server that stops in between leaves it here and
-- the next one delivers it.
CREATE TABLE IF NOT EXISTS crew_updates (
    id         TEXT PRIMARY KEY,
    seq        BIGINT GENERATED ALWAYS AS IDENTITY, -- their order, over all servers
    bot_id     TEXT NOT NULL,               -- the thread it is for
    thread_id  TEXT NOT NULL,               -- the crew thread it is about
    status     TEXT NOT NULL,
    summary    TEXT NOT NULL DEFAULT '',
    created_at TIMESTAMPTZ NOT NULL DEFAULT clock_timestamp(),
    taken_at   TIMESTAMPTZ NOT NULL DEFAULT clock_timestamp() -- when a server last took it on
);

-- When the queues were last looked at, so all servers together start waiting threads gradually.
CREATE TABLE IF NOT EXISTS queue_sweep (
    id BOOLEAN PRIMARY KEY DEFAULT TRUE CHECK (id),
    at TIMESTAMPTZ NOT NULL DEFAULT '-infinity'
);
INSERT INTO queue_sweep (id) VALUES (TRUE) ON CONFLICT (id) DO NOTHING;

-- Provider calls that can start or wake a sandbox and don't show in cloud_sandboxes.state: a connect
-- to one that should be running, and the sandbox of a connection test.
CREATE TABLE IF NOT EXISTS cloud_starts (
    id         TEXT PRIMARY KEY,
    started_at TIMESTAMPTZ NOT NULL DEFAULT clock_timestamp()
);

CREATE OR REPLACE FUNCTION turn_hold_on(h turn_hold) RETURNS BOOLEAN LANGUAGE sql VOLATILE AS $$
    SELECT COALESCE(h.held_until > clock_timestamp() AND h.ended_at IS NULL, FALSE)
$$;

-- What the hold waits for and what waits for it. A turn counts as running until its crew update is
-- stored. ready: the server can be stopped, nothing is cut off or lost. A start that is older than 10
-- minutes belongs to a server that is gone.
CREATE OR REPLACE VIEW turn_hold_status AS
SELECT s.active,
       s.active AND s.running_turns = 0 AND s.starting_sandboxes = 0 AS ready,
       s.started_at, s.started_by, s.reason, s.held_until, s.ended_at, s.ended_by, s.ended_reason,
       s.running_turns, s.awaiting_person, s.starting_sandboxes, s.waiting_messages, s.waiting_threads
FROM (
    SELECT turn_hold_on(h) AS active,
        h.started_at, h.started_by, h.reason, h.held_until, h.ended_at, h.ended_by, h.ended_reason,
        (SELECT COUNT(*) FROM turns WHERE status IN ('queued', 'running'))::INTEGER AS running_turns,
        (SELECT COUNT(*) FROM turns r JOIN threads t ON t.id = r.thread_id
            WHERE r.status IN ('queued', 'running') AND t.status LIKE 'awaiting%')::INTEGER AS awaiting_person,
        ((SELECT COUNT(*) FROM cloud_sandboxes WHERE state IN ('requested', 'creating', 'resuming')
                AND updated_at > clock_timestamp() - INTERVAL '10 minutes')
            + (SELECT COUNT(*) FROM cloud_starts WHERE started_at > clock_timestamp() - INTERVAL '10 minutes'))::INTEGER AS starting_sandboxes,
        (SELECT COUNT(*) FROM thread_queued_messages q JOIN threads t ON t.id = q.thread_id
            WHERE q.held AND NOT t.archived)::INTEGER AS waiting_messages,
        (SELECT COUNT(DISTINCT q.thread_id) FROM thread_queued_messages q JOIN threads t ON t.id = q.thread_id
            WHERE q.held AND NOT t.archived)::INTEGER AS waiting_threads
    FROM turn_hold h WHERE h.id
) s;

-- turn_hold_expire closes a hold whose time is over. Only one caller logs it.
CREATE OR REPLACE FUNCTION turn_hold_expire() RETURNS turn_hold_status LANGUAGE plpgsql AS $$
DECLARE
    result turn_hold_status;
BEGIN
    UPDATE turn_hold SET ended_at = held_until, ended_by = '', ended_reason = 'expired'
        WHERE id AND ended_at IS NULL AND held_until <= clock_timestamp();
    IF FOUND THEN
        INSERT INTO turn_hold_log (action, reason, held_until, running_turns)
            SELECT 'expired', s.reason, s.held_until, s.running_turns FROM turn_hold_status s;
    END IF;
    SELECT * INTO result FROM turn_hold_status;
    RETURN result;
END
$$;

-- turn_hold_start holds new turns for 1 to 60 minutes (NULL: 15). Every turn whose creation began
-- before has committed when it returns, so none appears afterwards. A hold that is already on is
-- returned as it is; change_end moves its end to that many minutes from now.
CREATE OR REPLACE FUNCTION turn_hold_start(by_whom TEXT, minutes INTEGER DEFAULT NULL, why TEXT DEFAULT '', change_end BOOLEAN DEFAULT FALSE)
RETURNS turn_hold_status LANGUAGE plpgsql AS $$
DECLARE
    h      turn_hold;
    result turn_hold_status;
    long   INTERVAL := make_interval(mins => COALESCE(minutes, 15));
BEGIN
    IF long < INTERVAL '1 minute' OR long > INTERVAL '60 minutes' THEN
        RAISE EXCEPTION 'a hold lasts 1 to 60 minutes, not %', minutes USING ERRCODE = 'invalid_parameter_value';
    END IF;
    IF btrim(COALESCE(by_whom, '')) = '' THEN
        RAISE EXCEPTION 'say who holds new turns' USING ERRCODE = 'invalid_parameter_value';
    END IF;
    PERFORM turn_hold_expire();
    SELECT * INTO h FROM turn_hold WHERE id FOR UPDATE; -- waits for the turns being created now
    IF NOT turn_hold_on(h) THEN
        UPDATE turn_hold SET started_at = clock_timestamp(), started_by = btrim(by_whom), reason = left(btrim(COALESCE(why, '')), 200),
            held_until = clock_timestamp() + long, ended_at = NULL, ended_by = '', ended_reason = '' WHERE id;
        -- What already waits for a running turn waits for the hold too.
        UPDATE thread_queued_messages SET held = TRUE WHERE NOT held AND start_error = '';
        INSERT INTO turn_hold_log (action, by_whom, reason, held_until, running_turns)
            SELECT 'hold', s.started_by, s.reason, s.held_until, s.running_turns FROM turn_hold_status s;
    ELSIF change_end THEN
        UPDATE turn_hold SET held_until = clock_timestamp() + long WHERE id;
        INSERT INTO turn_hold_log (action, by_whom, reason, held_until, running_turns)
            SELECT 'change_end', btrim(by_whom), left(btrim(COALESCE(why, '')), 200), s.held_until, s.running_turns FROM turn_hold_status s;
    END IF;
    SELECT * INTO result FROM turn_hold_status;
    RETURN result;
END
$$;

-- turn_hold_end ends the hold. Without one it changes nothing.
CREATE OR REPLACE FUNCTION turn_hold_end(by_whom TEXT) RETURNS turn_hold_status LANGUAGE plpgsql AS $$
DECLARE
    result turn_hold_status;
BEGIN
    PERFORM turn_hold_expire();
    UPDATE turn_hold h SET ended_at = clock_timestamp(), ended_by = btrim(COALESCE(by_whom, '')), ended_reason = 'resumed'
        WHERE h.id AND turn_hold_on(h);
    IF FOUND THEN
        INSERT INTO turn_hold_log (action, by_whom, reason, held_until, running_turns)
            SELECT 'resume', s.ended_by, s.reason, s.held_until, s.running_turns FROM turn_hold_status s;
    END IF;
    SELECT * INTO result FROM turn_hold_status;
    RETURN result;
END
$$;

REVOKE ALL ON FUNCTION turn_hold_on(turn_hold) FROM PUBLIC;
REVOKE ALL ON FUNCTION turn_hold_expire() FROM PUBLIC;
REVOKE ALL ON FUNCTION turn_hold_start(TEXT, INTEGER, TEXT, BOOLEAN) FROM PUBLIC;
REVOKE ALL ON FUNCTION turn_hold_end(TEXT) FROM PUBLIC;
