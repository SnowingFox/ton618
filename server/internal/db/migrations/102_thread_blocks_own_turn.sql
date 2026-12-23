-- 102_thread_blocks_own_turn.sql (TON-381): a transcript row stays in its thread.
--
-- Row ids used to be made from the agent program's own item ids. `codex exec` counts them from item_0 in
-- every turn, so a turn overwrote the row of another thread. The ids name their thread and turn now; the
-- guard below refuses such a write whatever the id is, also from an older server that still finishes its
-- turns during a hot reload. Nothing is lost then: the events are stored first, and a read applies those
-- that the rows of a turn lack.

-- The lock that creating a trigger takes anyway, but first: no row can cross between the repair and the
-- guard. Reads go on; writes wait for the one read of the table below (30 ms for 130,000 rows).
LOCK TABLE thread_blocks IN SHARE ROW EXCLUSIVE MODE;

-- A row that crossed holds what a turn of another thread wrote. It goes back to that thread.
UPDATE thread_blocks b SET thread_id = t.thread_id
FROM turns t WHERE t.id = b.turn_id AND t.thread_id <> b.thread_id;

CREATE OR REPLACE FUNCTION thread_blocks_own_turn() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF TG_OP = 'UPDATE' AND NEW.thread_id <> OLD.thread_id THEN
        RAISE EXCEPTION 'transcript row % belongs to another thread', NEW.id USING ERRCODE = 'check_violation';
    END IF;
    IF EXISTS (SELECT 1 FROM turns WHERE id = NEW.turn_id AND thread_id <> NEW.thread_id) THEN
        RAISE EXCEPTION 'transcript row %: its turn belongs to another thread', NEW.id USING ERRCODE = 'check_violation';
    END IF;
    RETURN NEW;
END
$$;

CREATE OR REPLACE TRIGGER trg_thread_blocks_own_turn_insert
    BEFORE INSERT ON thread_blocks
    FOR EACH ROW WHEN (NEW.turn_id IS NOT NULL)
    EXECUTE FUNCTION thread_blocks_own_turn();

CREATE OR REPLACE TRIGGER trg_thread_blocks_own_turn_update
    BEFORE UPDATE ON thread_blocks
    FOR EACH ROW WHEN (NEW.thread_id IS DISTINCT FROM OLD.thread_id OR NEW.turn_id IS DISTINCT FROM OLD.turn_id)
    EXECUTE FUNCTION thread_blocks_own_turn();
