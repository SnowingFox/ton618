-- 098_issue_answer_submissions.sql (TON-387): one row per submission of several issue answers, so copies
-- of one submission have a single owner and all get its result. key is a hash of the person, the client's
-- id and the answers. answered holds the questions this submission closed until its results are stored,
-- so a new owner after a crash tells the asker about all of them; results holds a status per question.
-- Rows are dropped after a day. New table only; older binaries never read it.
CREATE TABLE IF NOT EXISTS issue_answer_submissions (
    key        TEXT PRIMARY KEY,
    claimed_at TIMESTAMPTZ NOT NULL,
    answered   JSONB NOT NULL DEFAULT '[]',
    results    JSONB
);
CREATE INDEX IF NOT EXISTS idx_issue_answer_submissions_claimed_at ON issue_answer_submissions (claimed_at);
