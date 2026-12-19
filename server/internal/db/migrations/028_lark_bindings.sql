-- 028_lark_bindings.sql: who is talking to a Lark bot, and whether a bot has heard anything yet.
--
-- connector_identities links a sender id of an external chat app (a Lark open_id, which is
-- specific to the app that saw it) to a galaxia user. A connector only hands a message to its
-- bot when the sender is linked and that user is still a member of the connector's workspace.
--
-- connector_bind_tokens are one-time links sent to an unlinked sender. Only the SHA-256 of the
-- token is stored; the raw token lives in the link alone. A link expires and works once.
--
-- connectors.first_message_at is set the first time a message from a person reaches the
-- connector, so the UI can tell "waiting for first message" apart from "connected".

CREATE TABLE IF NOT EXISTS connector_identities (
    id              TEXT PRIMARY KEY,
    connector_id    TEXT NOT NULL REFERENCES connectors(id) ON DELETE CASCADE,
    external_id     TEXT NOT NULL,
    external_name   TEXT NOT NULL DEFAULT '',
    user_id         TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    created_at      TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at      TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    UNIQUE (connector_id, external_id)
);
CREATE INDEX IF NOT EXISTS idx_connector_identities_user ON connector_identities(user_id);

CREATE TABLE IF NOT EXISTS connector_bind_tokens (
    token_hash      TEXT PRIMARY KEY,
    connector_id    TEXT NOT NULL REFERENCES connectors(id) ON DELETE CASCADE,
    external_id     TEXT NOT NULL,
    external_name   TEXT NOT NULL DEFAULT '',
    -- The message that triggered the link, delivered once the sender is linked.
    pending         JSONB NOT NULL DEFAULT '{}'::jsonb,
    expires_at      TIMESTAMPTZ NOT NULL,
    consumed_at     TIMESTAMPTZ,
    consumed_by     TEXT NOT NULL DEFAULT '',
    created_at      TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
CREATE INDEX IF NOT EXISTS idx_connector_bind_tokens_sender ON connector_bind_tokens(connector_id, external_id, created_at DESC);

ALTER TABLE connectors ADD COLUMN IF NOT EXISTS first_message_at TIMESTAMPTZ;

-- Connectors that already delivered messages count as having heard their first one.
UPDATE connectors c SET first_message_at = sub.first_at
FROM (
    SELECT connector_id, MIN(created_at) AS first_at FROM external_conversations GROUP BY connector_id
) sub
WHERE sub.connector_id = c.id AND c.first_message_at IS NULL;
