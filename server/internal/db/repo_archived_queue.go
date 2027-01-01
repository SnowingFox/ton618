package db

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// ReasonThreadArchived is why a message that waited in an archived thread was not delivered.
const ReasonThreadArchived = "The thread was archived before it read this"

// UndeliveredMessages is what an archived thread had not read.
type UndeliveredMessages struct {
	ThreadID string
	// Messages were written by somebody: a person, another thread, a chat, a comment on an issue.
	Messages []protocol.QueuedMessage
	// Changed: something left the queue, also what the server itself had put there.
	Changed bool
}

// SettleArchivedQueue takes the waiting messages out of an archived thread, all or nothing (TON-645). Each thread that sent one
// gets it back as a note for its next turn. What a person or a chat wrote stays in the thread with the reason, and never
// starts. The rest ends with the reason. It holds the thread's row, as every turn start and every change of the archive does:
// a message is delivered or comes back, never both, and a thread that was brought back before keeps its queue.
func (d *DB) SettleArchivedQueue(ctx context.Context, threadID string) (out UndeliveredMessages, err error) {
	err = pgx.BeginFunc(ctx, d.pool, func(tx pgx.Tx) error {
		out = UndeliveredMessages{ThreadID: threadID}
		// The senders first, as a deletion of a captain locks it before its crew. A message of one that is not among them came
		// in just now and is left for the next round.
		rows, err := tx.Query(ctx, `SELECT id FROM threads WHERE id IN (
				SELECT source->>'threadId' FROM thread_queued_messages WHERE thread_id = $1 AND source->>'kind' = 'thread'
				UNION SELECT source->>'threadId' FROM thread_notes WHERE thread_id = $1 AND read_at IS NULL AND source->>'kind' = 'thread')
			ORDER BY id FOR KEY SHARE`, threadID)
		if err != nil {
			return fmt.Errorf("lock the senders of waiting messages: %w", err)
		}
		senders, err := pgx.CollectRows(rows, pgx.RowTo[string])
		if err != nil {
			return fmt.Errorf("lock the senders of waiting messages: %w", err)
		}
		var archived bool
		var code string
		err = tx.QueryRow(ctx, `SELECT archived, COALESCE(NULLIF(code, ''), id) FROM threads WHERE id = $1 FOR NO KEY UPDATE`, threadID).Scan(&archived, &code)
		if errors.Is(err, pgx.ErrNoRows) || (err == nil && !archived) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("lock an archived thread: %w", err)
		}
		waiting, err := collectMessages(tx.Query(ctx, `SELECT `+queuedMessageCols+` FROM thread_queued_messages WHERE thread_id = $1 AND start_error = '' AND `+fromKnownSender+` ORDER BY created_at, id FOR UPDATE`, threadID, senders))
		if err != nil {
			return fmt.Errorf("read the queue of an archived thread: %w", err)
		}
		rows, err = tx.Query(ctx, `DELETE FROM thread_notes n WHERE n.thread_id = $1 AND `+asksToBeRead+` AND `+freeNote+` AND `+fromKnownSender+` RETURNING `+noteCols+`, `+forOwnerNote+`, n.due_at IS NOT NULL`, threadID, senders)
		if err != nil {
			return fmt.Errorf("take the notes of an archived thread: %w", err)
		}
		notes, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (n TakenNote, err error) {
			n.QueuedMessage, err = scanQueuedMessage(rowWithMore{row, []any{&n.ForOwner, &n.Due}})
			return n, err
		})
		if err != nil {
			return fmt.Errorf("take the notes of an archived thread: %w", err)
		}
		var kept, gone, news []string
		for _, q := range waiting {
			switch {
			case q.Source.FromPerson():
				kept = append(kept, q.ID)
				continue
			case q.Source.Kind == protocol.MessageSourceCrewUpdate:
				news = append(news, q.ID)
			}
			gone = append(gone, q.ID)
		}
		if _, err := tx.Exec(ctx, `UPDATE thread_queued_messages SET start_error = $2, held = FALSE, after_cut = '' WHERE id = ANY($1)`, kept, ReasonThreadArchived); err != nil {
			return fmt.Errorf("keep messages of people: %w", err)
		}
		// Nobody says news of crew again: a captain that is brought back reads it with its next turn.
		if _, err := tx.Exec(ctx, `INSERT INTO thread_notes (id, thread_id, workspace_id, user_id, message, attachments, source, caused_by, caused_via, caused_directly, created_at)
			SELECT id, thread_id, workspace_id, user_id, message, attachments, source, caused_by, caused_via, caused_directly, created_at FROM thread_queued_messages WHERE id = ANY($1)
			ON CONFLICT (id) DO UPDATE SET read_at = NULL, due_at = NULL, turn_id = ''`, news); err != nil {
			return fmt.Errorf("keep news of crew: %w", err)
		}
		if len(gone) > 0 {
			if _, err := dropQueued(ctx, tx, "skipped", ReasonThreadArchived, `thread_id = $1 AND id = ANY($2)`, threadID, gone); err != nil {
				return err
			}
		}
		out.Changed = len(waiting)+len(notes) > 0
		for _, n := range notes {
			if err := giveBack(ctx, tx, n, code); err != nil {
				return err
			}
			out.Messages = append(out.Messages, n.QueuedMessage)
		}
		for _, q := range waiting {
			if q.Source != nil && q.Source.Kind == protocol.MessageSourceThread {
				if err := giveBack(ctx, tx, TakenNote{QueuedMessage: q}, code); err != nil {
					return err
				}
			}
			if q.Source.FromPerson() || q.Source.Kind == protocol.MessageSourceThread || q.Source.Kind == protocol.MessageSourceIssueComment {
				out.Messages = append(out.Messages, q)
			}
		}
		return nil
	})
	if err != nil {
		return UndeliveredMessages{ThreadID: threadID}, err
	}
	return out, nil
}

// asksToBeRead: a thread sent the note n and believes that it is read: it waits for others to come along, could not start a turn,
// or its turn ended before the agent had it. A one-way message asks for nothing and stays, and so does one that came back.
const asksToBeRead = `n.source->>'kind' = 'thread' AND COALESCE(n.source->>'noReply', '') <> 'true'`

// fromKnownSender: the message is not from a thread, or from one of $2, or from one that is gone.
const fromKnownSender = `(COALESCE(source->>'kind', '') <> 'thread' OR source->>'threadId' = ANY($2) OR NOT EXISTS (SELECT 1 FROM threads s WHERE s.id = source->>'threadId'))`

// collectMessages scans rows of queuedMessageCols or noteCols.
func collectMessages(rows pgx.Rows, err error) ([]protocol.QueuedMessage, error) {
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (protocol.QueuedMessage, error) { return scanQueuedMessage(r) })
}

// giveBack stores q as a note for the thread that sent it, unless that one is gone. It starts no turn. archived is the code of
// the thread that did not read it: its title can have changed since, to one that the sender may not see.
func giveBack(ctx context.Context, tx pgx.Tx, q TakenNote, archived string) error {
	src := &protocol.MessageSource{Kind: protocol.MessageSourceThread, ThreadID: q.ThreadID, ThreadCode: archived, NoReply: true}
	text := strings.TrimSpace(q.Message)
	if strings.HasPrefix(text, "[message from ") { // the line that said who it is from: the one who reads it now
		_, text, _ = strings.Cut(text, "\n")
	}
	lines := strings.Split(strings.TrimSpace(text), "\n")
	for len(lines) > 1 && strings.HasPrefix(lines[len(lines)-1], "[ton618: ") { // why it waited there, for its reader
		lines = lines[:len(lines)-1]
	}
	message := "[message from " + archived + "]\n" + ReasonThreadArchived + ", so your message was not delivered:\n\n> " + strings.Join(lines, "\n> ")
	files := 0
	for _, att := range q.Attachments { // the others are mentions in the text
		if slices.Contains([]string{"file", "image", "quote", "drive"}, att.Kind) {
			files++
		}
	}
	if files > 0 {
		message += fmt.Sprintf("\n\nIts attachments (%d) were not delivered either.", files)
	}
	raw, err := json.Marshal(src)
	if err != nil {
		return fmt.Errorf("marshal source: %w", err)
	}
	// In a captain that another person had write this, its owner reads it with a message of their own (TON-499). One that waited
	// for the owner of the archived captain names that owner, so it goes by who caused it.
	person := strings.TrimSpace(q.SenderUserID)
	if by := strings.TrimSpace(q.CausedBy); q.ForOwner && by != "" {
		person = by
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO thread_notes (id, thread_id, workspace_id, user_id, message, source, caused_by, caused_via, caused_directly, for_owner)
		SELECT $1, t.id, t.workspace_id, CASE WHEN o.other THEN t.created_by_user_id ELSE $3 END, $4, $5::jsonb || CASE WHEN t.is_captain THEN '{"report":"routine"}'::jsonb ELSE '{}'::jsonb END,
			$6, $7, FALSE, o.other
		FROM threads t, LATERAL (SELECT t.is_captain AND t.captain_kind <> 'workstream' AND COALESCE(t.created_by_user_id, '') <> '' AND ($8 OR $3 NOT IN ('', t.created_by_user_id)) AS other) o
		WHERE t.id = $2`,
		uuid.NewString(), q.Source.ThreadID, person, message, raw, q.CausedBy, string(q.CausedVia), q.ForOwner); err != nil {
		return fmt.Errorf("give a message back to its sender: %w", err)
	}
	return nil
}

// ArchivedThreadsWithMessages lists threads that were archived longer than after ago and where something still waits: archived
// by a server without SettleArchivedQueue, by one that stopped in between, or written to since. Until then, whoever archives
// the thread settles it and hears how many messages there were.
func (d *DB) ArchivedThreadsWithMessages(ctx context.Context, after time.Duration) ([]string, error) {
	rows, err := d.pool.Query(ctx, `
		SELECT t.id FROM (
			SELECT q.thread_id FROM thread_queued_messages q WHERE q.start_error = ''
			UNION SELECT n.thread_id FROM thread_notes n WHERE `+asksToBeRead+` AND `+freeNote+`
		) w JOIN threads t ON t.id = w.thread_id
		WHERE t.archived AND t.updated_at < clock_timestamp() - make_interval(secs => $1) ORDER BY t.id LIMIT 50`, after.Seconds())
	if err != nil {
		return nil, fmt.Errorf("list archived threads with messages: %w", err)
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return nil, fmt.Errorf("list archived threads with messages: %w", err)
	}
	return ids, nil
}
