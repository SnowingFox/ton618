-- 029_connectors_captain_only.sql: chat-app connectors (Lark, GitHub) bind to captains only.
--
-- A connector routes a chat app into ONE captain (bot) thread. Plain threads, crew threads and
-- subagents cannot be connected. Older servers allowed a connector to point at a thread that was
-- later demoted, or (by hand) at a non-captain thread. This migration repairs those rows:
--
--   * bound to a crew thread whose captain is a captain in the same workspace, and (for Lark) that
--     captain has no Lark connector yet: move the connector (and its conversations) to the
--     captain;
--   * anything else: disable it with a last_error that says why, so the owner reconnects it from
--     a captain's Setup > Messaging.
--
-- Each repaired row is reported with RAISE NOTICE (visible in the server log at migration time).

DO $$
DECLARE
    r RECORD;
BEGIN
    FOR r IN
        SELECT c.id, c.kind, c.bot_id, t.code AS thread_code, cap.id AS captain_id, cap.code AS captain_code
        FROM connectors c
        JOIN threads t ON t.id = c.bot_id
        LEFT JOIN threads cap
            ON cap.id = t.captain_id
           AND cap.is_captain = TRUE
           AND cap.workspace_id = c.workspace_id
           AND (c.kind <> 'lark' OR NOT EXISTS (
               -- one Lark bot per captain: never give a captain a second Lark connector
               SELECT 1 FROM connectors o
               WHERE o.bot_id = cap.id AND o.kind = 'lark' AND o.id <> c.id
           ))
        WHERE t.is_captain = FALSE
    LOOP
        -- Re-check per row: an earlier iteration may already have moved a Lark connector there.
        IF r.captain_id IS NOT NULL AND r.kind = 'lark' AND EXISTS (
            SELECT 1 FROM connectors o WHERE o.bot_id = r.captain_id AND o.kind = 'lark' AND o.id <> r.id
        ) THEN
            r.captain_id := NULL;
        END IF;
        IF r.captain_id IS NOT NULL THEN
            UPDATE connectors SET bot_id = r.captain_id, updated_at = NOW() WHERE id = r.id;
            UPDATE external_conversations SET thread_id = r.captain_id, updated_at = NOW()
            WHERE connector_id = r.id;
            RAISE NOTICE 'connector % (%): moved from non-captain thread % to its captain %',
                r.id, r.kind, COALESCE(NULLIF(r.thread_code, ''), r.bot_id), COALESCE(NULLIF(r.captain_code, ''), r.captain_id);
        ELSE
            UPDATE connectors
            SET enabled = FALSE,
                status = 'disabled',
                last_error = 'Only captains can be connected to a chat app. This connector was bound to a thread that is not a captain; reconnect it from a captain''s Setup > Messaging.',
                updated_at = NOW()
            WHERE id = r.id;
            RAISE NOTICE 'connector % (%): disabled, bound to non-captain thread % with no unambiguous captain',
                r.id, r.kind, COALESCE(NULLIF(r.thread_code, ''), r.bot_id);
        END IF;
    END LOOP;
END $$;
