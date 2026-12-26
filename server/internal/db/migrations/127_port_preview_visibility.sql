-- 127_port_preview_visibility.sql (TON-511): a port preview is for the people who can open its thread.
--
-- "link" is a person's choice from now on, made per preview, so the open ones start from "workspace" too. File previews
-- keep what they have.

UPDATE sandbox_previews
SET visibility = 'workspace', updated_at = NOW()
WHERE kind = 'port' AND visibility = 'link' AND revoked_at IS NULL;
