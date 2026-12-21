-- +migrate no-transaction
CREATE UNIQUE INDEX CONCURRENTLY IF NOT EXISTS idx_issues_workstream
    ON issues (workstream_id) WHERE workstream_id IS NOT NULL;
