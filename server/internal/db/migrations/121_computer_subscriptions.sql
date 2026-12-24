-- Opt-in and model metadata only. OpenCode owns its credentials.
-- ChatGPT sign-in and preferences live entirely on the embedded computer.
CREATE TABLE IF NOT EXISTS computer_subscriptions (
    workspace_id TEXT NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    user_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    node_id TEXT NOT NULL REFERENCES nodes(id) ON DELETE CASCADE,
    provider TEXT NOT NULL CHECK (provider = 'grok'),
    models TEXT[] NOT NULL DEFAULT '{}',
    opencode_account_id TEXT NOT NULL DEFAULT '',
    PRIMARY KEY (workspace_id, user_id, node_id, provider)
);
