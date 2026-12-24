package db

import (
	"context"
	"slices"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

type WorkstreamSharingChange struct {
	Before, After protocol.Thread
}

// ChangeWorkstreamMembers serializes removals on the room. A replacement
// validated against stale members must be retried, whereas a leave removes
// just that member from the locked list. Crew, including archived crew, and
// their side threads change in the same commit or all roll back for retry.
func (d *DB) ChangeWorkstreamMembers(ctx context.Context, expected protocol.Thread, editors []string, leaving string) ([]WorkstreamSharingChange, bool, error) {
	tx, err := d.pool.Begin(ctx)
	if err != nil {
		return nil, false, err
	}
	defer tx.Rollback(ctx)
	room, err := scanThread(tx.QueryRow(ctx, `SELECT `+threadSelectCols+` FROM threads
 WHERE id=$1 AND workspace_id=$2 AND is_captain AND captain_kind='workstream' FOR UPDATE`, expected.ID, expected.WorkspaceID))
	if err != nil {
		return nil, false, mapNotFound(err)
	}
	if room.CreatedByUserID != expected.CreatedByUserID || room.CreatedByUserID == "" {
		return nil, false, ErrConflict
	}
	if leaving != "" {
		if leaving == room.CreatedByUserID {
			return nil, false, ErrConflict
		}
		editors = slices.DeleteFunc(slices.Clone(room.EditorUserIDs), func(id string) bool { return id == leaving })
	} else if !slices.Equal(room.EditorUserIDs, expected.EditorUserIDs) {
		return nil, false, ErrConflict
	}
	editors = NormalizeEditorUserIDs(editors, room.CreatedByUserID)
	removed := make([]string, 0)
	for _, id := range room.EditorUserIDs {
		if !slices.Contains(editors, id) {
			removed = append(removed, id)
		}
	}
	// Lock the whole crew before writing. No fleet pagination or archived filter.
	rows, err := tx.Query(ctx, `SELECT `+threadSelectCols+` FROM threads
 WHERE workspace_id=$1 AND id<>$2 AND (captain_id=$2 OR parent_thread_id=$2 OR parent_thread_id IN
   (SELECT id FROM threads WHERE captain_id=$2 AND workspace_id=$1))
 ORDER BY id FOR UPDATE`, room.WorkspaceID, room.ID)
	if err != nil {
		return nil, false, err
	}
	threads := []protocol.Thread{room}
	for rows.Next() {
		th, err := scanThread(rows)
		if err != nil {
			rows.Close()
			return nil, false, err
		}
		threads = append(threads, th)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, false, err
	}

	members := append([]string{room.CreatedByUserID}, editors...)
	changes := make([]WorkstreamSharingChange, 0, len(threads))
	for _, th := range threads {
		owner := th.CreatedByUserID
		if owner == "" || slices.Contains(removed, owner) {
			owner = room.CreatedByUserID
		}
		next := NormalizeEditorUserIDs(members, owner)
		visibility := th.Visibility
		if room.Visibility == "private" {
			visibility = "private"
		}
		if th.ID != room.ID && owner == th.CreatedByUserID && slices.Equal(th.EditorUserIDs, next) && th.Visibility == visibility {
			continue
		}
		updated, err := scanThread(tx.QueryRow(ctx, `UPDATE threads SET created_by_user_id=$2,
   editor_user_ids=$3, visibility=$4, updated_at=now() WHERE id=$1 RETURNING `+threadSelectCols, th.ID, owner, next, visibility))
		if err != nil {
			return nil, false, err
		}
		changes = append(changes, WorkstreamSharingChange{Before: th, After: updated})
	}
	result, err := tx.Exec(ctx, `DELETE FROM thread_queued_messages WHERE workspace_id=$1 AND thread_id=$2 AND user_id=ANY($3)`, room.WorkspaceID, room.ID, removed)
	if err != nil {
		return nil, false, err
	}
	if err := dropUserNotes(ctx, tx, room.WorkspaceID, room.ID, removed); err != nil {
		return nil, false, err
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, false, err
	}
	return changes, result.RowsAffected() > 0, nil
}
