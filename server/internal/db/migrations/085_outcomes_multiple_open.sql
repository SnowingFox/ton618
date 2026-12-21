-- +migrate no-transaction
-- 085_outcomes_multiple_open.sql (TON-336): allow more than one open outcome per captain or
-- workstream by dropping the partial unique index idx_outcomes_one_open_per_captain.
-- Safe for zero-downtime hot reload: idx_outcomes_captain_status (captain_id, status, updated_at DESC)
-- continues serving captain queries, older draining binaries keep working against the schema, and
-- per-outcome uniqueness (workspace_id+code, one pending request per kind per outcome, unique
-- thread/issue links per outcome) stays intact.

DROP INDEX CONCURRENTLY IF EXISTS idx_outcomes_one_open_per_captain;
