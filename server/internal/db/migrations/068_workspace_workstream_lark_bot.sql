-- 068_workspace_workstream_lark_bot.sql (TON-242):
-- Migrate Workstreams Lark integration from per-workstream connectors (TON-229) to ONE
-- workspace-level Lark bot shared by all Workstreams in that workspace, with 1:1 per-workstream
-- group bindings in chat_bindings (UNIQUE(thread_id) and UNIQUE(connector_id, external_chat_id)).
--
-- Personal captains keep scope = 'bot' with a non-null bot_id.
-- A workspace's Workstreams Lark bot uses scope = 'workstreams' with bot_id IS NULL (at most one
-- per workspace via partial unique index).

ALTER TABLE connectors
    ADD COLUMN IF NOT EXISTS scope TEXT NOT NULL DEFAULT 'bot'
        CHECK (scope IN ('bot', 'workstreams'));

ALTER TABLE connectors
    ALTER COLUMN bot_id DROP NOT NULL;

ALTER TABLE connectors
    DROP CONSTRAINT IF EXISTS connectors_scope_bot_check;

ALTER TABLE connectors
    ADD CONSTRAINT connectors_scope_bot_check
        CHECK (
            (scope = 'bot' AND bot_id IS NOT NULL)
            OR (scope = 'workstreams' AND bot_id IS NULL AND kind = 'lark')
        );

CREATE UNIQUE INDEX IF NOT EXISTS idx_connectors_workspace_workstreams_lark
    ON connectors (workspace_id, kind)
    WHERE scope = 'workstreams';

-- Migrate any existing TON-229 per-workstream Lark connectors cleanly.
DO $$
DECLARE
    ws RECORD;
    winner RECORD;
    extra RECORD;
BEGIN
    -- 1. Ensure any legacy config.boundGroupId on workstream Lark connectors has a chat_bindings row.
    INSERT INTO chat_bindings (id, workspace_id, thread_id, connector_id, provider, external_chat_id, external_chat_name, created_at, updated_at)
    SELECT
        'mig-' || c.id,
        c.workspace_id,
        c.bot_id,
        c.id,
        c.kind,
        BTRIM(c.config->>'boundGroupId'),
        COALESCE(BTRIM(c.config->>'boundGroupName'), ''),
        NOW(),
        NOW()
    FROM connectors c
    JOIN threads t ON t.id = c.bot_id
    WHERE c.kind = 'lark'
      AND c.scope = 'bot'
      AND t.is_captain = TRUE
      AND t.captain_kind = 'workstream'
      AND COALESCE(BTRIM(c.config->>'boundGroupId'), '') <> ''
    ON CONFLICT DO NOTHING;

    -- 2. For each workspace that has legacy per-workstream Lark connectors and no workspace-scoped bot yet:
    FOR ws IN
        SELECT DISTINCT c.workspace_id
        FROM connectors c
        JOIN threads t ON t.id = c.bot_id
        WHERE c.kind = 'lark'
          AND c.scope = 'bot'
          AND t.is_captain = TRUE
          AND t.captain_kind = 'workstream'
          AND NOT EXISTS (
              SELECT 1 FROM connectors w
              WHERE w.workspace_id = c.workspace_id
                AND w.kind = 'lark'
                AND w.scope = 'workstreams'
          )
    LOOP
        SELECT c.id, COALESCE(c.config->>'appId', '') AS app_id
        INTO winner
        FROM connectors c
        JOIN threads t ON t.id = c.bot_id
        WHERE c.workspace_id = ws.workspace_id
          AND c.kind = 'lark'
          AND c.scope = 'bot'
          AND t.is_captain = TRUE
          AND t.captain_kind = 'workstream'
        ORDER BY c.enabled DESC, (c.status = 'running') DESC, c.created_at ASC, c.id ASC
        LIMIT 1;

        IF winner.id IS NULL THEN
            CONTINUE;
        END IF;

        -- Promote the winner to the workspace Workstreams Lark bot.
        UPDATE connectors
        SET scope = 'workstreams',
            bot_id = NULL,
            config = config - 'boundGroupId' - 'boundGroupName',
            updated_at = NOW()
        WHERE id = winner.id;

        -- Handle any additional legacy per-workstream Lark connectors in the same workspace.
        FOR extra IN
            SELECT c.id, COALESCE(c.config->>'appId', '') AS app_id
            FROM connectors c
            JOIN threads t ON t.id = c.bot_id
            WHERE c.workspace_id = ws.workspace_id
              AND c.kind = 'lark'
              AND c.scope = 'bot'
              AND c.id <> winner.id
              AND t.is_captain = TRUE
              AND t.captain_kind = 'workstream'
        LOOP
            IF winner.app_id <> '' AND extra.app_id = winner.app_id THEN
                -- Same Lark app: preserve linked accounts and non-colliding bindings before removing duplicate.
                UPDATE connector_identities ci
                SET connector_id = winner.id
                WHERE ci.connector_id = extra.id
                  AND NOT EXISTS (
                      SELECT 1 FROM connector_identities o
                      WHERE o.connector_id = winner.id
                        AND o.external_id = ci.external_id
                  );
                UPDATE chat_bindings cb
                SET connector_id = winner.id, updated_at = NOW()
                WHERE cb.connector_id = extra.id
                  AND NOT EXISTS (
                      SELECT 1 FROM chat_bindings o
                      WHERE o.connector_id = winner.id
                        AND o.external_chat_id = cb.external_chat_id
                  );
                DELETE FROM connectors WHERE id = extra.id;
            ELSE
                -- Different Lark app: drop its old binding and disable it with an explanation.
                DELETE FROM chat_bindings WHERE connector_id = extra.id;
                UPDATE connectors
                SET enabled = FALSE,
                    status = 'disabled',
                    config = config - 'boundGroupId' - 'boundGroupName',
                    last_error = 'Replaced by the workspace Lark bot for Workstreams. Add the workspace bot to this group and rebind it from the workstream menu.',
                    updated_at = NOW()
                WHERE id = extra.id;
            END IF;
        END LOOP;
    END LOOP;
END $$;
