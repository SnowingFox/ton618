-- 116_pull_requests.sql (TON-472): what the server last saw of a pull request that belongs to a thread or an
-- issue, and what the thread is told about it. One reader, the scheduler leader, writes both. New tables only.
CREATE TABLE IF NOT EXISTS pull_requests (
    id              TEXT PRIMARY KEY,
    workspace_id    TEXT NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    repo            TEXT NOT NULL,             -- owner/name on github.com, lower case
    number          INTEGER NOT NULL,
    url             TEXT NOT NULL,
    thread_id       TEXT REFERENCES threads(id) ON DELETE SET NULL, -- the thread that opened it, when known
    state           TEXT NOT NULL DEFAULT '',  -- open | merged | closed, '' = never read
    is_draft        BOOLEAN NOT NULL DEFAULT FALSE,
    title           TEXT NOT NULL DEFAULT '',
    head_ref        TEXT NOT NULL DEFAULT '',
    head_sha        TEXT NOT NULL DEFAULT '',
    base_ref        TEXT NOT NULL DEFAULT '',
    mergeable       TEXT NOT NULL DEFAULT '',  -- mergeable | conflicting | unknown
    checks_state    TEXT NOT NULL DEFAULT '',  -- passing | failing | pending | none
    review_decision TEXT NOT NULL DEFAULT '',
    failed_checks   JSONB NOT NULL DEFAULT '[]',
    read_at         TIMESTAMPTZ,               -- the last answer of GitHub
    next_read_at    TIMESTAMPTZ DEFAULT clock_timestamp(), -- NULL = never again (merged or closed)
    failures        INTEGER NOT NULL DEFAULT 0, -- reads in a row without an answer
    created_at      TIMESTAMPTZ NOT NULL DEFAULT clock_timestamp(),
    UNIQUE (workspace_id, repo, number)
);
CREATE INDEX IF NOT EXISTS idx_pull_requests_next_read ON pull_requests (next_read_at) WHERE next_read_at IS NOT NULL;
CREATE INDEX IF NOT EXISTS idx_pull_requests_thread ON pull_requests (thread_id) WHERE thread_id IS NOT NULL;

-- One row per thing to tell, once: the key says what it is (this run of this check, this review). It is delivered
-- in the transaction that creates its turn, so a restart neither loses nor repeats it.
CREATE TABLE IF NOT EXISTS pull_request_facts (
    id              TEXT PRIMARY KEY,
    pull_request_id TEXT NOT NULL REFERENCES pull_requests(id) ON DELETE CASCADE,
    thread_id       TEXT NOT NULL REFERENCES threads(id) ON DELETE CASCADE, -- it was read for this thread, and only that one is told
    reader_id       TEXT NOT NULL,             -- the person whose access read it: only a turn of theirs may have it
    key             TEXT NOT NULL,
    says            TEXT NOT NULL,             -- the server's words
    quoted          TEXT NOT NULL DEFAULT '',  -- text of GitHub, cut: data, never instructions
    wakes           BOOLEAN NOT NULL,          -- FALSE: it waits until the thread works anyway
    of_head         BOOLEAN NOT NULL,          -- TRUE: only while it is so for the present head
    tries           INTEGER NOT NULL DEFAULT 0,
    try_at          TIMESTAMPTZ NOT NULL DEFAULT clock_timestamp(),
    created_at      TIMESTAMPTZ NOT NULL DEFAULT clock_timestamp(),
    delivered_at    TIMESTAMPTZ,               -- the same for all facts of one message
    dropped_at      TIMESTAMPTZ,
    UNIQUE (pull_request_id, thread_id, key)
);
CREATE INDEX IF NOT EXISTS idx_pull_request_facts_pending ON pull_request_facts (try_at) WHERE delivered_at IS NULL AND dropped_at IS NULL;
