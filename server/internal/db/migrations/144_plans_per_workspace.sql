-- +migrate no-transaction
-- 144_plans_per_workspace.sql (TON-621): the plans of a workspace, spending caps, and the end of overdraft.
--
-- An older server that still drains keeps working: no column goes away. billing_accounts.out_of_credits_policy
-- and workspaces.credits_fallback stay and nothing reads them any more.
--
-- One statement at a time, as in 133: a turn that starts locks threads and then turns, and in one transaction this would lock
-- turns first. Every statement can run again.

ALTER TABLE billing_plans ADD COLUMN IF NOT EXISTS max_vcpu INTEGER NOT NULL DEFAULT 0;       -- largest sandbox, 0 = any
ALTER TABLE billing_plans ADD COLUMN IF NOT EXISTS max_memory_gb INTEGER NOT NULL DEFAULT 0;
ALTER TABLE billing_plans ADD COLUMN IF NOT EXISTS drive_gb INTEGER NOT NULL DEFAULT 0;       -- included storage, 0 = no limit
ALTER TABLE billing_plans ADD COLUMN IF NOT EXISTS snapshot_gb INTEGER NOT NULL DEFAULT 0;

UPDATE billing_plans p SET monthly_price_micros = v.price, included_machine_minutes = v.minutes, included_model_micros = v.credits,
    memory_cap_gb = v.memory, max_size = v.size, max_vcpu = v.vcpu, max_memory_gb = v.largest, drive_gb = v.drive, snapshot_gb = v.snapshots
FROM (VALUES
    ('free', 0, 0, 0, 8, 'medium', 2, 8, 2, 0),
    ('lite', 20000000, 12000, 10000000, 16, 'large', 4, 16, 10, 5),
    ('pro', 100000000, 60000, 50000000, 64, 'ultra', 8, 32, 50, 20),
    ('max', 200000000, 120000, 100000000, 128, 'ultra', 8, 64, 200, 50)
) AS v(id, price, minutes, credits, memory, size, vcpu, largest, drive, snapshots)
WHERE p.id = v.id;

UPDATE billing_accounts SET out_of_credits_policy = 'block' WHERE out_of_credits_policy <> 'block';

-- What a workspace may spend in a calendar month (UTC). No row or NULL: no cap.
CREATE TABLE IF NOT EXISTS billing_caps (
    workspace_id          TEXT PRIMARY KEY REFERENCES workspaces(id) ON DELETE CASCADE,
    organization_micros   BIGINT CHECK (organization_micros >= 0),
    member_default_micros BIGINT CHECK (member_default_micros >= 0),
    updated_at            TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

-- A person's own cap instead of the default. NULL: none for them.
CREATE TABLE IF NOT EXISTS billing_member_caps (
    workspace_id TEXT NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    user_id      TEXT NOT NULL,
    cap_micros   BIGINT CHECK (cap_micros >= 0),
    updated_at   TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    PRIMARY KEY (workspace_id, user_id)
);

-- Credits and balance spent, written in the transaction that books them. user_id '' is work that is nobody's.
CREATE TABLE IF NOT EXISTS billing_member_spend (
    workspace_id TEXT NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    month        DATE NOT NULL,
    user_id      TEXT NOT NULL DEFAULT '',
    micros       BIGINT NOT NULL DEFAULT 0,
    PRIMARY KEY (workspace_id, month, user_id)
);

CREATE TABLE IF NOT EXISTS enterprise_requests (
    id           TEXT PRIMARY KEY,
    workspace_id TEXT NOT NULL,
    user_id      TEXT NOT NULL,
    company      TEXT NOT NULL,
    size         TEXT NOT NULL,
    message      TEXT NOT NULL,
    created_at   TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
CREATE INDEX IF NOT EXISTS idx_enterprise_requests_user ON enterprise_requests (user_id, created_at DESC);

-- A turn that began while there were credits for it may finish below zero, down to the floor. Its calls say so in their hold.
ALTER TABLE turns ADD COLUMN IF NOT EXISTS on_credits BOOLEAN NOT NULL DEFAULT FALSE;
ALTER TABLE billing_model_holds ADD COLUMN IF NOT EXISTS to_floor BOOLEAN NOT NULL DEFAULT FALSE;

-- Threads that wait for a sandbox, first come first served (TON-424 kept them in memory only). A server that starts reads the
-- line from here, so a restart takes nobody's place.
CREATE TABLE IF NOT EXISTS cloud_place_queue (
    seq           BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    thread_id     TEXT NOT NULL UNIQUE REFERENCES threads(id) ON DELETE CASCADE,
    turn_id       TEXT NOT NULL,
    workspace_id  TEXT NOT NULL,
    owner_user_id TEXT NOT NULL DEFAULT '',
    scope         TEXT NOT NULL,                       -- what is full: person | workspace | plan | service | credits
    unit          TEXT NOT NULL DEFAULT '',
    service_id    TEXT NOT NULL DEFAULT '',
    created_at    TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

-- '' = a service of ton618. Else only this workspace runs there, with the service's own limit and at nobody's charge.
ALTER TABLE cloud_services ADD COLUMN IF NOT EXISTS workspace_id TEXT NOT NULL DEFAULT '';
