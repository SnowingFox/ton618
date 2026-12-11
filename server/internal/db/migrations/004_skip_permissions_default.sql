-- 004_skip_permissions_default.sql
-- Threads created before "Skip permissions" existed were stored with the old
-- implicit default ('default' = Ask) because the UI offered nothing else.
-- Move them to the new product default so reopening an old thread doesn't
-- silently flip the composer back to Ask.
UPDATE threads SET permission_mode = 'bypassPermissions' WHERE permission_mode = 'default';
