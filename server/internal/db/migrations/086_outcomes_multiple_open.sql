-- +migrate no-transaction
-- 086_outcomes_multiple_open.sql (TON-336): allow more than one open outcome per captain or
-- workstream by dropping the partial unique index idx_outcomes_one_open_per_captain.
-- Safe for zero-downtime hot reload: runs after 085_outcomes_preserve_pending_proposals.sql so
-- legacy single-proposal superseding from an older draining or rolled-back binary cannot dismiss
-- new pending proposals; idx_outcomes_captain_status continues serving captain lookups, and
-- per-outcome uniqueness (workspace_id+code, one pending request per kind per outcome, unique
-- thread/issue links per outcome) stays intact.

DROP INDEX CONCURRENTLY IF EXISTS idx_outcomes_one_open_per_captain;
