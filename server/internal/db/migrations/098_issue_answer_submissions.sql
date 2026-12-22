-- 098_issue_answer_submissions.sql (TON-387): one row per submission of several issue answers, so copies
-- of one submission have a single owner and all get its result. key is a hash of the person, the client's
-- id and the answers; results holds a status per question, never an answer. Kept for a day. New table
-- only; older binaries never read it.
CREATE TABLE IF NOT EXISTS issue_answer_submissions (
    key        TEXT PRIMARY KEY,
    claimed_at TIMESTAMPTZ NOT NULL,
    results    JSONB
);
CREATE INDEX IF NOT EXISTS idx_issue_answer_submissions_claimed_at ON issue_answer_submissions (claimed_at);
