-- 131_local_folder_projects.sql (TON-534): a project without a Git address is a folder on one computer, and only its person
-- sees it. New ones are made that way. Of the ones that everybody sees, those become personal in which nobody else works.
--
-- A project stays as it is when somebody else has a thread, an issue or an automation in it, or when nobody can say whose it
-- is, or when its workspace forbids private threads. What nobody is known to have made counts as somebody else's.
--
-- The server from before still works while this runs. So these tables take no changes for that moment (they can be read), and
-- what is read here stays true until the end: a thread that is just being added would otherwise stay visible to everybody.
LOCK TABLE projects, threads, issues, issue_events, automations IN SHARE ROW EXCLUSIVE MODE;

CREATE TEMP TABLE local_folder_people ON COMMIT DROP AS
SELECT p.id, COALESCE(
        NULLIF(p.created_by_user_id, ''),
        -- whose computer it is on
        (SELECT NULLIF(n.owner_user_id, '') FROM execution_targets x JOIN nodes n ON n.id = x.node_id WHERE x.id = p.target_id AND n.kind <> 'pool'),
        -- the only one who has threads in it
        (SELECT MIN(t.created_by_user_id) FROM threads t WHERE t.project_id = p.id HAVING COUNT(DISTINCT t.created_by_user_id) = 1),
        -- the only one in the workspace
        (SELECT MIN(m.user_id) FROM workspace_members m WHERE m.workspace_id = p.workspace_id HAVING COUNT(*) = 1)
    ) AS person
FROM projects p JOIN workspaces w ON w.id = p.workspace_id
WHERE p.only_user_id = '' AND btrim(p.repo_url) = '' AND w.allow_private_threads;

DELETE FROM local_folder_people f USING projects p
WHERE p.id = f.id AND (f.person IS NULL
    OR NOT EXISTS (SELECT 1 FROM workspace_members m WHERE m.workspace_id = p.workspace_id AND m.user_id = f.person)
    OR EXISTS (SELECT 1 FROM threads t WHERE t.project_id = p.id
        AND (t.created_by_user_id IS DISTINCT FROM f.person OR EXISTS (SELECT 1 FROM unnest(t.editor_user_ids) e WHERE e <> f.person)))
    OR EXISTS (SELECT 1 FROM automations a WHERE a.project_id = p.id
        AND (a.created_by_user_id IS DISTINCT FROM f.person OR a.run_as_user_id IS DISTINCT FROM f.person))
    OR EXISTS (SELECT 1 FROM issues i WHERE i.project_id = p.id AND NOT EXISTS (
        SELECT 1 FROM issue_events e LEFT JOIN threads t ON e.actor_kind IN ('thread', 'bot') AND t.id = e.actor_id
        WHERE e.issue_id = i.id AND e.kind = 'created'
            AND ((e.actor_kind = 'user' AND e.actor_id = f.person) OR t.created_by_user_id = f.person)))
    OR EXISTS (SELECT 1 FROM issues i JOIN issue_events e ON e.issue_id = i.id
        WHERE i.project_id = p.id AND e.actor_kind = 'user' AND e.actor_id <> f.person));

UPDATE projects p SET only_user_id = f.person FROM local_folder_people f WHERE p.id = f.id;

-- Its threads are private from then on (the trigger of 091 does it for every later change).
UPDATE threads t SET visibility = 'private', editor_user_ids = '{}'
FROM local_folder_people f WHERE t.project_id = f.id AND (t.visibility <> 'private' OR t.editor_user_ids <> '{}');
