-- 042_flows.sql: captain flows. A flow is a small graph of steps a captain (or its crew) draws
-- for one owner request (`galaxia flows create`), so the captain Overview can show what was asked,
-- which steps run in parallel, who is on each and how far along each is. Steps link to native
-- issues and crew threads; their status is derived from those at read time, so only manual
-- overrides are stored. Additive and idempotent: kinds, states and statuses are TEXT validated
-- in Go, so new values need no migration and a draining older binary keeps working.

ALTER TABLE workspaces ADD COLUMN IF NOT EXISTS next_flow_number INTEGER NOT NULL DEFAULT 1;

CREATE TABLE IF NOT EXISTS flows (
    id                 TEXT PRIMARY KEY,
    workspace_id       TEXT NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    captain_id         TEXT NOT NULL REFERENCES threads(id) ON DELETE CASCADE,
    code               TEXT NOT NULL,
    number             INTEGER NOT NULL,
    title              TEXT NOT NULL,
    summary            TEXT NOT NULL DEFAULT '',
    -- The owner's words this flow answers, quoted; the thread/turn they were sent in (no FK on
    -- the turn: rewinds delete turns, the flow keeps the quote).
    request_text       TEXT NOT NULL DEFAULT '',
    request_thread_id  TEXT REFERENCES threads(id) ON DELETE SET NULL,
    request_turn_id    TEXT NOT NULL DEFAULT '',
    request_turn_index INTEGER NOT NULL DEFAULT -1,
    request_at         TIMESTAMPTZ,
    state              TEXT NOT NULL DEFAULT 'active',
    created_by_kind    TEXT NOT NULL DEFAULT 'system',
    created_by_id      TEXT NOT NULL DEFAULT '',
    created_by_name    TEXT NOT NULL DEFAULT '',
    created_at         TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at         TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    closed_at          TIMESTAMPTZ,
    UNIQUE (workspace_id, code)
);

CREATE INDEX IF NOT EXISTS idx_flows_captain_state ON flows (captain_id, state, updated_at DESC);

CREATE TABLE IF NOT EXISTS flow_steps (
    id              TEXT PRIMARY KEY,
    flow_id         TEXT NOT NULL REFERENCES flows(id) ON DELETE CASCADE,
    key             TEXT NOT NULL,
    title           TEXT NOT NULL,
    position        INTEGER NOT NULL DEFAULT 0,
    -- NULL: derive from the linked issue / thread / predecessors.
    status_override TEXT,
    note            TEXT NOT NULL DEFAULT '',
    issue_id        TEXT REFERENCES issues(id) ON DELETE SET NULL,
    thread_id       TEXT REFERENCES threads(id) ON DELETE SET NULL,
    -- When the step first started working / finished (for live durations).
    started_at      TIMESTAMPTZ,
    finished_at     TIMESTAMPTZ,
    created_at      TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at      TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    UNIQUE (flow_id, key)
);

CREATE INDEX IF NOT EXISTS idx_flow_steps_issue ON flow_steps (issue_id) WHERE issue_id IS NOT NULL;
CREATE INDEX IF NOT EXISTS idx_flow_steps_thread ON flow_steps (thread_id) WHERE thread_id IS NOT NULL;

CREATE TABLE IF NOT EXISTS flow_edges (
    flow_id      TEXT NOT NULL REFERENCES flows(id) ON DELETE CASCADE,
    from_step_id TEXT NOT NULL REFERENCES flow_steps(id) ON DELETE CASCADE,
    to_step_id   TEXT NOT NULL REFERENCES flow_steps(id) ON DELETE CASCADE,
    PRIMARY KEY (flow_id, from_step_id, to_step_id)
);

CREATE TABLE IF NOT EXISTS flow_events (
    id           TEXT PRIMARY KEY,
    flow_id      TEXT NOT NULL REFERENCES flows(id) ON DELETE CASCADE,
    workspace_id TEXT NOT NULL,
    kind         TEXT NOT NULL,
    actor_kind   TEXT NOT NULL DEFAULT 'system',
    actor_id     TEXT NOT NULL DEFAULT '',
    actor_name   TEXT NOT NULL DEFAULT '',
    step_key     TEXT NOT NULL DEFAULT '',
    from_value   TEXT NOT NULL DEFAULT '',
    to_value     TEXT NOT NULL DEFAULT '',
    created_at   TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_flow_events_flow_created ON flow_events (flow_id, created_at ASC);
