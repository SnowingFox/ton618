package db

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
)

// ErrCloudNotShared: this thread may not work on that disk, or there is no place left. It gets a sandbox of its own.
var ErrCloudNotShared = errors.New("this sandbox can't be shared with that thread")

// cloudWorksIn says whether thread $1 works in sandbox s now: it was made for it, or it joined.
const cloudWorksIn = `(s.thread_id = $1 OR EXISTS (SELECT 1 FROM cloud_sandbox_members m WHERE m.sandbox_id = s.id AND m.thread_id = $1 AND m.left_at IS NULL))`

// cloudDiskFits says whether thread t may work on the disk of s: created with settings that allow sharing (0 = not known),
// for its person, and with everybody who ever worked there open to exactly the same people. A deleted thread can't show
// that, so its disk fits nobody.
const cloudDiskFits = `s.settings_version >= 1 AND COALESCE(t.created_by_user_id, '') = s.owner_user_id AND NOT EXISTS (
	SELECT 1 FROM (SELECT thread_id FROM cloud_sandbox_members WHERE sandbox_id = s.id UNION SELECT s.thread_id) m LEFT JOIN threads o ON o.id = m.thread_id
	WHERE m.thread_id <> t.id AND NOT COALESCE(t.workspace_id = o.workspace_id AND COALESCE(t.project_id, '') = COALESCE(o.project_id, '')
		AND COALESCE(t.captain_id, '') = COALESCE(o.captain_id, '') AND COALESCE(t.created_by_user_id, '') = COALESCE(o.created_by_user_id, '')
		AND t.visibility = o.visibility AND t.editor_user_ids @> o.editor_user_ids AND t.editor_user_ids <@ o.editor_user_ids, FALSE))`

// CloudMember is a thread that worked on the disk of a shared sandbox.
type CloudMember struct {
	ThreadID                   string
	JoinedAt                   time.Time
	LeftAt, SavedAt, DeletedAt *time.Time
	RecoverBy                  string
	Folder                     string // of its work, when it left and the thread no longer says it
}

// JoinCloudSandbox lets a crew thread work in the sandbox of another one (TON-430). limit is how many may work there at a
// time. It locks the thread before the sandbox, like a deletion, and a create for the same thread waits for it. Before both
// it holds on to the project and the captain, so that neither is deleted beside it (refuseUnsavedSharedWorkTx).
func (d *DB) JoinCloudSandbox(ctx context.Context, sandboxID, threadID string, limit int) error {
	err := pgx.BeginFunc(ctx, d.pool, func(tx pgx.Tx) error {
		var project, captain, project2, captain2 string
		const belongs = `SELECT COALESCE(project_id, ''), COALESCE(captain_id, '') FROM threads WHERE id = $1`
		if err := tx.QueryRow(ctx, belongs, threadID).Scan(&project, &captain); err != nil {
			return mapNotFound(err)
		}
		if _, err := tx.Exec(ctx, `SELECT 1 FROM projects WHERE id = $1 FOR KEY SHARE`, project); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `SELECT 1 FROM threads WHERE id = $1 FOR KEY SHARE`, captain); err != nil {
			return err
		}
		if err := tx.QueryRow(ctx, belongs+` FOR UPDATE`, threadID).Scan(&project2, &captain2); err != nil {
			return mapNotFound(err)
		}
		if project != project2 || captain != captain2 {
			return ErrCloudNotShared // one of them has just been deleted, or changed
		}
		var owner string
		if err := tx.QueryRow(ctx, `SELECT thread_id FROM cloud_sandboxes WHERE id = $1 FOR UPDATE`, sandboxID).Scan(&owner); err != nil {
			return mapNotFound(err)
		}
		// Read after the lock: whoever joined or left while this waited is in it.
		var fits, member bool
		var now int
		err := tx.QueryRow(ctx, `SELECT s.kind = 'thread' AND NOT s.spare AND s.state NOT IN ('killing','killed','failed') AND s.owner_user_id <> ''
				AND NOT COALESCE(s.op_until > clock_timestamp(), FALSE)
				AND NOT t.archived AND COALESCE(t.captain_id, '') <> '' AND COALESCE(t.parent_thread_id, '') = '' AND `+cloudDiskFits+`
				AND NOT EXISTS (SELECT 1 FROM cloud_sandboxes x WHERE x.id <> s.id AND x.kind = 'thread' AND x.state NOT IN ('killed','failed') AND NOT x.spare
					AND (x.thread_id = $1 OR EXISTS (SELECT 1 FROM cloud_sandbox_members m WHERE m.sandbox_id = x.id AND m.thread_id = $1 AND m.left_at IS NULL))),
				`+cloudWorksIn+`, (SELECT GREATEST(COUNT(*), 1) FROM cloud_sandbox_members WHERE sandbox_id = s.id AND left_at IS NULL)
			FROM cloud_sandboxes s, threads t WHERE t.id = $1 AND s.id = $2`, threadID, sandboxID).Scan(&fits, &member, &now)
		if err != nil {
			return err
		}
		if !fits || (!member && now >= limit) {
			return ErrCloudNotShared
		}
		if member {
			return nil
		}
		// A row of a sandbox that has ended since says nothing about now.
		if _, err := tx.Exec(ctx, `UPDATE cloud_sandbox_members m SET left_at = clock_timestamp() FROM cloud_sandboxes x
			WHERE m.thread_id = ANY($1) AND m.left_at IS NULL AND x.id = m.sandbox_id AND x.state IN ('killed','failed')`, []string{owner, threadID}); err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `INSERT INTO cloud_sandbox_members (sandbox_id, thread_id) SELECT $1, unnest($2::text[])
			ON CONFLICT (sandbox_id, thread_id) DO UPDATE SET left_at = NULL, folder = '', saved_at = NULL,
				project_id = CASE WHEN cloud_sandbox_members.saved_at IS NULL THEN cloud_sandbox_members.project_id ELSE '' END,
				repo = CASE WHEN cloud_sandbox_members.saved_at IS NULL THEN cloud_sandbox_members.repo ELSE '' END,
				branch = CASE WHEN cloud_sandbox_members.saved_at IS NULL THEN cloud_sandbox_members.branch ELSE '' END,
				git_person = CASE WHEN cloud_sandbox_members.saved_at IS NULL THEN cloud_sandbox_members.git_person ELSE '' END
				WHERE cloud_sandbox_members.left_at IS NOT NULL`, sandboxID, []string{owner, threadID})
		return err
	})
	if err != nil {
		return fmt.Errorf("join cloud sandbox: %w", err)
	}
	return nil
}

// CloudDiskFits reports whether a thread may still work in a sandbox. Asked before every turn: sharing, person, captain and
// project of every thread that ever worked there can change, or one is deleted.
func (d *DB) CloudDiskFits(ctx context.Context, sandboxID, threadID string) (fits bool, err error) {
	err = d.pool.QueryRow(ctx, `SELECT `+cloudWorksIn+` AND (`+cloudDiskFits+` OR NOT EXISTS (SELECT 1 FROM cloud_sandbox_members WHERE sandbox_id = s.id))
		FROM cloud_sandboxes s, threads t WHERE t.id = $1 AND s.id = $2`, threadID, sandboxID).Scan(&fits)
	if err != nil {
		return false, fmt.Errorf("does a cloud disk fit: %w", mapNotFound(err))
	}
	return fits, nil
}

// ThreadWorksInSandbox is the one rule for "this thread works in this sandbox now".
func (d *DB) ThreadWorksInSandbox(ctx context.Context, sandboxID, threadID string) (works bool, err error) {
	err = d.pool.QueryRow(ctx, `SELECT `+cloudWorksIn+` FROM cloud_sandboxes s WHERE s.id = $2`, threadID, sandboxID).Scan(&works)
	if err != nil {
		return false, fmt.Errorf("thread in a cloud sandbox: %w", mapNotFound(err))
	}
	return works, nil
}

// LeaveCloudSandbox takes a thread out of a sandbox that others work in too. saved: its work is proven saved. Otherwise it
// keeps counting until a save of the whole disk is, and folder says where that work is. left is false when nobody else works there: then the sandbox may rest.
func (d *DB) LeaveCloudSandbox(ctx context.Context, sandboxID, threadID, folder string, saved bool) (left bool, err error) {
	err = pgx.BeginFunc(ctx, d.pool, func(tx pgx.Tx) error {
		if err := tx.QueryRow(ctx, `SELECT id FROM cloud_sandboxes WHERE id = $1 FOR UPDATE`, sandboxID).Scan(new(string)); err != nil {
			return mapNotFound(err)
		}
		if left, err = othersTakeOverTx(ctx, tx, sandboxID, []string{threadID}); err != nil || !left {
			return err
		}
		_, err = tx.Exec(ctx, `UPDATE cloud_sandbox_members SET left_at = clock_timestamp(), folder = $4, saved_at = CASE WHEN $3::boolean THEN clock_timestamp() END
			WHERE sandbox_id = $1 AND thread_id = $2 AND left_at IS NULL`, sandboxID, threadID, saved, folder)
		return err
	})
	if err != nil {
		return false, fmt.Errorf("leave cloud sandbox: %w", err)
	}
	return left, nil
}

// RetireFromCloudSandbox takes a thread whose work is saved out of a shared sandbox that it may no longer use, also when it
// is the last one. Then the disk belongs to no thread, only to its person, until everything on it is saved.
func (d *DB) RetireFromCloudSandbox(ctx context.Context, sandboxID, threadID string) error {
	err := pgx.BeginFunc(ctx, d.pool, func(tx pgx.Tx) error {
		if err := tx.QueryRow(ctx, `SELECT id FROM cloud_sandboxes WHERE id = $1 FOR UPDATE`, sandboxID).Scan(new(string)); err != nil {
			return mapNotFound(err)
		}
		left, err := othersTakeOverTx(ctx, tx, sandboxID, []string{threadID})
		if err != nil {
			return err
		}
		if !left {
			if _, err := tx.Exec(ctx, `UPDATE cloud_sandboxes SET thread_id = '', state_version = state_version + 1, updated_at = NOW()
				WHERE id = $1 AND thread_id = $2`, sandboxID, threadID); err != nil {
				return err
			}
		}
		_, err = tx.Exec(ctx, `UPDATE cloud_sandbox_members SET left_at = clock_timestamp(), saved_at = clock_timestamp()
			WHERE sandbox_id = $1 AND thread_id = $2 AND left_at IS NULL`, sandboxID, threadID)
		return err
	})
	if err != nil {
		return fmt.Errorf("retire from cloud sandbox: %w", err)
	}
	return nil
}

// othersTakeOverTx reports whether anybody but leaving works in a locked sandbox. When it was made for one of leaving, the
// one that joined first takes its place.
func othersTakeOverTx(ctx context.Context, tx pgx.Tx, sandboxID string, leaving []string) (bool, error) {
	var next string
	err := tx.QueryRow(ctx, `SELECT thread_id FROM cloud_sandbox_members WHERE sandbox_id = $1 AND left_at IS NULL AND thread_id <> ALL($2)
		ORDER BY joined_at, thread_id LIMIT 1`, sandboxID, leaving).Scan(&next)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err == nil {
		_, err = tx.Exec(ctx, `UPDATE cloud_sandboxes SET thread_id = $2, state_version = state_version + 1, updated_at = NOW()
			WHERE id = $1 AND thread_id = ANY($3)`, sandboxID, next, leaving)
	}
	return err == nil, err
}

// deleteCloudMembersTx takes locked threads that are about to be deleted out of a locked sandbox. keep: others work there,
// or work of others is only there, so the disk must not end. It notes whether the disk's person could recover their work now.
func deleteCloudMembersTx(ctx context.Context, tx pgx.Tx, sandboxID string, threads []string, proofs []CloudSaveProof) (keep bool, err error) {
	if keep, err = othersTakeOverTx(ctx, tx, sandboxID, threads); err != nil {
		return false, err
	}
	if !keep {
		if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM cloud_sandbox_members WHERE sandbox_id = $1 AND thread_id <> ALL($2) AND saved_at IS NULL)`,
			sandboxID, threads).Scan(&keep); err != nil || !keep {
			return false, err
		}
	}
	_, err = tx.Exec(ctx, `UPDATE cloud_sandbox_members m SET left_at = COALESCE(m.left_at, clock_timestamp()), deleted_at = clock_timestamp(),
			saved_at = COALESCE(m.saved_at, CASE WHEN `+cloudProvenBy("$3")+` THEN clock_timestamp() END),
			recover_by = CASE WHEN (t.created_by_user_id = s.owner_user_id OR s.owner_user_id = ANY(t.editor_user_ids)) AND s.owner_user_id <> ''
				AND EXISTS (SELECT 1 FROM workspace_members w WHERE w.workspace_id = t.workspace_id AND w.user_id = s.owner_user_id)
				AND NOT EXISTS (SELECT 1 FROM projects p WHERE p.id = t.project_id AND COALESCE(p.only_user_id, '') NOT IN ('', s.owner_user_id))
				THEN s.owner_user_id ELSE '' END
		FROM cloud_sandboxes s, threads t WHERE m.sandbox_id = $1 AND s.id = m.sandbox_id AND t.id = m.thread_id AND m.thread_id = ANY($2)`, sandboxID, threads, proofFor(proofs, sandboxID))
	return keep, err
}

// CloudSandboxMembers is everybody who ever worked on the disk of a shared sandbox, in the order they joined. None: it was
// never shared.
func (d *DB) CloudSandboxMembers(ctx context.Context, sandboxID string) ([]CloudMember, error) {
	rows, err := d.pool.Query(ctx, `SELECT thread_id, joined_at, left_at, saved_at, deleted_at, recover_by, folder FROM cloud_sandbox_members
		WHERE sandbox_id = $1 ORDER BY joined_at, thread_id`, sandboxID)
	if err != nil {
		return nil, fmt.Errorf("members of a cloud sandbox: %w", err)
	}
	out, err := pgx.CollectRows(rows, pgx.RowToStructByPos[CloudMember])
	if err != nil {
		return nil, fmt.Errorf("members of a cloud sandbox: %w", err)
	}
	return out, nil
}

// CloudMembersSaved notes that a save of the whole disk after use proved the work of everybody who left. Whoever works there
// now goes on, and is not noted.
func (d *DB) CloudMembersSaved(ctx context.Context, sandboxID string, use int64) error {
	_, err := d.pool.Exec(ctx, `UPDATE cloud_sandbox_members m SET saved_at = clock_timestamp() FROM cloud_sandboxes s
		WHERE m.sandbox_id = $1 AND s.id = m.sandbox_id AND s.use_count = $2 AND m.left_at IS NOT NULL AND m.saved_at IS NULL AND m.deleted_at IS NULL`, sandboxID, use)
	if err != nil {
		return fmt.Errorf("note the saved work of former members: %w", err)
	}
	return nil
}

// ExtendCloudSave keeps others out for longer while the save of use goes on with the next thread. until is what the save has
// now (CloudSandboxRow.SaveUntil), and next what it has from here on. next is nil when the save no longer counts: the work
// may have changed, the sandbox was used, or its time is over.
func (d *DB) ExtendCloudSave(ctx context.Context, id string, use int64, until *time.Time, takes time.Duration) (next *time.Time, err error) {
	err = d.pool.QueryRow(ctx, `UPDATE cloud_sandboxes SET save_until = clock_timestamp() + make_interval(secs => $4::float8), updated_at = NOW()
		WHERE id = $1 AND use_count = $2 AND save_use = $2 AND save_outcome = '' AND state = 'running' AND save_until = $3 AND save_until > clock_timestamp()
		RETURNING save_until`, id, use, until, takes.Seconds()).Scan(&next)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("extend cloud save: %w", err)
	}
	return next, nil
}

// CloudDisksOfThread is every live sandbox with work of a thread on its disk, also one it has left.
func (d *DB) CloudDisksOfThread(ctx context.Context, threadID string) ([]string, error) {
	rows, err := d.pool.Query(ctx, `SELECT s.id FROM cloud_sandboxes s WHERE s.state NOT IN ('killed','failed')
		AND (s.thread_id = $1 OR EXISTS (SELECT 1 FROM cloud_sandbox_members m WHERE m.sandbox_id = s.id AND m.thread_id = $1))`, threadID)
	if err != nil {
		return nil, fmt.Errorf("cloud disks of a thread: %w", err)
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return nil, fmt.Errorf("cloud disks of a thread: %w", err)
	}
	return ids, nil
}

// ThreadWithSideThreads is a thread and its side threads, whose turns run in the same sandbox.
func (d *DB) ThreadWithSideThreads(ctx context.Context, threadID string) ([]string, error) {
	rows, err := d.pool.Query(ctx, `SELECT id FROM threads WHERE parent_thread_id = $1 ORDER BY id`, threadID)
	if err != nil {
		return nil, fmt.Errorf("side threads of a thread: %w", err)
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return nil, fmt.Errorf("side threads of a thread: %w", err)
	}
	return append([]string{threadID}, ids...), nil
}

// SandboxesOfCrew is the running sandboxes that crew of a captain work in, without those of thread not. with is a crew
// thread's id: then only the one it works in.
func (d *DB) SandboxesOfCrew(ctx context.Context, captainID, not, with string) ([]CloudSandboxRow, error) {
	if captainID == "" {
		return nil, nil
	}
	rows, err := d.pool.Query(ctx, `SELECT `+cloudSandboxCols+cloudSandboxFrom+` WHERE s.kind = 'thread' AND s.state = 'running' AND NOT s.spare
		AND EXISTS (SELECT 1 FROM threads c WHERE c.captain_id = $1 AND c.id <> $2 AND ($3 = '' OR c.id = $3) AND NOT c.archived
			AND (c.id = s.thread_id OR EXISTS (SELECT 1 FROM cloud_sandbox_members m WHERE m.sandbox_id = s.id AND m.thread_id = c.id AND m.left_at IS NULL)))
		ORDER BY s.id LIMIT 20`, captainID, not, with)
	if err != nil {
		return nil, fmt.Errorf("sandboxes of a captain's crew: %w", err)
	}
	defer rows.Close()
	var out []CloudSandboxRow
	for rows.Next() {
		r, err := d.scanCloudSandbox(rows)
		if err != nil {
			return nil, fmt.Errorf("sandboxes of a captain's crew: %w", err)
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// MembersOfCloudSandboxes is CloudSandboxMembers for several sandboxes at once. A sandbox that was never shared is left out.
func (d *DB) MembersOfCloudSandboxes(ctx context.Context, sandboxIDs []string) (map[string][]CloudMember, error) {
	rows, err := d.pool.Query(ctx, `SELECT sandbox_id, thread_id, joined_at, left_at, saved_at, deleted_at, recover_by, folder FROM cloud_sandbox_members
		WHERE sandbox_id = ANY($1) ORDER BY sandbox_id, joined_at, thread_id`, sandboxIDs)
	if err != nil {
		return nil, fmt.Errorf("members of cloud sandboxes: %w", err)
	}
	defer rows.Close()
	out := map[string][]CloudMember{}
	for rows.Next() {
		var id string
		var m CloudMember
		if err := rows.Scan(&id, &m.ThreadID, &m.JoinedAt, &m.LeftAt, &m.SavedAt, &m.DeletedAt, &m.RecoverBy, &m.Folder); err != nil {
			return nil, fmt.Errorf("members of cloud sandboxes: %w", err)
		}
		out[id] = append(out[id], m)
	}
	return out, rows.Err()
}
