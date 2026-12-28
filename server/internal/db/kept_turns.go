package db

// Usage counts what was spent, also in threads that are gone: a trigger copies their turns to kept_turns before they go
// (migration 142). The queries of the usage pages read from here, so none of them forgets those.

// everyThread is a thread for the credits, also one that is gone.
const everyThread = `(
		SELECT id, COALESCE(created_by_user_id, '') AS created_by_user_id, visibility = 'private' OR COALESCE(project_id, '') = '' AS private FROM threads
		UNION ALL
		SELECT id, created_by_user_id, visibility = 'private' OR no_project FROM kept_threads
	)`

// everyTurn is a turn, whether or not it used anything. user_id is who sent it, else whose thread it is.
const everyTurn = `(
		SELECT tr.id, th.workspace_id, COALESCE(NULLIF(tr.user_id, ''), th.created_by_user_id, '') AS user_id, tr.status, tr.error_code, tr.created_at
		FROM turns tr JOIN threads th ON th.id = tr.thread_id
		UNION ALL
		SELECT k.id, kt.workspace_id, COALESCE(NULLIF(k.user_id, ''), kt.created_by_user_id), k.status, k.error_code, k.created_at
		FROM kept_turns k JOIN kept_threads kt ON kt.id = k.thread_id
	)`

// everyUsage is what one turn used. model_key, route_id and user_id are the ones that count for it, ” when unknown. private: its
// thread is private, or in no project (scratch threads, chats).
const everyUsage = `(
		SELECT u.turn_id, u.thread_id, th.workspace_id, th.visibility, COALESCE(th.created_by_user_id, '') AS created_by_user_id, th.editor_user_ids,
			th.visibility = 'private' OR COALESCE(th.project_id, '') = '' AS private,
			COALESCE(NULLIF(tr.user_id, ''), th.created_by_user_id, '') AS user_id, tr.harness,
			COALESCE(NULLIF(u.model_key, ''), tr.model_key) AS model_key, COALESCE(NULLIF(tr.route_id, ''), th.route_id) AS route_id,
			u.input_tokens, u.output_tokens, u.cache_read_tokens, u.cache_write_tokens, u.reasoning_tokens, u.total_tokens, u.cost_usd, u.created_at
		FROM turn_usage u JOIN turns tr ON tr.id = u.turn_id JOIN threads th ON th.id = u.thread_id
		UNION ALL
		SELECT k.id, k.thread_id, kt.workspace_id, kt.visibility, kt.created_by_user_id, kt.editor_user_ids,
			kt.visibility = 'private' OR kt.no_project,
			COALESCE(NULLIF(k.user_id, ''), kt.created_by_user_id), k.harness, k.model_key, k.route_id,
			k.input_tokens, k.output_tokens, k.cache_read_tokens, k.cache_write_tokens, k.reasoning_tokens, k.total_tokens, k.cost_usd, k.used_at
		FROM kept_turns k JOIN kept_threads kt ON kt.id = k.thread_id WHERE k.used_at IS NOT NULL
	)`
