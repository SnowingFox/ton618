-- 046_context_used_tokens.sql (TON-159): the context-window estimate follows the latest prompt.
--
-- turn_usage.input/cache_* tokens are the TURN's counters: summed over every model request in the
-- turn, and each request re-reads the whole conversation. A long agentic turn therefore reports
-- millions of tokens on a 258K window, and the context popover read 100% Full. The estimate now
-- uses the prompt size of the turn's latest request: stored here when the harness reports it, and
-- derived from context_used_percent × context_window for rows written before this column existed
-- (no backfill needed).
ALTER TABLE turn_usage ADD COLUMN IF NOT EXISTS context_used_tokens BIGINT;
