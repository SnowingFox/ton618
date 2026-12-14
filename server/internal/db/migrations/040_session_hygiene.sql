-- 040_session_hygiene.sql (TON-118): list and revoke your sessions, revoke them on member
-- removal, rotate browser sessions on a workspace switch or role change.
--
-- rotated_from: the session a rotated session replaced. A rotated session keeps its
--   predecessor's created_at and sid, so the absolute lifetime cap (auth.SessionMaxLifetime)
--   still counts from the first sign-in and open tabs keep a valid CSRF token.
-- superseded_at: set on the old row when it is rotated. The old token keeps working for a short
--   grace period (in-flight requests, other tabs) and is never renewed.
-- rotate_pending: the user's role changed; the next request of each browser session gets a new
--   session cookie.
-- delivered: false on a session created by a rotation until its token is first used. While no
--   successor of a superseded session was delivered, the browser lost the new cookie and the old
--   token may rotate again.
ALTER TABLE sessions ADD COLUMN IF NOT EXISTS rotated_from TEXT NOT NULL DEFAULT '';
ALTER TABLE sessions ADD COLUMN IF NOT EXISTS superseded_at TIMESTAMPTZ;
ALTER TABLE sessions ADD COLUMN IF NOT EXISTS rotate_pending BOOLEAN NOT NULL DEFAULT FALSE;
ALTER TABLE sessions ADD COLUMN IF NOT EXISTS delivered BOOLEAN NOT NULL DEFAULT TRUE;

-- Sessions list, sign out everywhere and member removal look sessions up by user.
CREATE INDEX IF NOT EXISTS idx_sessions_user_live ON sessions(user_id, last_seen_at DESC) WHERE revoked_at IS NULL;
