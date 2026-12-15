-- 045_cli_subscriptions_explicit_connect.sql (TON-144): CLI subscriptions need an explicit Connect.
--
-- Until now a Claude Code / Codex / OpenCode login found on a device was used automatically, for
-- everyone who could run turns there. From now on only Magpie is automatic; a CLI subscription
-- runs for a user only after that user clicks Connect (an enabled, personal, discovered
-- provider_configs row 'discovered:<workspace>:<user>:<provider>'), or signs in on the web.
--
-- So nobody loses what they actually use: every (workspace, user) that already ran a turn on a
-- CLI subscription route (subscription:claude / subscription:codex, a bare claude / codex /
-- opencode route, or the empty route of a claude-code / codex turn, which ran on the CLI login)
-- gets that Connect recorded now. Everyone else sees the login as "Found on <device> · Connect".
-- The old opt-out rows for CLI subscriptions (enabled = false) mean nothing any more: dropped.

DELETE FROM provider_configs
WHERE discovered
  AND NOT enabled
  AND kind IN ('claude', 'codex', 'opencode');

WITH used AS (
    SELECT DISTINCT
        th.workspace_id,
        COALESCE(NULLIF(t.user_id, ''), NULLIF(th.created_by_user_id, '')) AS user_id,
        CASE
            WHEN t.route_id IN ('subscription:claude', 'claude') THEN 'claude'
            WHEN t.route_id IN ('subscription:codex', 'codex') THEN 'codex'
            WHEN t.route_id = 'opencode' THEN 'opencode'
            WHEN t.route_id = '' AND t.harness = 'claude-code' THEN 'claude'
            WHEN t.route_id = '' AND t.harness = 'codex' THEN 'codex'
        END AS kind
    FROM turns t
    JOIN threads th ON th.id = t.thread_id
    WHERE t.route_id IN ('subscription:claude', 'subscription:codex', 'claude', 'codex', 'opencode')
       OR (t.route_id = '' AND t.harness IN ('claude-code', 'codex'))
)
INSERT INTO provider_configs (
    id, workspace_id, owner_user_id, scope, name, kind, route_kind, enabled, discovered,
    created_at, updated_at
)
SELECT
    'discovered:' || u.workspace_id || ':' || u.user_id || ':' || u.kind,
    u.workspace_id,
    u.user_id,
    'personal',
    CASE u.kind WHEN 'claude' THEN 'Claude Code' WHEN 'codex' THEN 'OpenAI Codex' ELSE 'OpenCode' END,
    u.kind,
    CASE u.kind WHEN 'opencode' THEN 'builtin' ELSE 'subscription' END,
    TRUE,
    TRUE,
    NOW(),
    NOW()
FROM used u
JOIN workspaces w ON w.id = u.workspace_id
JOIN users usr ON usr.id = u.user_id
WHERE u.kind IS NOT NULL AND u.user_id IS NOT NULL
ON CONFLICT (id) DO UPDATE SET enabled = TRUE, discovered = TRUE, updated_at = NOW();
