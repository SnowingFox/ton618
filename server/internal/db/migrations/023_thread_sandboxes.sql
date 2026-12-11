-- 023_thread_sandboxes.sql: one cloud sandbox per thread (Capy: "Every cloud thread runs on its
-- own Linux VM"), one latest portable checkpoint per thread (stored as one object in R2 or the
-- local blob store), and crash-loop bookkeeping.

-- A machine belongs to exactly one thread. '' = not bound (legacy shared machines and prebuild
-- build machines); the backfill below binds each existing machine to its most recent thread.
ALTER TABLE machines ADD COLUMN IF NOT EXISTS thread_id TEXT NOT NULL DEFAULT '';
CREATE UNIQUE INDEX IF NOT EXISTS idx_machines_thread
    ON machines(thread_id) WHERE thread_id <> '' AND deleted_at IS NULL AND state <> 'deleted';

-- Checkpoints are keyed by thread (they outlive the thread's sandbox). object_key is the single
-- tar.zst object of a v2 checkpoint; manifest_key stays for v1 (blob manifest) checkpoints.
ALTER TABLE machine_checkpoints ADD COLUMN IF NOT EXISTS thread_id     TEXT NOT NULL DEFAULT '';
ALTER TABLE machine_checkpoints ADD COLUMN IF NOT EXISTS format        INTEGER NOT NULL DEFAULT 1;
ALTER TABLE machine_checkpoints ADD COLUMN IF NOT EXISTS object_key    TEXT NOT NULL DEFAULT '';
ALTER TABLE machine_checkpoints ADD COLUMN IF NOT EXISTS base_commit   TEXT NOT NULL DEFAULT '';
ALTER TABLE machine_checkpoints ADD COLUMN IF NOT EXISTS env_version   INTEGER NOT NULL DEFAULT 0;
ALTER TABLE machine_checkpoints ADD COLUMN IF NOT EXISTS summary       JSONB NOT NULL DEFAULT '{}'::jsonb;
ALTER TABLE machine_checkpoints ADD COLUMN IF NOT EXISTS superseded_at TIMESTAMPTZ;
ALTER TABLE machine_checkpoints ADD COLUMN IF NOT EXISTS expired_at    TIMESTAMPTZ;
-- Checkpoints survive their machine's row: drop the cascade so deleting a sandbox keeps the
-- thread's checkpoint (the thread restores from it).
ALTER TABLE machine_checkpoints DROP CONSTRAINT IF EXISTS machine_checkpoints_machine_id_fkey;
CREATE INDEX IF NOT EXISTS idx_machine_checkpoints_thread
    ON machine_checkpoints(thread_id, created_at DESC) WHERE thread_id <> '';

-- When the thread's latest checkpoint expires (cloud threads unused for the checkpoint TTL).
ALTER TABLE threads ADD COLUMN IF NOT EXISTS checkpoint_expires_at TIMESTAMPTZ;

-- Backfill: bind each live machine to the thread that most recently used it; every other
-- thread that shared it is unbound (it gets its own sandbox on its next turn).
WITH ranked AS (
    SELECT m.id AS machine_id, t.id AS thread_id,
           ROW_NUMBER() OVER (PARTITION BY m.id ORDER BY t.last_activity_at DESC NULLS LAST, t.created_at DESC) AS rn
    FROM machines m
    JOIN threads t ON (t.machine_id = m.id OR (m.target_id IS NOT NULL AND t.target_id = m.target_id))
    WHERE m.deleted_at IS NULL AND m.state <> 'deleted' AND m.thread_id = ''
),
winners AS (
    SELECT machine_id, thread_id FROM ranked WHERE rn = 1
),
dedup AS (
    -- A thread that ran on several machines keeps only the newest one.
    SELECT DISTINCT ON (w.thread_id) w.machine_id, w.thread_id
    FROM winners w JOIN machines m ON m.id = w.machine_id
    ORDER BY w.thread_id, m.created_at DESC
)
UPDATE machines m SET thread_id = d.thread_id
FROM dedup d WHERE m.id = d.machine_id;

UPDATE machine_checkpoints c SET thread_id = m.thread_id
FROM machines m WHERE c.machine_id = m.id AND c.thread_id = '' AND m.thread_id <> '';

-- Threads that shared a machine they do not own anymore keep their target for now; the
-- lifecycle controller's startup pass (EnsureThreadSandboxes) gives each of them its own sleeping
-- sandbox and moves the thread onto it, so no thread ever runs on another thread's machine.
