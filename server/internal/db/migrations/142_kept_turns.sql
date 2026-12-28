-- +migrate no-transaction
-- 142_kept_turns.sql: what a deleted thread used stays in the usage numbers (TON-611). Before a thread goes, its turns are copied
-- here: who, when, with which model, and how much. No title and no text. A trigger does that, because the ways are many: a person
-- deletes it, its project or captain goes, or nobody used it for 30 days. Who could see the numbers before can still see them.
-- An older server that still runs ignores these tables, and what it deletes is kept too.
--
-- One statement at a time, as in 133: the foreign key and the trigger lock two tables. Every statement can run again.

CREATE TABLE IF NOT EXISTS kept_threads (
    id                 TEXT PRIMARY KEY, -- of the thread that is gone
    workspace_id       TEXT NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    created_by_user_id TEXT NOT NULL DEFAULT '',
    editor_user_ids    TEXT[] NOT NULL DEFAULT '{}',
    visibility         TEXT NOT NULL,
    no_project         BOOLEAN NOT NULL,
    deleted_at         TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_kept_threads_workspace_id ON kept_threads (workspace_id);

CREATE TABLE IF NOT EXISTS kept_turns (
    id                 TEXT PRIMARY KEY, -- of the turn that is gone
    thread_id          TEXT NOT NULL REFERENCES kept_threads(id) ON DELETE CASCADE,
    user_id            TEXT NOT NULL DEFAULT '',
    harness            TEXT NOT NULL DEFAULT '',
    model_key          TEXT NOT NULL DEFAULT '',
    route_id           TEXT NOT NULL DEFAULT '',
    status             TEXT NOT NULL DEFAULT '',
    error_code         TEXT NOT NULL DEFAULT '',
    created_at         TIMESTAMPTZ NOT NULL,
    used_at            TIMESTAMPTZ, -- NULL: it stored no usage
    input_tokens       BIGINT NOT NULL DEFAULT 0,
    output_tokens      BIGINT NOT NULL DEFAULT 0,
    cache_read_tokens  BIGINT NOT NULL DEFAULT 0,
    cache_write_tokens BIGINT NOT NULL DEFAULT 0,
    reasoning_tokens   BIGINT NOT NULL DEFAULT 0,
    total_tokens       BIGINT NOT NULL DEFAULT 0,
    cost_usd           DOUBLE PRECISION NOT NULL DEFAULT 0
);

CREATE INDEX IF NOT EXISTS idx_kept_turns_thread_id ON kept_turns (thread_id);

CREATE INDEX IF NOT EXISTS idx_kept_turns_used_at ON kept_turns (used_at);

CREATE INDEX IF NOT EXISTS idx_kept_turns_created_at ON kept_turns (created_at);

-- keep_turns_of_thread runs before the turns go: they go after their thread's row.
CREATE OR REPLACE FUNCTION keep_turns_of_thread() RETURNS TRIGGER LANGUAGE plpgsql AS $$
BEGIN
    IF NOT EXISTS (SELECT 1 FROM workspaces WHERE id = OLD.workspace_id) THEN
        RETURN OLD; -- the whole workspace goes, and its numbers with it
    END IF;
    INSERT INTO kept_threads (id, workspace_id, created_by_user_id, editor_user_ids, visibility, no_project)
    VALUES (OLD.id, OLD.workspace_id, COALESCE(OLD.created_by_user_id, ''), OLD.editor_user_ids, OLD.visibility, COALESCE(OLD.project_id, '') = '')
    ON CONFLICT (id) DO NOTHING;
    INSERT INTO kept_turns (id, thread_id, user_id, harness, model_key, route_id, status, error_code, created_at, used_at,
        input_tokens, output_tokens, cache_read_tokens, cache_write_tokens, reasoning_tokens, total_tokens, cost_usd)
    SELECT t.id, OLD.id, COALESCE(t.user_id, ''), t.harness, COALESCE(NULLIF(u.model_key, ''), t.model_key),
        COALESCE(NULLIF(t.route_id, ''), OLD.route_id), t.status, t.error_code, t.created_at, u.used_at,
        COALESCE(u.input_tokens, 0), COALESCE(u.output_tokens, 0), COALESCE(u.cache_read_tokens, 0), COALESCE(u.cache_write_tokens, 0),
        COALESCE(u.reasoning_tokens, 0), COALESCE(u.total_tokens, 0), COALESCE(u.cost_usd, 0)
    FROM turns t LEFT JOIN (
        SELECT turn_id, MAX(model_key) AS model_key, MAX(created_at) AS used_at, SUM(input_tokens)::bigint AS input_tokens,
            SUM(output_tokens)::bigint AS output_tokens, SUM(cache_read_tokens)::bigint AS cache_read_tokens,
            SUM(cache_write_tokens)::bigint AS cache_write_tokens, SUM(reasoning_tokens)::bigint AS reasoning_tokens,
            SUM(total_tokens)::bigint AS total_tokens, SUM(cost_usd) AS cost_usd
        FROM turn_usage WHERE thread_id = OLD.id GROUP BY turn_id
    ) u ON u.turn_id = t.id
    WHERE t.thread_id = OLD.id
    ON CONFLICT (id) DO NOTHING;
    RETURN OLD;
END $$;

CREATE OR REPLACE TRIGGER threads_keep_turns BEFORE DELETE ON threads FOR EACH ROW EXECUTE FUNCTION keep_turns_of_thread();
