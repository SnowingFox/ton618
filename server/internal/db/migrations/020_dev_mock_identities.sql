-- 020_dev_mock_identities.sql: developer mock sign-in (GALAXIA_DEV_AUTH=1, `make dev-mock`).
-- Mock users, their sessions and the workspaces dev auth creates are flagged is_mock, live only
-- in the reserved @mock.galaxia.test domain, and never mix with real identities. The server
-- rejects every mock session and mock user's API key whenever dev auth is off, so a database
-- that once held mock data can never be signed into with it by a real deployment.

ALTER TABLE users ADD COLUMN IF NOT EXISTS is_mock BOOLEAN NOT NULL DEFAULT FALSE;
ALTER TABLE sessions ADD COLUMN IF NOT EXISTS is_mock BOOLEAN NOT NULL DEFAULT FALSE;
ALTER TABLE workspaces ADD COLUMN IF NOT EXISTS is_mock BOOLEAN NOT NULL DEFAULT FALSE;

-- Mock identity providers next to the real ones.
ALTER TABLE user_identities DROP CONSTRAINT IF EXISTS user_identities_provider_check;
ALTER TABLE user_identities ADD CONSTRAINT user_identities_provider_check
    CHECK (provider IN ('github', 'google', 'email', 'mock_github', 'mock_google', 'mock_email'));

-- A user is mock exactly when its email is in the reserved domain: real sign-in can never
-- create or rename a user into it, and mock users can never leave it.
ALTER TABLE users DROP CONSTRAINT IF EXISTS users_mock_domain_check;
ALTER TABLE users ADD CONSTRAINT users_mock_domain_check
    CHECK (is_mock = (lower(email) LIKE '%@mock.galaxia.test'));

-- Mock users never carry a GitHub account link (GitHub sign-in matches users by github_id).
ALTER TABLE users DROP CONSTRAINT IF EXISTS users_mock_no_github_check;
ALTER TABLE users ADD CONSTRAINT users_mock_no_github_check
    CHECK (NOT is_mock OR github_id IS NULL);

-- Mock users only have mock identities, and real users only real ones.
CREATE OR REPLACE FUNCTION galaxia_guard_mock_identity() RETURNS trigger AS $$
DECLARE
    user_is_mock BOOLEAN;
BEGIN
    SELECT is_mock INTO user_is_mock FROM users WHERE id = NEW.user_id;
    IF COALESCE(user_is_mock, FALSE) IS DISTINCT FROM (NEW.provider LIKE 'mock\_%') THEN
        RAISE EXCEPTION 'mock users and real identities never mix (user %, provider %)', NEW.user_id, NEW.provider
            USING ERRCODE = 'check_violation';
    END IF;
    RETURN NEW;
END;
$$ LANGUAGE plpgsql;

DROP TRIGGER IF EXISTS trg_user_identities_mock_guard ON user_identities;
CREATE TRIGGER trg_user_identities_mock_guard
    BEFORE INSERT OR UPDATE OF user_id, provider ON user_identities
    FOR EACH ROW EXECUTE FUNCTION galaxia_guard_mock_identity();

CREATE INDEX IF NOT EXISTS idx_users_mock ON users (id) WHERE is_mock;
CREATE INDEX IF NOT EXISTS idx_workspaces_mock ON workspaces (id) WHERE is_mock;
