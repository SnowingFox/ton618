-- 154_event_log_vacuum.sql (TON-635): the room of events that left the log is used again soon. By default PostgreSQL waits until
-- a fifth of a table is dead, which is millions of rows here. Only a setting: no row is touched and nobody has to wait.
ALTER TABLE thread_events SET (autovacuum_vacuum_scale_factor = 0.02, autovacuum_analyze_scale_factor = 0.02);
