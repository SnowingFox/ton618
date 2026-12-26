-- 128_cut_turns_after_a_reboot.sql (TON-514): threads go on after a reboot too, and captains hear of crew that did not.
--
-- nodes.boot_id: which start of the server's own computer its last server ran in ('' = not known). A different one at
-- the next start means that the computer was restarted in between, so no agent of the turns that ran there is left.
ALTER TABLE nodes ADD COLUMN IF NOT EXISTS boot_id TEXT NOT NULL DEFAULT '';

-- Somebody pressed Stop while the turn ran. A turn that then ends without its server must not go on either.
ALTER TABLE turns ADD COLUMN IF NOT EXISTS stop_asked BOOLEAN NOT NULL DEFAULT FALSE;

-- Crew turns that a stop, a crash or a reboot cut, until their thread goes on or its captain has heard of it.
CREATE TABLE IF NOT EXISTS cut_crew_turns (
    turn_id TEXT PRIMARY KEY REFERENCES turns(id) ON DELETE CASCADE,
    cut_at  TIMESTAMPTZ NOT NULL DEFAULT clock_timestamp()
);
