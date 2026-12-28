-- +migrate no-transaction
-- 138_fk_cascade_indexes.sql (TON-590): index foreign keys that PostgreSQL cascades on delete/update.
-- Without idx_thread_events_turn_id, deleting a thread or rewinding a turn fires thread_events_turn_id_fkey
-- once per deleted turn, doing a full sequential scan of thread_events per turn.
-- Full (non-partial) indexes guarantee PostgreSQL RI triggers use them for both custom and generic plans,
-- and PostgreSQL B-tree deduplication keeps repeated/NULL values compact.

CREATE INDEX CONCURRENTLY IF NOT EXISTS idx_thread_events_turn_id
    ON thread_events (turn_id);

-- Threads foreign keys without a usable leading index (unindexed, or partial on an unrelated column).
CREATE INDEX CONCURRENTLY IF NOT EXISTS idx_drive_entry_versions_captain_id
    ON drive_entry_versions (captain_id);

CREATE INDEX CONCURRENTLY IF NOT EXISTS idx_thread_notes_thread_id
    ON thread_notes (thread_id);

CREATE INDEX CONCURRENTLY IF NOT EXISTS idx_thread_wakeups_created_by_thread_id
    ON thread_wakeups (created_by_thread_id);

CREATE INDEX CONCURRENTLY IF NOT EXISTS idx_sandbox_previews_thread_id
    ON sandbox_previews (thread_id);

CREATE INDEX CONCURRENTLY IF NOT EXISTS idx_automation_runs_thread_id
    ON automation_runs (thread_id);

CREATE INDEX CONCURRENTLY IF NOT EXISTS idx_automations_created_by_thread_id
    ON automations (created_by_thread_id);

CREATE INDEX CONCURRENTLY IF NOT EXISTS idx_automations_standing_thread_id
    ON automations (standing_thread_id);

CREATE INDEX CONCURRENTLY IF NOT EXISTS idx_flows_request_thread_id
    ON flows (request_thread_id);

CREATE INDEX CONCURRENTLY IF NOT EXISTS idx_pull_request_facts_thread_id
    ON pull_request_facts (thread_id);

CREATE INDEX CONCURRENTLY IF NOT EXISTS idx_turn_reactions_bot_id
    ON turn_reactions (bot_id);

CREATE INDEX CONCURRENTLY IF NOT EXISTS idx_cloud_sync_uploads_thread_id
    ON cloud_sync_uploads (thread_id);

CREATE INDEX CONCURRENTLY IF NOT EXISTS idx_cloud_folder_copies_thread_id
    ON cloud_folder_copies (thread_id);

CREATE INDEX CONCURRENTLY IF NOT EXISTS idx_external_conversations_legacy_thread_id
    ON external_conversations (legacy_thread_id);

-- Queried by DeleteThreadTree (refuseUnsavedSharedWorkTx / permitThreadSandboxesTx) without left_at IS NULL.
CREATE INDEX CONCURRENTLY IF NOT EXISTS idx_cloud_sandbox_members_thread_id
    ON cloud_sandbox_members (thread_id);

-- Issues, issue_comments, outcomes, flow_steps, automations, projects, and machines FK cascades.
CREATE INDEX CONCURRENTLY IF NOT EXISTS idx_issue_events_comment_id
    ON issue_events (comment_id);

CREATE INDEX CONCURRENTLY IF NOT EXISTS idx_outcome_links_issue_id
    ON outcome_links (issue_id);

CREATE INDEX CONCURRENTLY IF NOT EXISTS idx_outcome_links_outcome_id
    ON outcome_links (outcome_id);

CREATE INDEX CONCURRENTLY IF NOT EXISTS idx_flow_edges_from_step_id
    ON flow_edges (from_step_id);

CREATE INDEX CONCURRENTLY IF NOT EXISTS idx_flow_edges_to_step_id
    ON flow_edges (to_step_id);

CREATE INDEX CONCURRENTLY IF NOT EXISTS idx_thread_wakeups_automation_id
    ON thread_wakeups (automation_id);

CREATE INDEX CONCURRENTLY IF NOT EXISTS idx_issues_project_id
    ON issues (project_id);

CREATE INDEX CONCURRENTLY IF NOT EXISTS idx_automations_project_id
    ON automations (project_id);

CREATE INDEX CONCURRENTLY IF NOT EXISTS idx_cloud_sync_uploads_project_id
    ON cloud_sync_uploads (project_id);

CREATE INDEX CONCURRENTLY IF NOT EXISTS idx_cloud_folder_copies_project_id
    ON cloud_folder_copies (project_id);

CREATE INDEX CONCURRENTLY IF NOT EXISTS idx_cloud_thread_sync_project_id
    ON cloud_thread_sync (project_id);

CREATE INDEX CONCURRENTLY IF NOT EXISTS idx_machines_project_id
    ON machines (project_id);

CREATE INDEX CONCURRENTLY IF NOT EXISTS idx_machine_leases_machine_id
    ON machine_leases (machine_id);
