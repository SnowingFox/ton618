-- 049_automations.sql: durable wake-ups and automations (TON-168).
--
-- automations: a stored prompt that runs as its run-as user when any of its triggers fires.
--   target_kind captain: the captain (or, in single mode, a standing thread) is woken with the
--   instructions; project: a new thread per run (thread_mode new) or one standing thread
--   (thread_mode single). Kind, mode and status columns are TEXT validated in Go, so new values
--   need no migration.
-- automation_triggers: schedule (5-field cron in an IANA tz, or a one-time run_at) and manual.
--   kind/config leave room for webhook and GitHub triggers later. next_fire_at is the scheduler's
--   cursor: a due trigger fires once and moves to its next time after now, so runs missed while
--   the server was down fold into one.
-- automation_runs: every fire, including skipped ones (cap reached, preflight said no), with the
--   thread it ran in and the estimated cost of that run.
-- thread_wakeups: a future message to a thread (a timer the agent set with `galaxia wake`, an
--   automation's wake, an outcome check). The scheduler delivers due rows once.

CREATE TABLE IF NOT EXISTS automations (
    id                  TEXT PRIMARY KEY,
    workspace_id        TEXT NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    name                TEXT NOT NULL,
    description         TEXT NOT NULL DEFAULT '',
    instructions        TEXT NOT NULL DEFAULT '',
    target_kind         TEXT NOT NULL DEFAULT 'captain',
    captain_id          TEXT REFERENCES threads(id) ON DELETE CASCADE,
    project_id          TEXT REFERENCES projects(id) ON DELETE CASCADE,
    thread_mode         TEXT NOT NULL DEFAULT 'new',
    standing_thread_id  TEXT REFERENCES threads(id) ON DELETE SET NULL,
    run_as_user_id      TEXT REFERENCES users(id) ON DELETE SET NULL,
    created_by_user_id  TEXT REFERENCES users(id) ON DELETE SET NULL,
    -- created_by_thread_id: the captain that drafted it from chat (then it waits for approval).
    created_by_thread_id TEXT REFERENCES threads(id) ON DELETE SET NULL,
    enabled             BOOLEAN NOT NULL DEFAULT TRUE,
    -- disabled_reason: why the server turned it off (run-as user left, captain archived).
    disabled_reason     TEXT NOT NULL DEFAULT '',
    -- approval: '' (none needed) | pending | approved | rejected.
    approval            TEXT NOT NULL DEFAULT '',
    harness             TEXT NOT NULL DEFAULT '',
    model_key           TEXT NOT NULL DEFAULT '',
    route_id            TEXT NOT NULL DEFAULT '',
    max_runs_per_day    INTEGER NOT NULL DEFAULT 0,
    preflight           TEXT NOT NULL DEFAULT '',
    notify_on_failure   BOOLEAN NOT NULL DEFAULT FALSE,
    -- outcome_id: the outcome (TON-169) whose scheduled check this is; one per outcome.
    outcome_id          TEXT,
    outcome_metric      TEXT NOT NULL DEFAULT '',
    -- request_id: the creator's idempotency key (a retried create returns the same row).
    request_id          TEXT,
    created_at          TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at          TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
CREATE INDEX IF NOT EXISTS idx_automations_workspace ON automations (workspace_id, created_at DESC);
CREATE INDEX IF NOT EXISTS idx_automations_captain ON automations (captain_id) WHERE captain_id IS NOT NULL;
CREATE UNIQUE INDEX IF NOT EXISTS idx_automations_outcome ON automations (outcome_id) WHERE outcome_id IS NOT NULL;
CREATE UNIQUE INDEX IF NOT EXISTS idx_automations_request ON automations (workspace_id, request_id) WHERE request_id IS NOT NULL;

CREATE TABLE IF NOT EXISTS automation_triggers (
    id              TEXT PRIMARY KEY,
    automation_id   TEXT NOT NULL REFERENCES automations(id) ON DELETE CASCADE,
    kind            TEXT NOT NULL DEFAULT 'schedule',
    cron            TEXT NOT NULL DEFAULT '',
    timezone        TEXT NOT NULL DEFAULT 'UTC',
    run_at          TIMESTAMPTZ,
    -- config: kind-specific settings for later trigger kinds (webhook secret hash, GitHub event).
    config          JSONB NOT NULL DEFAULT '{}'::jsonb,
    position        INTEGER NOT NULL DEFAULT 0,
    next_fire_at    TIMESTAMPTZ,
    last_fired_at   TIMESTAMPTZ,
    created_at      TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
CREATE INDEX IF NOT EXISTS idx_automation_triggers_automation ON automation_triggers (automation_id, position);
CREATE INDEX IF NOT EXISTS idx_automation_triggers_due ON automation_triggers (next_fire_at) WHERE next_fire_at IS NOT NULL;

CREATE TABLE IF NOT EXISTS automation_runs (
    id              TEXT PRIMARY KEY,
    automation_id   TEXT NOT NULL REFERENCES automations(id) ON DELETE CASCADE,
    workspace_id    TEXT NOT NULL,
    trigger_id      TEXT,
    -- trigger_kind: schedule | manual | test.
    trigger_kind    TEXT NOT NULL DEFAULT 'schedule',
    -- status: queued | running | done | failed | skipped.
    status          TEXT NOT NULL DEFAULT 'queued',
    reason          TEXT NOT NULL DEFAULT '',
    -- folded: how many scheduled fire times this one run stands for (missed while down).
    folded          INTEGER NOT NULL DEFAULT 1,
    scheduled_for   TIMESTAMPTZ,
    thread_id       TEXT REFERENCES threads(id) ON DELETE SET NULL,
    turn_id         TEXT,
    started_by_user_id TEXT REFERENCES users(id) ON DELETE SET NULL,
    cost_usd        DOUBLE PRECISION NOT NULL DEFAULT 0,
    created_at      TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    started_at      TIMESTAMPTZ,
    finished_at     TIMESTAMPTZ
);
CREATE INDEX IF NOT EXISTS idx_automation_runs_automation ON automation_runs (automation_id, created_at DESC);
CREATE INDEX IF NOT EXISTS idx_automation_runs_open ON automation_runs (status) WHERE status IN ('queued', 'running');
CREATE INDEX IF NOT EXISTS idx_automation_runs_turn ON automation_runs (turn_id) WHERE turn_id IS NOT NULL;
-- One run per scheduled time: a second server generation that races the claim cannot double-fire.
CREATE UNIQUE INDEX IF NOT EXISTS idx_automation_runs_scheduled ON automation_runs (automation_id, scheduled_for) WHERE scheduled_for IS NOT NULL;

CREATE TABLE IF NOT EXISTS thread_wakeups (
    id              TEXT PRIMARY KEY,
    workspace_id    TEXT NOT NULL,
    thread_id       TEXT NOT NULL REFERENCES threads(id) ON DELETE CASCADE,
    fire_at         TIMESTAMPTZ NOT NULL,
    message         TEXT NOT NULL DEFAULT '',
    -- source: timer | automation | outcome.
    source          TEXT NOT NULL DEFAULT 'timer',
    automation_id   TEXT REFERENCES automations(id) ON DELETE CASCADE,
    outcome_id      TEXT,
    metric          TEXT NOT NULL DEFAULT '',
    -- created_by: the person the wake runs as (the sender of the turn that set it).
    created_by_user_id   TEXT REFERENCES users(id) ON DELETE SET NULL,
    created_by_thread_id TEXT REFERENCES threads(id) ON DELETE SET NULL,
    -- status: pending | delivering | fired | cancelled | failed. A claimed row is delivering
    -- until its turn starts; rows a dead process left delivering go back to pending.
    status          TEXT NOT NULL DEFAULT 'pending',
    claimed_at      TIMESTAMPTZ,
    error           TEXT NOT NULL DEFAULT '',
    turn_id         TEXT,
    created_at      TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    fired_at        TIMESTAMPTZ,
    cancelled_at    TIMESTAMPTZ
);
CREATE INDEX IF NOT EXISTS idx_thread_wakeups_due ON thread_wakeups (fire_at) WHERE status = 'pending';
CREATE INDEX IF NOT EXISTS idx_thread_wakeups_thread ON thread_wakeups (thread_id, status, fire_at);

-- A thread an automation run started (new-thread mode, Test): hidden from the sidebar and the
-- Threads page by default, shown behind the Threads page's Automations filter and in the
-- automation's Events. A captain or a standing thread it reuses is not marked. automation_run is
-- the hidden marker and outlives the automation (deleting an automation must not turn its run
-- threads into ordinary ones); automation_id is a plain reference with no foreign key.
ALTER TABLE threads ADD COLUMN IF NOT EXISTS automation_run BOOLEAN NOT NULL DEFAULT FALSE;
ALTER TABLE threads ADD COLUMN IF NOT EXISTS automation_id TEXT;
CREATE INDEX IF NOT EXISTS idx_threads_automation ON threads (automation_id) WHERE automation_id IS NOT NULL;
