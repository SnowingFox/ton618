package db

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// A thread is there, and others see it, before its first message is in. When that message can't be stored the thread is
// taken back as if it had never been, or it stays (TON-543).

// ErrThreadInUse: somebody has used the thread that was to be taken back.
var ErrThreadInUse = errors.New("the thread is in use")

// UploadSavedFromChat is the note of a file that a chat upload put into a captain's Drive.
const UploadSavedFromChat = "Saved from chat upload"

// IssueLinkUndo is what LinkIssueToNewThread changed, for TakeBackThread.
type IssueLinkUndo struct {
	issueID string
	// before and after are the issue around the change, both read while it was locked. at is when it was made. Without a
	// change of the issue (it only got a link) they are empty.
	before, after protocol.Issue
	at            time.Time
}

// LinkIssueToNewThread makes threadID the assignee of an issue, starts an issue that is still to do, and gives one without a
// captain to captainID. An issue that can't be changed only gets a link. issue is nil then.
func (d *DB) LinkIssueToNewThread(ctx context.Context, workspaceID, issueID, threadID, captainID string) (issue *protocol.Issue, undo *IssueLinkUndo) {
	undo = &IssueLinkUndo{issueID: issueID}
	var before protocol.Issue
	after, err := d.UpdateIssueWith(ctx, workspaceID, issueID, func(cur protocol.Issue) IssuePatch {
		before = cur
		p := IssuePatch{AssignedThreadID: &threadID}
		if cur.Status == protocol.IssueStatusTodo {
			inProgress := protocol.IssueStatusInProgress
			p.Status = &inProgress
		}
		if captainID != "" && cur.CaptainID == "" {
			p.CaptainID = &captainID
		}
		return p
	})
	if err != nil {
		_, _ = d.AddIssueLink(ctx, protocol.IssueLink{IssueID: issueID, Kind: protocol.IssueLinkThread, ThreadID: threadID})
		return nil, undo
	}
	if at, err := time.Parse(time.RFC3339Nano, after.UpdatedAt); err == nil {
		undo.before, undo.after, undo.at = before, after, at
	}
	return &after, undo
}

// TakeBackThread deletes a thread whose creation failed after it was stored. Its uploads belong to those who made them again,
// and the issue it was linked to is as it was, except for what others have changed since. It is refused with ErrThreadInUse
// once anything was written, started or kept there. The thread is locked for that question and until it is gone: a message
// or a turn takes the same lock, and every row that refers to a thread needs it too, so nothing can come in between. Several
// deletions around one issue can wait for each other. The database then stops one of them, and this one starts again.
func (d *DB) TakeBackThread(ctx context.Context, id string, link *IssueLinkUndo) (gone ThreadDeletion, err error) {
	for range 3 {
		var pg *pgconn.PgError
		if gone, err = d.takeBackThread(ctx, id, link); !errors.As(err, &pg) || pg.Code != pgCodeDeadlockDetected {
			break
		}
	}
	return gone, err
}

func (d *DB) takeBackThread(ctx context.Context, id string, link *IssueLinkUndo) (ThreadDeletion, error) {
	restored := false
	gone, err := d.deleteThreadTree(ctx, id, &treeGuard{
		first: func(tx pgx.Tx) error {
			if link == nil {
				return nil
			}
			// Before any thread, as everybody does who changes an issue and names a thread in it. A trigger needs the parent
			// of a changed issue, after the issue itself.
			if _, err := tx.Exec(ctx, `SELECT 1 FROM issues WHERE id = $1 FOR UPDATE`, link.issueID); err != nil {
				return err
			}
			_, err := tx.Exec(ctx, `SELECT 1 FROM issues WHERE id = (SELECT parent_issue_id FROM issues WHERE id = $1) FOR SHARE`, link.issueID)
			return err
		},
		locked: func(tx pgx.Tx, tree []string) (err error) {
			if len(tree) > 1 {
				return ErrThreadInUse
			}
			if restored, err = link.undoTx(ctx, tx, id); err != nil {
				return err
			}
			if err := refuseUsedThreadTx(ctx, tx, id); err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, `UPDATE uploaded_attachments SET thread_id = NULL, attached_at = NULL WHERE thread_id = $1`, id); err != nil {
				return fmt.Errorf("give uploads of a thread back: %w", err)
			}
			return nil
		},
	}, nil)
	if err == nil && restored {
		d.markIssueFlowsDirty(link.issueID, link.after.Status, link.before.Status)
	}
	return gone, err
}

// undoTx puts back what the link changed and nobody has changed since, and takes its lines out of the issue's history: they
// name the thread, which may be private, and the issue is everybody's again. status reports whether the status went back.
func (l *IssueLinkUndo) undoTx(ctx context.Context, tx pgx.Tx, threadID string) (status bool, err error) {
	if l == nil {
		return false, nil
	}
	if l.at.IsZero() {
		_, err := tx.Exec(ctx, `DELETE FROM issue_events WHERE issue_id = $1 AND kind = 'linked' AND data->>'threadId' = $2`, l.issueID, threadID)
		return false, err
	}
	var private, wrote, moved bool
	err = tx.QueryRow(ctx, `SELECT visibility = 'private', EXISTS (SELECT 1 FROM issue_events WHERE issue_id = $2 AND created_at > $3
			AND kind IN ('commented', 'asked', 'answered', 'skipped', 'title_changed', 'description_edited')),
		EXISTS (SELECT 1 FROM issue_events WHERE issue_id = $2 AND kind = 'status_changed' AND created_at >= $3 + interval '20 microseconds')
		FROM threads WHERE id = $1`, threadID, l.issueID, l.at).Scan(&private, &wrote, &moved)
	if err != nil {
		return false, fmt.Errorf("look at an issue of a new thread: %w", err)
	}
	if private && wrote {
		return false, ErrThreadInUse // written for those who see the thread, not for the whole workspace
	}
	cur, err := scanIssue(tx.QueryRow(ctx, `SELECT `+issueSelectCols+` FROM issues WHERE id = $1`, l.issueID))
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil // deleted meanwhile
	} else if err != nil {
		return false, fmt.Errorf("read the issue of a new thread: %w", err)
	}
	assigned, captain, st := cur.AssignedThreadID, cur.CaptainID, cur.Status
	if assigned == threadID {
		assigned = l.before.AssignedThreadID
	}
	if l.before.CaptainID != l.after.CaptainID && captain == l.after.CaptainID {
		captain = l.before.CaptainID
	}
	if l.before.Status != l.after.Status && st == l.after.Status && !moved {
		st, status = l.before.Status, true
	}
	// The former thread can be on its way out: the lock waits for that, and a thread that is gone then is none (TON-571).
	if _, err := tx.Exec(ctx, `UPDATE issues SET assigned_thread_id = (SELECT id FROM threads WHERE id = $2 FOR KEY SHARE), captain_id = $3, status = $4, updated_at = $5 WHERE id = $1`,
		l.issueID, strings.TrimSpace(assigned), nullableString(captain), string(st), time.Now().UTC()); err != nil {
		return false, fmt.Errorf("undo the link of an issue: %w", err)
	}
	// The events of one change follow each other by a microsecond (issueEventWriter).
	if _, err := tx.Exec(ctx, `DELETE FROM issue_events WHERE issue_id = $1 AND created_at >= $2 AND created_at < $2 + interval '20 microseconds'
		AND (kind = 'assignee_changed' OR (kind = 'status_changed' AND $3))`, l.issueID, l.at, status); err != nil {
		return false, fmt.Errorf("undo the history of a link: %w", err)
	}
	return status, nil
}

// refuseUsedThreadTx looks for anything that somebody has put into a new thread, or that still points to it. What its own
// creation made is not among it.
func refuseUsedThreadTx(ctx context.Context, tx pgx.Tx, id string) error {
	var used bool
	err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM turns WHERE thread_id = $1)
		OR EXISTS (SELECT 1 FROM thread_queued_messages WHERE thread_id = $1)
		OR EXISTS (SELECT 1 FROM thread_notes WHERE thread_id = $1)
		OR EXISTS (SELECT 1 FROM thread_wakeups WHERE thread_id = $1)
		OR EXISTS (SELECT 1 FROM threads WHERE captain_id = $1)
		OR EXISTS (SELECT 1 FROM issues WHERE $1 IN (assigned_thread_id, captain_id, workstream_id))
		OR EXISTS (SELECT 1 FROM issue_events e JOIN issue_links l ON l.issue_id = e.issue_id AND l.thread_id = $1
			WHERE $1 IN (e.from_value, e.to_value, e.data->>'threadId'))
		OR EXISTS (SELECT 1 FROM automations WHERE $1 IN (captain_id, standing_thread_id))
		OR EXISTS (SELECT 1 FROM connectors WHERE bot_id = $1)
		OR EXISTS (SELECT 1 FROM chat_bindings WHERE thread_id = $1)
		OR EXISTS (SELECT 1 FROM outcomes WHERE captain_id = $1)
		OR EXISTS (SELECT 1 FROM flows WHERE captain_id = $1)
		OR EXISTS (SELECT 1 FROM captain_memories WHERE captain_id = $1)
		OR EXISTS (SELECT 1 FROM drive_entry_versions WHERE captain_id = $1 AND note <> $2)`, id, UploadSavedFromChat).Scan(&used)
	if err != nil {
		return fmt.Errorf("look for use of a new thread: %w", err)
	}
	if used {
		return ErrThreadInUse
	}
	return nil
}
