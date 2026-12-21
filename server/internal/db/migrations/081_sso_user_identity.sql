-- 081_sso_user_identity.sql: allow generic OIDC / OAuth2 SSO identities in user_identities
-- with mandatory provider-instance namespacing (issuer + client_id) so switching SSO providers
-- can never collide subject ("sub") identifiers onto an existing user account.
-- Metadata-only expand transaction: commits immediately to release AccessExclusiveLock before
-- 082_sso_user_identity_indexes.sql validates both constraints under ShareUpdateExclusiveLock
-- and builds the concurrent composite unique index (M-7). Existing UNIQUE (provider, provider_user_id)
-- stays intact for draining older server generations.

ALTER TABLE user_identities ADD COLUMN IF NOT EXISTS provider_namespace TEXT NOT NULL DEFAULT '';

ALTER TABLE user_identities DROP CONSTRAINT IF EXISTS user_identities_provider_check;
ALTER TABLE user_identities ADD CONSTRAINT user_identities_provider_check
    CHECK (provider IN ('github', 'google', 'email', 'sso', 'mock_github', 'mock_google', 'mock_email')) NOT VALID;

ALTER TABLE user_identities DROP CONSTRAINT IF EXISTS user_identities_sso_namespace_check;
ALTER TABLE user_identities ADD CONSTRAINT user_identities_sso_namespace_check
    CHECK (provider <> 'sso' OR provider_namespace <> '') NOT VALID;
