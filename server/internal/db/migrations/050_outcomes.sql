-- 050_outcomes.sql: captain outcomes (TON-169). An outcome is a measurable, ongoing goal a
-- captain owns: one metric with a baseline and a target, readings the captain records on its
-- own cadence, a USD budget (estimated cost of the turns in linked threads) and a task plan.
-- The task plan IS a flow (042): outcomes.flow_id, one flow step per task, so crew created with
-- `--flow FL-n --step key` link themselves and plan changes reuse flow proposals; only each
-- task's expected effect and cost estimate live here (outcome_tasks).
-- A captain has at most one open outcome. Nothing is tracked before the owner clicks Track goal
-- and no crew work starts before a budget is approved (two separate decisions). Decisions are
-- outcome_requests (pending → accepted / declined), rendered as cards in the captain's chat.
-- Additive and idempotent: statuses, kinds and periods are TEXT validated in Go.

ALTER TABLE workspaces ADD COLUMN IF NOT EXISTS next_outcome_number INTEGER NOT NULL DEFAULT 1;

CREATE TABLE IF NOT EXISTS outcomes (
    id                   TEXT PRIMARY KEY,
    workspace_id         TEXT NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    captain_id           TEXT NOT NULL REFERENCES threads(id) ON DELETE CASCADE,
    code                 TEXT NOT NULL,
    number               INTEGER NOT NULL,
    title                TEXT NOT NULL,
    goal                 TEXT NOT NULL DEFAULT '',
    metric               TEXT NOT NULL,
    unit                 TEXT NOT NULL DEFAULT '',
    -- lower | higher (is better)
    direction            TEXT NOT NULL DEFAULT 'lower',
    baseline             DOUBLE PRECISION,
    target               DOUBLE PRECISION,
    -- proposed | scoping | awaiting_approval | running | met_monitoring | paused_budget | paused |
    -- completed | stopped | dismissed
    status               TEXT NOT NULL DEFAULT 'proposed',
    -- hourly | daily | weekly ('' = none yet)
    cadence              TEXT NOT NULL DEFAULT '',
    -- The automation that runs the scheduled check (TON-168; no FK until its table is on main).
    check_automation_id  TEXT,
    -- The task plan (a flow of the same captain).
    flow_id              TEXT REFERENCES flows(id) ON DELETE SET NULL,
    -- Approved budget: a one-time amount plus an optional weekly/monthly recurring amount (USD).
    budget_one_time_usd  DOUBLE PRECISION NOT NULL DEFAULT 0,
    budget_recurring_usd DOUBLE PRECISION NOT NULL DEFAULT 0,
    budget_period        TEXT NOT NULL DEFAULT '',
    budget_approved_at   TIMESTAMPTZ,
    -- Spend counts turns from here (tracking start).
    spend_since          TIMESTAMPTZ,
    budget_warned_at     TIMESTAMPTZ,
    report               JSONB,
    created_by_kind      TEXT NOT NULL DEFAULT 'system',
    created_by_id        TEXT NOT NULL DEFAULT '',
    created_by_name      TEXT NOT NULL DEFAULT '',
    -- The person who clicked Track goal.
    approved_by_id       TEXT NOT NULL DEFAULT '',
    approved_by_name     TEXT NOT NULL DEFAULT '',
    approved_at          TIMESTAMPTZ,
    created_at           TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at           TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    closed_at            TIMESTAMPTZ,
    UNIQUE (workspace_id, code)
);

CREATE INDEX IF NOT EXISTS idx_outcomes_captain_status ON outcomes (captain_id, status, updated_at DESC);
CREATE INDEX IF NOT EXISTS idx_outcomes_workspace_updated ON outcomes (workspace_id, updated_at DESC);
CREATE INDEX IF NOT EXISTS idx_outcomes_flow ON outcomes (flow_id) WHERE flow_id IS NOT NULL;
-- One open outcome per captain (proposals don't count: the owner may still dismiss them).
CREATE UNIQUE INDEX IF NOT EXISTS idx_outcomes_one_open_per_captain ON outcomes (captain_id)
    WHERE status IN ('scoping', 'awaiting_approval', 'running', 'met_monitoring', 'paused_budget', 'paused');

-- Readings: what the captain measured, when.
CREATE TABLE IF NOT EXISTS outcome_measurements (
    id               TEXT PRIMARY KEY,
    outcome_id       TEXT NOT NULL REFERENCES outcomes(id) ON DELETE CASCADE,
    value            DOUBLE PRECISION NOT NULL,
    note             TEXT NOT NULL DEFAULT '',
    source           TEXT NOT NULL DEFAULT '',
    measured_at      TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    recorded_by_kind TEXT NOT NULL DEFAULT 'system',
    recorded_by_id   TEXT NOT NULL DEFAULT '',
    recorded_by_name TEXT NOT NULL DEFAULT '',
    created_at       TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_outcome_measurements_outcome ON outcome_measurements (outcome_id, measured_at ASC);

-- Threads and issues working for the outcome beyond the flow's steps (crew started for it
-- while it had no plan step, things linked by hand).
CREATE TABLE IF NOT EXISTS outcome_links (
    outcome_id TEXT NOT NULL REFERENCES outcomes(id) ON DELETE CASCADE,
    kind       TEXT NOT NULL,
    thread_id  TEXT REFERENCES threads(id) ON DELETE CASCADE,
    issue_id   TEXT REFERENCES issues(id) ON DELETE CASCADE,
    -- started (crew the captain started for it) | linked (attached by hand)
    via        TEXT NOT NULL DEFAULT 'linked',
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE UNIQUE INDEX IF NOT EXISTS idx_outcome_links_thread ON outcome_links (outcome_id, thread_id) WHERE thread_id IS NOT NULL;
CREATE UNIQUE INDEX IF NOT EXISTS idx_outcome_links_issue ON outcome_links (outcome_id, issue_id) WHERE issue_id IS NOT NULL;
CREATE INDEX IF NOT EXISTS idx_outcome_links_thread_any ON outcome_links (thread_id) WHERE thread_id IS NOT NULL;

-- Each plan task's expected effect and cost estimate (the task itself is a flow step).
CREATE TABLE IF NOT EXISTS outcome_tasks (
    outcome_id TEXT NOT NULL REFERENCES outcomes(id) ON DELETE CASCADE,
    step_key   TEXT NOT NULL,
    effect     TEXT NOT NULL DEFAULT '',
    cost_usd   DOUBLE PRECISION NOT NULL DEFAULT 0,
    PRIMARY KEY (outcome_id, step_key)
);

-- Decisions the owner makes on a card: track (Track goal / Dismiss), budget (approve, approve
-- less, decline), complete (accept the acceptance report or keep monitoring). Copies the
-- flow_proposals shape: pending → accepted | declined.
CREATE TABLE IF NOT EXISTS outcome_requests (
    id              TEXT PRIMARY KEY,
    outcome_id      TEXT NOT NULL REFERENCES outcomes(id) ON DELETE CASCADE,
    workspace_id    TEXT NOT NULL,
    -- track | budget | complete
    kind            TEXT NOT NULL,
    state           TEXT NOT NULL DEFAULT 'pending',
    -- kind-specific: budget {oneTimeUsd, recurringUsd, recurringPeriod, reason};
    -- complete {summary, evidence[]}; track {baseline, target, ...suggestions}
    payload         JSONB NOT NULL DEFAULT '{}'::jsonb,
    -- What the approver decided (approve less: the amounts actually granted).
    decision        JSONB,
    -- Where the card shows: the captain thread and the turn that raised it.
    thread_id       TEXT REFERENCES threads(id) ON DELETE SET NULL,
    turn_id         TEXT NOT NULL DEFAULT '',
    from_kind       TEXT NOT NULL DEFAULT 'system',
    from_id         TEXT NOT NULL DEFAULT '',
    from_name       TEXT NOT NULL DEFAULT '',
    decided_by_id   TEXT NOT NULL DEFAULT '',
    decided_by_name TEXT NOT NULL DEFAULT '',
    created_at      TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    decided_at      TIMESTAMPTZ
);

CREATE INDEX IF NOT EXISTS idx_outcome_requests_outcome_state ON outcome_requests (outcome_id, state, created_at);
CREATE INDEX IF NOT EXISTS idx_outcome_requests_thread ON outcome_requests (thread_id, state) WHERE thread_id IS NOT NULL;
-- At most one pending request of each kind per outcome.
CREATE UNIQUE INDEX IF NOT EXISTS idx_outcome_requests_one_pending ON outcome_requests (outcome_id, kind)
    WHERE state = 'pending';

CREATE TABLE IF NOT EXISTS outcome_events (
    id           TEXT PRIMARY KEY,
    outcome_id   TEXT NOT NULL REFERENCES outcomes(id) ON DELETE CASCADE,
    workspace_id TEXT NOT NULL,
    kind         TEXT NOT NULL,
    actor_kind   TEXT NOT NULL DEFAULT 'system',
    actor_id     TEXT NOT NULL DEFAULT '',
    actor_name   TEXT NOT NULL DEFAULT '',
    summary      TEXT NOT NULL DEFAULT '',
    data         JSONB,
    created_at   TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_outcome_events_outcome_created ON outcome_events (outcome_id, created_at ASC);
