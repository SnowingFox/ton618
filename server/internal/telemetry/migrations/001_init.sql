-- 001_init.sql: telemetry database (separate from user data). Append-mostly tables, all keyed
-- by time for the admin queries and the daily retention job (internal/telemetry/store.go).

-- Platform events (CloudEvents-ish). workspace_id '' = platform-level (server.started, ...).
CREATE TABLE IF NOT EXISTS events (
    id           TEXT PRIMARY KEY,
    type         TEXT NOT NULL,
    source       TEXT NOT NULL DEFAULT '',
    time         TIMESTAMPTZ NOT NULL,
    workspace_id TEXT NOT NULL DEFAULT '',
    machine_id   TEXT NOT NULL DEFAULT '',
    instance_id  TEXT NOT NULL DEFAULT '',
    thread_id    TEXT NOT NULL DEFAULT '',
    turn_id      TEXT NOT NULL DEFAULT '',
    trace_id     TEXT NOT NULL DEFAULT '',
    severity     TEXT NOT NULL DEFAULT 'info', -- info|warn|error
    data         JSONB NOT NULL DEFAULT '{}'::jsonb
);
CREATE INDEX IF NOT EXISTS idx_events_time ON events (time DESC, id DESC);
CREATE INDEX IF NOT EXISTS idx_events_ws_time ON events (workspace_id, time DESC, id DESC);
CREATE INDEX IF NOT EXISTS idx_events_type_time ON events (type, time DESC);
CREATE INDEX IF NOT EXISTS idx_events_machine_time ON events (machine_id, time DESC) WHERE machine_id <> '';
CREATE INDEX IF NOT EXISTS idx_events_thread_time ON events (thread_id, time DESC) WHERE thread_id <> '';
CREATE INDEX IF NOT EXISTS idx_events_turn ON events (turn_id) WHERE turn_id <> '';
CREATE INDEX IF NOT EXISTS idx_events_trace ON events (trace_id) WHERE trace_id <> '';
CREATE INDEX IF NOT EXISTS idx_events_errors ON events (time DESC) WHERE severity = 'error';

-- Finished trace spans (OTel-shaped; W3C ids as lowercase hex).
CREATE TABLE IF NOT EXISTS spans (
    trace_id       TEXT NOT NULL,
    span_id        TEXT NOT NULL,
    parent_span_id TEXT NOT NULL DEFAULT '',
    name           TEXT NOT NULL,
    kind           TEXT NOT NULL DEFAULT '',
    start_time     TIMESTAMPTZ NOT NULL,
    end_time       TIMESTAMPTZ NOT NULL,
    duration_ms    DOUBLE PRECISION GENERATED ALWAYS AS (EXTRACT(EPOCH FROM (end_time - start_time)) * 1000) STORED,
    status         TEXT NOT NULL DEFAULT 'ok', -- ok|error
    status_message TEXT NOT NULL DEFAULT '',
    workspace_id   TEXT NOT NULL DEFAULT '',
    thread_id      TEXT NOT NULL DEFAULT '',
    turn_id        TEXT NOT NULL DEFAULT '',
    machine_id     TEXT NOT NULL DEFAULT '',
    attrs          JSONB NOT NULL DEFAULT '{}'::jsonb,
    PRIMARY KEY (trace_id, span_id)
);
CREATE INDEX IF NOT EXISTS idx_spans_trace_start ON spans (trace_id, start_time);
CREATE INDEX IF NOT EXISTS idx_spans_start ON spans (start_time);
CREATE INDEX IF NOT EXISTS idx_spans_name_start ON spans (name, start_time DESC);
CREATE INDEX IF NOT EXISTS idx_spans_turn ON spans (turn_id) WHERE turn_id <> '';
CREATE INDEX IF NOT EXISTS idx_spans_machine_start ON spans (machine_id, start_time DESC) WHERE machine_id <> '';

-- Machine resource samples (daemon node.metrics frames, cgroup v2). Counters are cumulative.
CREATE TABLE IF NOT EXISTS machine_metrics (
    time        TIMESTAMPTZ NOT NULL,
    machine_id  TEXT NOT NULL,
    node_id     TEXT NOT NULL DEFAULT '',
    cpu_percent DOUBLE PRECISION NOT NULL DEFAULT 0,
    mem_used    BIGINT NOT NULL DEFAULT 0,
    mem_limit   BIGINT NOT NULL DEFAULT 0,
    disk_used   BIGINT NOT NULL DEFAULT 0,
    disk_total  BIGINT NOT NULL DEFAULT 0,
    processes   INTEGER NOT NULL DEFAULT 0,
    oom_kills   BIGINT NOT NULL DEFAULT 0,
    net_rx      BIGINT NOT NULL DEFAULT 0,
    net_tx      BIGINT NOT NULL DEFAULT 0
);
CREATE INDEX IF NOT EXISTS idx_machine_metrics_machine_time ON machine_metrics (machine_id, time DESC);
CREATE INDEX IF NOT EXISTS idx_machine_metrics_time ON machine_metrics (time);

-- Model gateway calls.
CREATE TABLE IF NOT EXISTS gateway_requests (
    id                 TEXT PRIMARY KEY,
    time               TIMESTAMPTZ NOT NULL,
    workspace_id       TEXT NOT NULL DEFAULT '',
    principal_kind     TEXT NOT NULL DEFAULT '',
    api_key_id         TEXT NOT NULL DEFAULT '',
    thread_id          TEXT NOT NULL DEFAULT '',
    turn_id            TEXT NOT NULL DEFAULT '',
    route              TEXT NOT NULL DEFAULT '',
    endpoint           TEXT NOT NULL DEFAULT '',
    model              TEXT NOT NULL DEFAULT '',
    status             INTEGER NOT NULL DEFAULT 0,
    stream             BOOLEAN NOT NULL DEFAULT FALSE,
    latency_ms         BIGINT NOT NULL DEFAULT 0,
    ttfb_ms            BIGINT NOT NULL DEFAULT 0,
    input_tokens       BIGINT NOT NULL DEFAULT 0,
    output_tokens      BIGINT NOT NULL DEFAULT 0,
    cache_read_tokens  BIGINT NOT NULL DEFAULT 0,
    cache_write_tokens BIGINT NOT NULL DEFAULT 0,
    cost_micros        BIGINT NOT NULL DEFAULT 0,
    error              TEXT NOT NULL DEFAULT ''
);
CREATE INDEX IF NOT EXISTS idx_gateway_requests_ws_time ON gateway_requests (workspace_id, time DESC, id DESC);
CREATE INDEX IF NOT EXISTS idx_gateway_requests_time ON gateway_requests (time);
CREATE INDEX IF NOT EXISTS idx_gateway_requests_api_key ON gateway_requests (api_key_id, time DESC) WHERE api_key_id <> '';
CREATE INDEX IF NOT EXISTS idx_gateway_requests_turn ON gateway_requests (turn_id) WHERE turn_id <> '';

-- Security-relevant actions.
CREATE TABLE IF NOT EXISTS audit_log (
    id           BIGSERIAL PRIMARY KEY,
    time         TIMESTAMPTZ NOT NULL,
    workspace_id TEXT NOT NULL DEFAULT '',
    actor_kind   TEXT NOT NULL DEFAULT '',
    actor_id     TEXT NOT NULL DEFAULT '',
    action       TEXT NOT NULL,
    resource     TEXT NOT NULL DEFAULT '',
    outcome      TEXT NOT NULL DEFAULT 'allowed', -- allowed|denied|error
    detail       JSONB NOT NULL DEFAULT '{}'::jsonb
);
CREATE INDEX IF NOT EXISTS idx_audit_log_ws_id ON audit_log (workspace_id, id DESC);
CREATE INDEX IF NOT EXISTS idx_audit_log_action ON audit_log (action, id DESC);
CREATE INDEX IF NOT EXISTS idx_audit_log_time ON audit_log (time);

-- Executions (one row per turn), upserted by the turn tracer.
CREATE TABLE IF NOT EXISTS runs (
    turn_id       TEXT PRIMARY KEY,
    thread_id     TEXT NOT NULL DEFAULT '',
    thread_title  TEXT NOT NULL DEFAULT '',
    machine_id    TEXT NOT NULL DEFAULT '',
    target_kind   TEXT NOT NULL DEFAULT '',
    harness       TEXT NOT NULL DEFAULT '',
    model         TEXT NOT NULL DEFAULT '',
    status        TEXT NOT NULL DEFAULT 'running', -- running|completed|failed|cancelled
    started_at    TIMESTAMPTZ NOT NULL,
    completed_at  TIMESTAMPTZ,
    duration_ms   BIGINT,
    wake_ms       BIGINT,   -- time the turn waited on machine.ensure_ready
    startup_ms    BIGINT,   -- turn start → harness started (overview coldStartMs)
    cost_micros   BIGINT,
    trace_id      TEXT NOT NULL DEFAULT '',
    error_code    TEXT NOT NULL DEFAULT '',
    error_message TEXT NOT NULL DEFAULT '',
    workspace_id  TEXT NOT NULL DEFAULT ''
);
CREATE INDEX IF NOT EXISTS idx_runs_ws_started ON runs (workspace_id, started_at DESC, turn_id DESC);
CREATE INDEX IF NOT EXISTS idx_runs_started ON runs (started_at);
CREATE INDEX IF NOT EXISTS idx_runs_status_started ON runs (status, started_at DESC);
CREATE INDEX IF NOT EXISTS idx_runs_machine_started ON runs (machine_id, started_at DESC) WHERE machine_id <> '';
CREATE INDEX IF NOT EXISTS idx_runs_thread ON runs (thread_id);
