package db

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// SetThreadEditors replaces the users with edit access to thread id (TON-116). It touches only
// editor_user_ids, so a concurrent UpdateThread of other columns cannot undo it.
func (d *DB) SetThreadEditors(ctx context.Context, id string, editorUserIDs []string) (protocol.Thread, error) {
	t, err := scanThread(d.pool.QueryRow(ctx, `
		UPDATE threads SET editor_user_ids = $2, updated_at = $3
		WHERE id = $1
		RETURNING `+threadSelectCols, id, NormalizeEditorUserIDs(editorUserIDs, ""), time.Now().UTC()))
	if err != nil {
		return protocol.Thread{}, mapNotFound(err)
	}
	return t, nil
}

// CountSideThreads counts parentID's side threads (TON-163).
func (d *DB) CountSideThreads(ctx context.Context, parentID string) (int, error) {
	var n int
	if err := d.pool.QueryRow(ctx, `SELECT COUNT(*) FROM threads WHERE parent_thread_id = $1`, parentID).Scan(&n); err != nil {
		return 0, fmt.Errorf("count side threads: %w", err)
	}
	return n, nil
}

// GetThreadMachineID is the machine a thread was created on (threads.machine_id), "" if none.
func (d *DB) GetThreadMachineID(ctx context.Context, threadID string) (string, error) {
	var mid string
	if err := d.pool.QueryRow(ctx, `SELECT machine_id FROM threads WHERE id = $1`, threadID).Scan(&mid); err != nil {
		return "", mapNotFound(err)
	}
	return mid, nil
}

// SyncSideThreadSharing gives parent's side threads (TON-163) the parent's sharing: its
// visibility, and edit access for the parent's creator and editors. Access checks already follow
// the parent; this keeps the stored columns (realtime audiences, lists) in step after a change.
// Returns the side threads' ids, also when one of them could not be updated.
func (d *DB) SyncSideThreadSharing(ctx context.Context, parent protocol.Thread) ([]string, error) {
	rows, err := d.pool.Query(ctx, `SELECT id, COALESCE(created_by_user_id, '') FROM threads WHERE parent_thread_id = $1`, parent.ID)
	if err != nil {
		return nil, fmt.Errorf("list side threads: %w", err)
	}
	type side struct{ id, creator string }
	var sides []side
	for rows.Next() {
		var sd side
		if err := rows.Scan(&sd.id, &sd.creator); err != nil {
			rows.Close()
			return nil, fmt.Errorf("scan side thread: %w", err)
		}
		sides = append(sides, sd)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	ids := make([]string, 0, len(sides))
	for _, sd := range sides {
		ids = append(ids, sd.id)
	}
	visibility := parent.Visibility
	if visibility != "private" {
		visibility = "workspace"
	}
	for _, sd := range sides {
		editors := NormalizeEditorUserIDs(append([]string{parent.CreatedByUserID}, parent.EditorUserIDs...), sd.creator)
		if _, err := d.pool.Exec(ctx, `UPDATE threads SET visibility = $2, editor_user_ids = $3, updated_at = $4 WHERE id = $1`,
			sd.id, visibility, editors, time.Now().UTC()); err != nil {
			return ids, fmt.Errorf("sync side thread sharing: %w", err)
		}
	}
	return ids, nil
}

// SyncSideThreadRuntime keeps parent's side threads on the parent's runtime after the parent
// moves between Cloud and a device (TON-217): target, machine, cwd, branch, worktree, and clears
// target-local harness sessions that lived on the old runtime.
func (d *DB) SyncSideThreadRuntime(ctx context.Context, parent protocol.Thread, machineID string) ([]protocol.Thread, error) {
	now := time.Now().UTC()
	branch := parent.Branch
	if !IsCloudTargetID(parent.TargetID) && strings.TrimSpace(parent.WorktreePath) == "" {
		branch = ""
	}
	rows, err := d.pool.Query(ctx, `
		UPDATE threads
		SET target_id = $2,
		    machine_id = $3,
		    cwd = $4,
		    branch = $5,
		    worktree_path = $6,
		    harness_session_id = '',
		    resume_session_at = '',
		    updated_at = $7
		WHERE parent_thread_id = $1 AND workspace_id = $8
		RETURNING `+threadSelectCols,
		parent.ID, parent.TargetID, machineID, parent.Cwd, branch, parent.WorktreePath, now, parent.WorkspaceID)
	if err != nil {
		return nil, fmt.Errorf("sync side thread runtime: %w", err)
	}
	defer rows.Close()
	var out []protocol.Thread
	for rows.Next() {
		t, err := scanThread(rows)
		if err != nil {
			return nil, fmt.Errorf("scan synced side thread: %w", err)
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// NormalizeEditorUserIDs trims, dedupes and sorts editor ids, dropping empties and the creator
// (who always has edit access). Never nil: the column is NOT NULL.
func NormalizeEditorUserIDs(ids []string, creatorUserID string) []string {
	creatorUserID = strings.TrimSpace(creatorUserID)
	out := make([]string, 0, len(ids))
	seen := make(map[string]bool, len(ids))
	for _, id := range ids {
		id = strings.TrimSpace(id)
		if id == "" || id == creatorUserID || seen[id] {
			continue
		}
		seen[id] = true
		out = append(out, id)
	}
	sort.Strings(out)
	return out
}

// SetThreadCaptain assigns or clears captain_id on a thread and returns the updated thread.
func (d *DB) SetThreadCaptain(ctx context.Context, threadID, captainID string) (protocol.Thread, error) {
	now := time.Now().UTC()
	t, err := scanThread(d.pool.QueryRow(ctx, `
		UPDATE threads
		SET captain_id = $2, updated_at = $3
		WHERE id = $1
		RETURNING `+threadSelectCols+`
	`, threadID, nullableString(captainID), now))
	if err != nil {
		return protocol.Thread{}, mapNotFound(err)
	}
	return t, nil
}

// CountActiveCrew counts a bot's crew threads that are working or waiting on the owner
// (running or awaiting_*); idle, error and archived crew do not count.
func (d *DB) CountActiveCrew(ctx context.Context, workspaceID, botID, excludeThreadID string) (int, error) {
	if workspaceID == "" {
		workspaceID = DefaultWorkspaceID
	}
	var n int
	if err := d.pool.QueryRow(ctx, `
		SELECT COUNT(*) FROM threads
		WHERE workspace_id = $1 AND captain_id = $2 AND archived = FALSE AND id <> $3
			AND status IN ('running', 'awaiting_approval', 'awaiting_question', 'awaiting_plan')
	`, workspaceID, botID, excludeThreadID).Scan(&n); err != nil {
		return 0, fmt.Errorf("count active crew: %w", err)
	}
	return n, nil
}

// CrewAtWork is a crew thread that runs a turn, and the person that turn acts for ("" = not known).
type CrewAtWork struct{ ThreadID, ActsFor string }

// CrewAtWork returns every crew thread that runs a turn and reports to botID: a captain, or an integration thread
// for the crew it started. Never a page of them: "nobody works any more" must be true (TON-357).
func (d *DB) CrewAtWork(ctx context.Context, botID string) ([]CrewAtWork, error) {
	rows, err := d.pool.Query(ctx, `
		SELECT c.id, COALESCE(NULLIF(r.caused_by, ''), r.user_id, c.created_by_user_id, '') FROM threads c
		LEFT JOIN turns r ON r.id = c.last_turn_id
		LEFT JOIN threads o ON o.id = c.origin_thread_id AND NOT o.archived AND o.integration_bot_id = c.captain_id
		WHERE c.captain_id = (SELECT CASE WHEN is_captain THEN id ELSE integration_bot_id END FROM threads WHERE id = $1)
			AND COALESCE(o.id, c.captain_id) = $1 AND NOT c.is_captain AND NOT c.archived AND c.parent_thread_id IS NULL
			AND c.status IN ('running', 'awaiting_approval', 'awaiting_question')`, botID)
	if err != nil {
		return nil, fmt.Errorf("list crew at work: %w", err)
	}
	crew, err := pgx.CollectRows(rows, pgx.RowToStructByPos[CrewAtWork])
	if err != nil {
		return nil, fmt.Errorf("list crew at work: %w", err)
	}
	return crew, nil
}

// ArchiveCrew archives every non-archived crew thread of a bot (captain_id is kept, so the
// crew stay the bot's and out of the owner's own thread list) and returns the archived threads.
func (d *DB) ArchiveCrew(ctx context.Context, workspaceID, botID string) ([]protocol.Thread, error) {
	if workspaceID == "" {
		workspaceID = DefaultWorkspaceID
	}
	rows, err := d.pool.Query(ctx, `
		UPDATE threads
		SET archived = TRUE, status = 'archived', updated_at = $3
		WHERE workspace_id = $1 AND captain_id = $2 AND archived = FALSE
		RETURNING `+threadSelectCols, workspaceID, botID, time.Now().UTC())
	if err != nil {
		return nil, fmt.Errorf("archive crew: %w", err)
	}
	defer rows.Close()
	out := make([]protocol.Thread, 0)
	for rows.Next() {
		t, err := scanThread(rows)
		if err != nil {
			return nil, fmt.Errorf("scan archived crew: %w", err)
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// SetThreadBotHome records a bot's home folder (absolute path on its target) without touching
// other columns, so it never races a concurrent UpdateThread.
func (d *DB) SetThreadBotHome(ctx context.Context, threadID, home string) error {
	ct, err := d.pool.Exec(ctx, `UPDATE threads SET bot_home = $2, updated_at = $3 WHERE id = $1`, threadID, home, time.Now().UTC())
	if err != nil {
		return fmt.Errorf("set thread bot home: %w", err)
	}
	if ct.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}
