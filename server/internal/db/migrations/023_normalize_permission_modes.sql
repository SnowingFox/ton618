-- 023_normalize_permission_modes.sql:
-- Since 656d3fa every non-plan execution turn runs with bypassPermissions and the server
-- normalizes every incoming mode to bypassPermissions or plan. Rows written before that
-- still say default / acceptEdits / auto / '' until their next turn, so `galaxia threads show`
-- and the API reported a mode that would not be used. Normalize them once.
UPDATE threads
SET permission_mode = 'bypassPermissions'
WHERE permission_mode NOT IN ('bypassPermissions', 'plan');
