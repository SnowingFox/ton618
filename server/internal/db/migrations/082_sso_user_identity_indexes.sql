-- +migrate no-transaction
-- 082_sso_user_identity_indexes.sql: validate SSO check constraints under ShareUpdateExclusiveLock
-- (after 081 committed and released AccessExclusiveLock, M-7) and build the concurrent scoped
-- unique index over (provider, provider_namespace, provider_user_id).

ALTER TABLE user_identities VALIDATE CONSTRAINT user_identities_provider_check;
ALTER TABLE user_identities VALIDATE CONSTRAINT user_identities_sso_namespace_check;

CREATE UNIQUE INDEX CONCURRENTLY IF NOT EXISTS idx_user_identities_provider_ns_uid
    ON user_identities (provider, provider_namespace, provider_user_id);
