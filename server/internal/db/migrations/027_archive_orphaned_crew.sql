-- Crew threads of a captain deleted before deleting a captain archived its crew kept a
-- captain_id that points nowhere. crew_of_captain is then false, so they showed up in the
-- owner's thread list like their own threads, often on branches whose worktrees live on a
-- machine the owner cannot clean up from the sidebar. Archive them (the archive still lists
-- them). Threads still in a turn are left alone so a hot reload never archives a live session.
UPDATE threads c
SET archived = TRUE, status = 'archived', updated_at = now()
WHERE c.captain_id IS NOT NULL
  AND c.archived = FALSE
  AND c.is_captain = FALSE
  AND c.status NOT IN ('running', 'awaiting_approval', 'awaiting_question', 'awaiting_plan')
  AND NOT EXISTS (SELECT 1 FROM threads p WHERE p.id = c.captain_id);
