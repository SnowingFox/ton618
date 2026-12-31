-- +migrate no-transaction
-- Release each table lock before taking the next, as a retry can touch both.

-- A turn keeps the identity of its assignment, not its status. Older turns
-- have no reliable assignment to backfill. Deleting an issue leaves no match.
ALTER TABLE turns ADD COLUMN IF NOT EXISTS crew_issue_id TEXT;

-- A queued retry replaces its failed turn at enqueue, not at launch.
-- NULL: a new message, or a turn from before this migration: it chooses as a new one.
-- Empty: the old turn is known to have had no assignment.
ALTER TABLE thread_queued_messages ADD COLUMN IF NOT EXISTS retry_crew_issue_id TEXT;
