-- +migrate no-transaction
-- Partial index on cloud_sandbox_events(at) for non-empty JSONB payloads so batched
-- PruneCloudSandboxEventData retention sweeps avoid full table scans (TON-304).
CREATE INDEX CONCURRENTLY IF NOT EXISTS idx_cloud_sandbox_events_prune_at
    ON cloud_sandbox_events (at)
    WHERE data <> '{}'::jsonb;
