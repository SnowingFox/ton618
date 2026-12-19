-- 037_lark_names_from_lark.sql (TON-90): a direct message is named after the person in Lark, not
-- after the galaxia account they linked. Before bots could read contacts, the linked account's
-- name (for example "Local Owner") was cached as the conversation's display name and its latest
-- sender. Forget those copies so the Integrations view shows the Lark name as soon as the bot
-- may read it; until then the row reads "Feishu user" / "Lark user" with the linked account as
-- a hint. Avatars cached from the same account are cleared too. Group chats are untouched.

UPDATE external_conversations ec
SET display_name = '',
    avatar_url = CASE WHEN ec.avatar_url <> '' AND ec.avatar_url = COALESCE(u.avatar_url, '') THEN '' ELSE ec.avatar_url END
FROM connector_identities ci
JOIN users u ON u.id = ci.user_id
WHERE ci.connector_id = ec.connector_id
  AND ci.external_id = ec.meta->>'senderOpenId'
  AND COALESCE(ec.meta->>'chatType', '') = 'p2p'
  AND ec.display_name <> ''
  AND ec.display_name = u.name;

UPDATE external_conversations ec
SET meta = jsonb_set(ec.meta, '{sender}', to_jsonb(ec.meta->>'senderOpenId'))
FROM connector_identities ci
JOIN users u ON u.id = ci.user_id
WHERE ci.connector_id = ec.connector_id
  AND ci.external_id = ec.meta->>'senderOpenId'
  AND COALESCE(ec.meta->>'chatType', '') = 'p2p'
  AND u.name <> ''
  AND ec.meta->>'sender' LIKE u.name || ' (%';

UPDATE external_conversation_messages m
SET sender_name = ''
FROM external_conversations ec, connector_identities ci, users u
WHERE m.conversation_id = ec.id
  AND m.direction = 'in'
  AND ci.connector_id = ec.connector_id
  AND ci.external_id = m.sender_id
  AND u.id = ci.user_id
  AND u.name <> ''
  AND m.sender_name = u.name;
