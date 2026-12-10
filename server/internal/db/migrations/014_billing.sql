-- 014_billing.sql: plans, per-workspace subscription, append-only ledger in integer
-- micro-dollars (1 USD = 1_000_000), and metering cursors. Prices align with Capy (2026-12).

CREATE TABLE IF NOT EXISTS billing_plans (
    id                       TEXT PRIMARY KEY,  -- free|lite|pro|max|enterprise
    name                     TEXT NOT NULL,
    monthly_price_micros     BIGINT NOT NULL DEFAULT 0,
    included_machine_minutes BIGINT NOT NULL DEFAULT 0,
    included_model_micros    BIGINT NOT NULL DEFAULT 0,
    memory_cap_gb            INTEGER NOT NULL DEFAULT 0,
    max_size                 TEXT NOT NULL DEFAULT '',  -- largest machine size allowed
    api_rpm                  INTEGER NOT NULL DEFAULT 60,
    sort_order               INTEGER NOT NULL DEFAULT 0
);

INSERT INTO billing_plans (id, name, monthly_price_micros, included_machine_minutes, included_model_micros, memory_cap_gb, max_size, api_rpm, sort_order) VALUES
    ('free',       'Free',          0,         0,      0,          0,    '',      30,   0),
    ('lite',       'Lite',   20000000,     30000,  20000000,     128, 'large',   60,   1),
    ('pro',        'Pro',   100000000,    150000, 100000000,     512, 'ultra',  300,   2),
    ('max',        'Max',   200000000,    300000, 200000000,    1024, 'hyper',  600,   3),
    ('enterprise', 'Enterprise',    0,         0,          0,   1024, 'bigguy', 1200,  4)
ON CONFLICT (id) DO NOTHING;

CREATE TABLE IF NOT EXISTS billing_accounts (
    workspace_id         TEXT PRIMARY KEY REFERENCES workspaces(id) ON DELETE CASCADE,
    plan_id              TEXT NOT NULL DEFAULT 'free' REFERENCES billing_plans(id),
    period_start         TIMESTAMPTZ NOT NULL DEFAULT date_trunc('month', NOW()),
    period_end           TIMESTAMPTZ NOT NULL DEFAULT (date_trunc('month', NOW()) + INTERVAL '1 month'),
    machine_minutes_used BIGINT NOT NULL DEFAULT 0,   -- this period, from included allowance
    model_micros_used    BIGINT NOT NULL DEFAULT 0,   -- this period, from included model credits
    balance_micros       BIGINT NOT NULL DEFAULT 0,   -- purchased/topped-up cash balance
    out_of_credits_policy TEXT NOT NULL DEFAULT 'block', -- block|allow_overdraft
    updated_at           TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE TABLE IF NOT EXISTS billing_ledger (
    id               BIGSERIAL PRIMARY KEY,
    workspace_id     TEXT NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    entry_type       TEXT NOT NULL,   -- machine_time|model_usage|topup|plan_change|plan_grant|adjustment|period_reset
    source           TEXT NOT NULL DEFAULT '', -- included_minutes|included_model|balance|external
    amount_micros    BIGINT NOT NULL DEFAULT 0,  -- signed; debits negative
    machine_minutes  BIGINT NOT NULL DEFAULT 0,  -- for machine_time (machine-minutes, not wall minutes)
    quantity         JSONB NOT NULL DEFAULT '{}'::jsonb, -- tokens, size, awake seconds, ...
    machine_id       TEXT NOT NULL DEFAULT '',
    thread_id        TEXT NOT NULL DEFAULT '',
    turn_id          TEXT NOT NULL DEFAULT '',
    user_id          TEXT NOT NULL DEFAULT '',
    api_key_id       TEXT NOT NULL DEFAULT '',
    model_key        TEXT NOT NULL DEFAULT '',
    description      TEXT NOT NULL DEFAULT '',
    idempotency_key  TEXT NOT NULL UNIQUE,
    created_at       TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
CREATE INDEX IF NOT EXISTS idx_billing_ledger_ws_time ON billing_ledger(workspace_id, created_at DESC);
CREATE INDEX IF NOT EXISTS idx_billing_ledger_machine ON billing_ledger(machine_id) WHERE machine_id <> '';

-- Per-machine metering cursor: awake seconds already billed in the current awake window.
CREATE TABLE IF NOT EXISTS billing_meter_cursors (
    machine_id     TEXT PRIMARY KEY REFERENCES machines(id) ON DELETE CASCADE,
    billed_until   TIMESTAMPTZ NOT NULL,
    updated_at     TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

INSERT INTO billing_accounts (workspace_id) SELECT id FROM workspaces ON CONFLICT DO NOTHING;
