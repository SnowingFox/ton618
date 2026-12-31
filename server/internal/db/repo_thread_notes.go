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

// Notes are messages that a thread reads with its next turn (TON-471, table thread_notes).

const (
	// MaxNotesPerThread bounds what waits for one thread.
	MaxNotesPerThread = 500
	// maxNotesPerTurn is how many of them one turn reads. The rest waits for the one after it.
	maxNotesPerTurn = 50
	noteKeptFor     = 90 * 24 * time.Hour
)

// Note is a message for a thread's next turn.
type Note struct {
	ThreadID, WorkspaceID string
	UserID                string // the person the sending agent acts for ("" = the server)
	CausedBy              string // TurnRecord.CausedBy of the turn it starts, if it starts one
	CausedVia             protocol.SignIn
	CausedDirectly        bool
	ForOwner              bool // another person set it off: it waits for a message that its owner writes
	Message               string
	Attachments           []protocol.TurnAttachment
	Source                *protocol.MessageSource
	// CrewThreadID: it takes the place of an older update about this crew that nobody has read ("" = of none).
	CrewThreadID string
	// Wakes: it starts a turn of its own when none has started Within the first one that waits.
	Wakes  bool
	Within time.Duration
}

// NoteFacts say whose doing a note is, for whoever decides which turn may read it.
type NoteFacts struct {
	Cause      protocol.Cause
	ServerText protocol.ServerText
	NoOthers   bool // MessageSource.NoOthers
	ForOwner   bool
	Due        bool // it starts a turn of its own soon, if none takes it before
}

// TakenNote is a note that a turn has claimed.
type TakenNote struct {
	protocol.QueuedMessage
	ForOwner, Due bool
}

// Facts are the facts of the note.
func (n TakenNote) Facts() NoteFacts {
	f := NoteFacts{Cause: n.Cause(), ForOwner: n.ForOwner, Due: n.Due}
	if n.Source != nil {
		f.ServerText, f.NoOthers = n.Source.ServerText, n.Source.NoOthers
	}
	return f
}

// NoteChoice says which of the waiting notes a turn takes. The zero value: the oldest ones.
type NoteChoice struct {
	Stays func(NoteFacts) bool // it leaves these behind
	First func(NoteFacts) bool // these come before the others when there are more than one turn takes
}

// of picks from notes, oldest first, at most maxNotesPerTurn, and keeps their order.
func (c NoteChoice) of(notes []TakenNote) []TakenNote {
	if c.Stays != nil {
		notes = slices.DeleteFunc(notes, func(n TakenNote) bool { return c.Stays(n.Facts()) })
	}
	if len(notes) <= maxNotesPerTurn || c.First == nil {
		return notes[:min(len(notes), maxNotesPerTurn)]
	}
	first := 0
	for _, n := range notes {
		if first < maxNotesPerTurn && c.First(n.Facts()) {
			first++
		}
	}
	others := maxNotesPerTurn - first
	return slices.DeleteFunc(notes, func(n TakenNote) bool {
		left := &others
		if c.First(n.Facts()) {
			left = &first
		}
		*left--
		return *left < 0
	})
}

// rowWithMore reads more columns behind those of a message.
type rowWithMore struct {
	pgx.CollectableRow
	more []any
}

func (r rowWithMore) Scan(dest ...any) error {
	return r.CollectableRow.Scan(append(dest, r.more...)...)
}

// WaitedNote is the last line of what another person set off and the owner reads later (TON-499). It is part of a
// query, so it has no quote, % or _ in it.
const WaitedNote = "[ton618: another person set this off, not your owner. So it started no turn and waited for this one.]"

// forOwnerNote: the note waits for a message that its thread's owner writes. A server before migration 126 writes no
// for_owner, also while a new one already runs. Its notes are known by their last line.
const forOwnerNote = `(n.for_owner OR n.message LIKE '%` + WaitedNote + `')`

// nextNotes are the notes that a turn of the thread $1 takes, oldest first, at most $4: see TakeNotes for the acting
// person $2 and the cause $3.
const nextNotes = `thread_notes n WHERE n.thread_id = $1 AND ` + freeNote + ` AND (n.user_id = '' OR $2 = '' OR n.user_id = $2)
	AND ($3::text IS NULL OR (n.caused_by = $3 AND NOT ` + forOwnerNote + `)) ORDER BY n.seq LIMIT $4`

// freeNote: nobody has read the note, and no running turn has claimed it.
const freeNote = `n.read_at IS NULL AND (n.turn_id = '' OR NOT EXISTS (SELECT 1 FROM turns t WHERE t.id = n.turn_id AND t.status IN ('queued', 'running')))`

// noteCols reads a note as a message.
const noteCols = `n.id, n.thread_id, n.user_id, n.message, n.attachments, n.source, '', NULL::jsonb, n.created_at, FALSE, NULL::jsonb, '', '', n.caused_by, n.caused_via, n.caused_directly`

// PutNote stores a note. Crew updates in its source are delivered by it. ErrCrewUpdateGone: one was already, or a newer
// one about its CrewThreadID waits.
func (d *DB) PutNote(ctx context.Context, n Note) (msg protocol.QueuedMessage, err error) {
	atts := n.Attachments
	if atts == nil {
		atts = []protocol.TurnAttachment{}
	}
	attJSON, err := json.Marshal(atts)
	if err != nil {
		return msg, fmt.Errorf("marshal attachments: %w", err)
	}
	var sourceJSON []byte
	if n.Source != nil && n.Source.Kind != "" {
		if sourceJSON, err = json.Marshal(n.Source); err != nil {
			return msg, fmt.Errorf("marshal source: %w", err)
		}
	}
	outdated := false
	err = pgx.BeginFunc(ctx, d.pool, func(tx pgx.Tx) error {
		if err := lockThread(ctx, tx, n.ThreadID); err != nil {
			return fmt.Errorf("lock the thread of a note: %w", err)
		}
		if n.CrewThreadID != "" {
			var err error
			if outdated, err = replaceCrewNote(ctx, tx, n); err != nil {
				return err
			}
			if outdated {
				return settleCrewUpdates(ctx, tx, n.Source)
			}
		}
		var waiting int // those that start a turn have a limit of their own, or the others could keep them out
		if err := tx.QueryRow(ctx, `SELECT COUNT(*) FROM thread_notes WHERE thread_id = $1 AND read_at IS NULL AND (due_at IS NOT NULL) = $2`, n.ThreadID, n.Wakes).Scan(&waiting); err != nil {
			return fmt.Errorf("count notes: %w", err)
		}
		if waiting >= MaxNotesPerThread {
			return ErrQueueFull
		}
		if err := settleCrewUpdates(ctx, tx, n.Source); err != nil {
			return err
		}
		msg, err = scanQueuedMessage(tx.QueryRow(ctx, `
			INSERT INTO thread_notes AS n (id, thread_id, workspace_id, user_id, message, attachments, source, caused_by, for_owner, caused_via, caused_directly, due_at)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $10, $11, $12, $13, CASE WHEN $8 THEN COALESCE(
				(SELECT MIN(w.due_at) FROM thread_notes w WHERE w.thread_id = $2 AND w.read_at IS NULL AND w.turn_id = ''),
				clock_timestamp() + make_interval(secs => $9)) END)
			RETURNING `+noteCols,
			uuid.NewString(), n.ThreadID, n.WorkspaceID, strings.TrimSpace(n.UserID), n.Message, attJSON, sourceJSON, n.Wakes, n.Within.Seconds(), strings.TrimSpace(n.CausedBy), n.ForOwner, string(n.CausedVia), n.CausedDirectly))
		if err != nil {
			return fmt.Errorf("store note: %w", err)
		}
		return nil
	})
	if err == nil && outdated {
		err = ErrCrewUpdateGone
	}
	return msg, err
}

// waitingCrewNote is a note n that holds one update about the crew thread $2, for the thread $1.
const waitingCrewNote = `n.thread_id = $1 AND n.read_at IS NULL AND n.turn_id = '' AND n.due_at IS NULL
	AND n.source->>'kind' = 'crew_update' AND jsonb_array_length(n.source->'items') = 1 AND n.source->'items'->0->>'threadId' = $2`

// replaceCrewNote removes the waiting update that n takes the place of. outdated: the waiting one is newer. A later
// turn beats an earlier one, and how a turn ended beats what happened on its way.
func replaceCrewNote(ctx context.Context, tx pgx.Tx, n Note) (outdated bool, err error) {
	turnID, ended := "", false
	if n.Source != nil && len(n.Source.Items) > 0 {
		item := n.Source.Items[0]
		if turnID, ended = item.UpdateID, item.UpdateID != ""; !ended {
			turnID = item.TurnID
		}
	}
	err = tx.QueryRow(ctx, `SELECT EXISTS (
		SELECT 1 FROM thread_notes n
		JOIN turns was ON was.id = COALESCE(NULLIF(n.source->'items'->0->>'updateId', ''), n.source->'items'->0->>'turnId')
		JOIN turns now ON now.id = $3
		WHERE `+waitingCrewNote+` AND (was.turn_index > now.turn_index
			OR (was.id = now.id AND COALESCE(n.source->'items'->0->>'updateId', '') <> '' AND NOT $4)))`, n.ThreadID, n.CrewThreadID, turnID, ended).Scan(&outdated)
	if err != nil {
		return false, fmt.Errorf("compare a note: %w", err)
	}
	if outdated {
		return true, nil
	}
	if _, err := tx.Exec(ctx, `DELETE FROM thread_notes n WHERE `+waitingCrewNote, n.ThreadID, n.CrewThreadID); err != nil {
		return false, fmt.Errorf("replace a note: %w", err)
	}
	return false, nil
}

// TakeNotes claims what waits for the thread's turn turnID, oldest first: what the server or an agent of
// actingUser sent. Nobody else's words run with that person's rights (TON-107). cause: the turn started by itself, so it
// takes only what has the same cause ("" = not known) and not what waits for the owner (nil = all, TON-499).
func (d *DB) TakeNotes(ctx context.Context, threadID, turnID, actingUser string, cause *string, choice NoteChoice) (out []TakenNote, err error) {
	most := maxNotesPerTurn
	if choice.Stays != nil || choice.First != nil {
		most = 2 * MaxNotesPerThread // all: the oldest ones must not keep those behind them out
	}
	err = pgx.BeginFunc(ctx, d.pool, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `SELECT `+noteCols+`, `+forOwnerNote+`, n.due_at IS NOT NULL FROM `+nextNotes+` FOR UPDATE SKIP LOCKED`, threadID, strings.TrimSpace(actingUser), cause, most)
		if err != nil {
			return err
		}
		out, err = pgx.CollectRows(rows, func(row pgx.CollectableRow) (n TakenNote, err error) {
			n.QueuedMessage, err = scanQueuedMessage(rowWithMore{row, []any{&n.ForOwner, &n.Due}})
			return n, err
		})
		if err != nil {
			return err
		}
		out = choice.of(out)
		ids := make([]string, len(out))
		for i, n := range out {
			ids[i] = n.ID
		}
		if len(ids) == 0 {
			return nil
		}
		_, err = tx.Exec(ctx, `UPDATE thread_notes SET turn_id = $2 WHERE id = ANY($1)`, ids, turnID)
		return err
	})
	if err != nil {
		return nil, fmt.Errorf("take notes: %w", err)
	}
	return out, nil
}

// NotesRead: turnID claimed these notes, and its agent has them.
func (d *DB) NotesRead(ctx context.Context, threadID, turnID string, ids []string) error {
	if _, err := d.pool.Exec(ctx, `UPDATE thread_notes SET read_at = clock_timestamp() WHERE thread_id = $1 AND turn_id = $2 AND id = ANY($3) AND read_at IS NULL`, threadID, turnID, ids); err != nil {
		return fmt.Errorf("mark notes as read: %w", err)
	}
	return nil
}

// GiveNotesBack: turnID ended before its agent read them. They wait for a turn that starts anyway: one that
// they start would only fail again, or follow right after a Stop. wake: the turn ended well, so what asks to be read starts one.
func (d *DB) GiveNotesBack(ctx context.Context, threadID, turnID string, wake bool) error {
	if _, err := d.pool.Exec(ctx, `UPDATE thread_notes SET turn_id = '', due_at = CASE WHEN $3 AND COALESCE(source->>'noReply', '') <> 'true' THEN clock_timestamp() END
		WHERE thread_id = $1 AND turn_id = $2 AND read_at IS NULL`, threadID, turnID, wake); err != nil {
		return fmt.Errorf("give notes back: %w", err)
	}
	return nil
}

// PutNoteOfTurn stores a message that is on its way into the running turn turnID, as claimed by it. When the turn ends without
// having read it, it waits for a turn that starts anyway (TON-635).
func (d *DB) PutNoteOfTurn(ctx context.Context, id, turnID string, n Note) error {
	atts := n.Attachments
	if atts == nil {
		atts = []protocol.TurnAttachment{}
	}
	attJSON, err := json.Marshal(atts)
	if err != nil {
		return fmt.Errorf("marshal attachments: %w", err)
	}
	sourceJSON, err := json.Marshal(n.Source)
	if err != nil {
		return fmt.Errorf("marshal source: %w", err)
	}
	if _, err := d.pool.Exec(ctx, `
		INSERT INTO thread_notes (id, thread_id, workspace_id, user_id, message, attachments, source, caused_by, caused_via, caused_directly, turn_id, sent_to)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $11)`,
		id, n.ThreadID, n.WorkspaceID, strings.TrimSpace(n.UserID), n.Message, attJSON, sourceJSON, strings.TrimSpace(n.CausedBy), string(n.CausedVia), n.CausedDirectly, turnID); err != nil {
		return fmt.Errorf("store a message for a running turn: %w", err)
	}
	return nil
}

// DropNote removes a note that nobody has read.
func (d *DB) DropNote(ctx context.Context, threadID, id string) error {
	if _, err := d.pool.Exec(ctx, `DELETE FROM thread_notes WHERE thread_id = $1 AND id = $2 AND read_at IS NULL`, threadID, id); err != nil {
		return fmt.Errorf("remove a note: %w", err)
	}
	return nil
}

// GiveSomeBack is GiveNotesBack for these notes only.
func (d *DB) GiveSomeBack(ctx context.Context, threadID, turnID string, ids []string) error {
	if _, err := d.pool.Exec(ctx, `UPDATE thread_notes SET turn_id = '', due_at = NULL WHERE thread_id = $1 AND turn_id = $2 AND id = ANY($3) AND read_at IS NULL`, threadID, turnID, ids); err != nil {
		return fmt.Errorf("give notes back: %w", err)
	}
	return nil
}

// FindNote says what became of a note: it still waits, or the turn that read it. found is false for one that
// started a turn itself: FindQueuedMessage knows it.
func (d *DB) FindNote(ctx context.Context, threadID, id string) (found, waiting bool, turnID string, err error) {
	err = d.pool.QueryRow(ctx, `SELECT read_at IS NULL, turn_id FROM thread_notes WHERE thread_id = $1 AND id = $2 AND (read_at IS NULL OR turn_id <> '')`, threadID, id).Scan(&waiting, &turnID)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, false, "", nil
	}
	if err != nil {
		return false, false, "", fmt.Errorf("find note: %w", err)
	}
	return true, waiting, turnID, nil
}

// ToldLately reports whether every one of these crew turns has sent the thread a message Within the last
// minutes that asked to be read: as a note, as a turn, or into a running turn.
func (d *DB) ToldLately(ctx context.Context, threadID string, crewTurns []string, within time.Duration) (bool, error) {
	var told int
	err := d.pool.QueryRow(ctx, `
		WITH since AS (SELECT clock_timestamp() - make_interval(secs => $3) AS at),
		heard AS (
			SELECT source AS s FROM thread_notes, since WHERE thread_id = $1 AND created_at > since.at
			UNION ALL SELECT source FROM turns, since WHERE thread_id = $1 AND created_at > since.at
			UNION ALL SELECT payload->'source' FROM (SELECT event_type, payload, created_at FROM thread_events WHERE thread_id = $1 ORDER BY seq DESC LIMIT 5000) e, since
				WHERE e.event_type = 'turn_steered' AND e.created_at > since.at)
		SELECT COUNT(DISTINCT s->>'turnId') FROM heard WHERE s->>'kind' = 'thread' AND s->>'turnId' = ANY($2) AND COALESCE(s->>'noReply', '') <> 'true'`,
		threadID, crewTurns, within.Seconds()).Scan(&told)
	if err != nil {
		return false, fmt.Errorf("look for messages of crew: %w", err)
	}
	return told > 0 && told == len(crewTurns), nil
}

// ThreadsWithDueNotes lists the threads whose notes have waited long enough.
func (d *DB) ThreadsWithDueNotes(ctx context.Context) ([]string, error) {
	rows, err := d.pool.Query(ctx, `SELECT n.thread_id FROM thread_notes n JOIN threads th ON th.id = n.thread_id
		WHERE n.due_at <= clock_timestamp() AND NOT th.archived AND `+freeNote+` GROUP BY n.thread_id ORDER BY MIN(n.seq)`)
	if err != nil {
		return nil, fmt.Errorf("list due notes: %w", err)
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return nil, fmt.Errorf("list due notes: %w", err)
	}
	return ids, nil
}

// QueueDueNote moves the oldest due note into the thread's queue, where it becomes a turn that takes the others
// with the same cause along. It does nothing while a message waits there, which starts the turn, or while a turn runs,
// on any server: one that still starts takes them. crewUpdate: it is a crew update or takes one along, so its turn
// counts as a wake (QueuedTurnOptions.CountsAsWake).
func (d *DB) QueueDueNote(ctx context.Context, threadID string) (queued, crewUpdate bool, err error) {
	err = pgx.BeginFunc(ctx, d.pool, func(tx pgx.Tx) error {
		if err := lockThread(ctx, tx, threadID); err != nil {
			return fmt.Errorf("lock the thread of a note: %w", err)
		}
		if err := refuseBusyThread(ctx, tx, threadID); errors.Is(err, ErrThreadBusy) {
			return nil
		} else if err != nil {
			return err
		}
		var id, actingUser, cause string
		err := tx.QueryRow(ctx, `
			UPDATE thread_notes h SET read_at = clock_timestamp(), turn_id = '' FROM threads th WHERE th.id = h.thread_id AND h.id = (
				SELECT n.id FROM thread_notes n WHERE n.thread_id = $1 AND n.due_at <= clock_timestamp() AND `+freeNote+`
					AND NOT EXISTS (SELECT 1 FROM thread_queued_messages q WHERE q.thread_id = $1 AND q.start_error = '' AND q.after_cut = '')
				ORDER BY n.seq LIMIT 1 FOR UPDATE SKIP LOCKED)
			RETURNING h.id, COALESCE(NULLIF(h.user_id, ''), th.created_by_user_id, ''), h.caused_by, COALESCE(h.source->>'kind', '') = 'crew_update'`, threadID).Scan(&id, &actingUser, &cause, &crewUpdate)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("take a due note: %w", err)
		}
		if !crewUpdate {
			if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM (SELECT n.source FROM `+nextNotes+`) next WHERE next.source->>'kind' = 'crew_update')`,
				threadID, actingUser, cause, maxNotesPerTurn).Scan(&crewUpdate); err != nil {
				return fmt.Errorf("look for crew updates: %w", err)
			}
		}
		options, err := queuedOptionsJSON(&protocol.QueuedTurnOptions{AutoWake: true, CountsAsWake: crewUpdate})
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `
			INSERT INTO thread_queued_messages (id, thread_id, workspace_id, user_id, message, attachments, source, intent, created_at, held, options, caused_by, caused_via, caused_directly)
			SELECT id, thread_id, workspace_id, user_id, message, attachments, source, '', clock_timestamp(), FALSE, $2, caused_by, caused_via, caused_directly FROM thread_notes WHERE id = $1`, id, options); err != nil {
			return fmt.Errorf("queue a due note: %w", err)
		}
		queued = true
		return nil
	})
	return queued && err == nil, crewUpdate, err
}

// NoteAgain takes queued messages that could not start back as notes for a turn that starts anyway. It returns
// those that never were notes.
func (d *DB) NoteAgain(ctx context.Context, threadID string, ids []string) (rest []string, err error) {
	rows, err := d.pool.Query(ctx, `
		WITH back AS (UPDATE thread_notes SET read_at = NULL, due_at = NULL WHERE thread_id = $1 AND id = ANY($2) AND read_at IS NOT NULL AND turn_id = ''
				AND EXISTS (SELECT 1 FROM thread_queued_messages q WHERE q.id = thread_notes.id) RETURNING id),
		gone AS (DELETE FROM thread_queued_messages WHERE id IN (SELECT id FROM back))
		SELECT id FROM back`, threadID, ids)
	if err != nil {
		return ids, fmt.Errorf("take queued messages back as notes: %w", err)
	}
	back, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return ids, fmt.Errorf("take queued messages back as notes: %w", err)
	}
	return slices.DeleteFunc(slices.Clone(ids), func(id string) bool { return slices.Contains(back, id) }), nil
}

// ReasonWaitsUnread is why an automation's run ends without a turn although its message is kept.
const ReasonWaitsUnread = "It started no turn: it waits in the thread until a person reads it"

// PutAside takes messages out of the thread's queue, with their text and attachments as given: they start no turn, and
// a later one of userID ("" = of anybody) reads them. forOwner: see Note. The automation runs and timers they stand for
// end with it, or they would be sent again.
func (d *DB) PutAside(ctx context.Context, threadID string, run []protocol.QueuedMessage, userID string, forOwner bool) error {
	return pgx.BeginFunc(ctx, d.pool, func(tx pgx.Tx) error {
		if err := lockThread(ctx, tx, threadID); err != nil {
			return fmt.Errorf("lock the thread of a note: %w", err)
		}
		for _, q := range run {
			atts := q.Attachments
			if atts == nil {
				atts = []protocol.TurnAttachment{}
			}
			attJSON, err := json.Marshal(atts)
			if err != nil {
				return fmt.Errorf("marshal attachments: %w", err)
			}
			if _, err := tx.Exec(ctx, `
				WITH gone AS (DELETE FROM thread_queued_messages WHERE thread_id = $1 AND id = $2 RETURNING *)
				INSERT INTO thread_notes (id, thread_id, workspace_id, user_id, message, attachments, source, caused_by, caused_via, caused_directly, created_at, for_owner)
				SELECT id, thread_id, workspace_id, $3, $4, $5, source, caused_by, caused_via, caused_directly, created_at, $6 FROM gone
				ON CONFLICT (id) DO UPDATE SET user_id = EXCLUDED.user_id, message = EXCLUDED.message, attachments = EXCLUDED.attachments,
					for_owner = EXCLUDED.for_owner, read_at = NULL, due_at = NULL, turn_id = ''`, threadID, q.ID, strings.TrimSpace(userID), q.Message, attJSON, forOwner); err != nil {
				return fmt.Errorf("put a queued message aside: %w", err)
			}
			if q.Source == nil || q.Source.RunID == "" && q.Source.WakeupID == "" {
				continue
			}
			if _, err := tx.Exec(ctx, `UPDATE automation_runs SET status = 'skipped', reason = $2, finished_at = NOW() WHERE id = $1 AND status = 'queued'`, q.Source.RunID, ReasonWaitsUnread); err != nil {
				return fmt.Errorf("end automation run: %w", err)
			}
			if _, err := tx.Exec(ctx, `UPDATE thread_wakeups SET status = 'fired', error = '', fired_at = NOW() WHERE id = $1 AND turn_id IS NULL`, q.Source.WakeupID); err != nil {
				return fmt.Errorf("end wake-up: %w", err)
			}
		}
		return nil
	})
}

// DropOldNotes removes notes that were read long ago.
func (d *DB) DropOldNotes(ctx context.Context) error {
	if _, err := d.pool.Exec(ctx, `DELETE FROM thread_notes WHERE read_at < clock_timestamp() - make_interval(secs => $1)`, noteKeptFor.Seconds()); err != nil {
		return fmt.Errorf("remove old notes: %w", err)
	}
	return nil
}

// dropUserNotes removes what the agents of people who left have sent and nobody has read.
func dropUserNotes(ctx context.Context, tx pgx.Tx, workspaceID, threadID string, userIDs []string) error {
	userIDs = slices.DeleteFunc(slices.Clone(userIDs), func(id string) bool { return strings.TrimSpace(id) == "" })
	if _, err := tx.Exec(ctx, `DELETE FROM thread_notes WHERE workspace_id = $1 AND ($2 = '' OR thread_id = $2) AND user_id = ANY($3) AND read_at IS NULL`, workspaceID, threadID, userIDs); err != nil {
		return fmt.Errorf("remove notes of people who left: %w", err)
	}
	return nil
}
