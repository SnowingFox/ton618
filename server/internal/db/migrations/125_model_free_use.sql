-- 125_model_free_use.sql (TON-490): the free monthly allowance for Official models, per person over all their
-- workspaces, and what the whole service gives away in a month. Months are calendar months in UTC. New tables only;
-- older binaries never read them.
CREATE TABLE IF NOT EXISTS model_free_use (
    user_id      TEXT NOT NULL,
    month        DATE NOT NULL,
    -- The same for accounts that are easily recognised as one person: a hash, never an address.
    person       TEXT NOT NULL DEFAULT '',
    micros       BIGINT NOT NULL DEFAULT 0 CHECK (micros >= 0),
    -- Calls begun in the minute that starts at minute.
    minute       TIMESTAMPTZ,
    minute_calls INTEGER NOT NULL DEFAULT 0,
    PRIMARY KEY (user_id, month)
);
CREATE INDEX IF NOT EXISTS idx_model_free_use_person ON model_free_use (month, person);

-- One row a month. Its lock orders every change of the allowance and of the cap.
CREATE TABLE IF NOT EXISTS model_free_months (
    month  DATE PRIMARY KEY,
    micros BIGINT NOT NULL DEFAULT 0 CHECK (micros >= 0)
);

-- The free part of a call that runs. No reference to the workspace: one that is deleted during a call must not give the
-- service its money back. A hold that nobody ends (a crash) counts for the service from expires_at on, with the part that
-- credits would have paid, because the call may have cost us that much. The person gets theirs back.
CREATE TABLE IF NOT EXISTS model_free_holds (
    id         TEXT PRIMARY KEY,          -- the gateway request id
    user_id    TEXT NOT NULL,
    person     TEXT NOT NULL DEFAULT '',
    month      DATE NOT NULL,
    micros     BIGINT NOT NULL CHECK (micros >= 0),
    credits    BIGINT NOT NULL DEFAULT 0 CHECK (credits >= 0), -- what credits hold for the same call
    expires_at TIMESTAMPTZ NOT NULL,      -- from then on it no longer counts as a call that runs
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
CREATE INDEX IF NOT EXISTS idx_model_free_holds_month ON model_free_holds (month);
