package db

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/textcut"
)

// Workstreams (TON-228): queued member messages and the cloud captain home snapshot.

// MaxQueuedMessagesPerThread caps a workstream's queue: past it a send is refused, so a stuck
// turn can't collect an unbounded backlog.
const MaxQueuedMessagesPerThread = 50

// MaxHeldMessagesPerThread bounds what one thread stores while new turns are held: crew wake-ups and
// timers of a busy captain wait there too, and none of them may be refused.
const MaxHeldMessagesPerThread = 1000

// ErrQueueFull: the thread already holds MaxQueuedMessagesPerThread queued messages.
var ErrQueueFull = fmt.Errorf("too many messages already wait in this thread: send it again when some of them have run")

const queuedMessageCols = `id, thread_id, user_id, message, attachments, source, intent, reply_to, created_at, held, options, start_error, after_cut, caused_by, caused_via, caused_directly`

func scanQueuedMessage(row pgx.Row) (protocol.QueuedMessage, error) {
	var q protocol.QueuedMessage
	var rawAtt, rawSource, rawReplyTo, rawOptions []byte
	var intent string
	var createdAt time.Time
	if err := row.Scan(&q.ID, &q.ThreadID, &q.SenderUserID, &q.Message, &rawAtt, &rawSource, &intent, &rawReplyTo, &createdAt, &q.Held, &rawOptions, &q.StartError, &q.AfterCut, &q.CausedBy, &q.CausedVia, &q.CausedDirectly); err != nil {
		return protocol.QueuedMessage{}, err
	}
	if len(rawAtt) > 0 {
		var atts []protocol.TurnAttachment
		if json.Unmarshal(rawAtt, &atts) == nil && len(atts) > 0 {
			q.Attachments = atts
		}
	}
	if len(rawSource) > 0 && string(rawSource) != "null" {
		var src protocol.MessageSource
		if json.Unmarshal(rawSource, &src) == nil && src.Kind != "" {
			q.Source = &src
		}
	}
	if len(rawReplyTo) > 0 && string(rawReplyTo) != "null" {
		var ref protocol.TurnReplyRef
		if json.Unmarshal(rawReplyTo, &ref) == nil && ref.TurnID != "" {
			q.ReplyTo = &ref
		}
	}
	if len(rawOptions) > 0 && string(rawOptions) != "null" {
		var opt protocol.QueuedTurnOptions
		if err := json.Unmarshal(rawOptions, &opt); err != nil {
			return protocol.QueuedMessage{}, fmt.Errorf("queued message options: %w", err)
		}
		q.Options, q.PlanMode = &opt, opt.AsksForPlan()
	}
	q.Intent = protocol.TurnIntent(intent)
	q.CreatedAt = formatTS(createdAt)
	return q, nil
}

// EnqueueThreadMessage stores a message a member sent while another member's turn runs. The
// count check and the insert share one transaction with the thread row locked, so concurrent
// sends can't overshoot MaxQueuedMessagesPerThread.
func (d *DB) EnqueueThreadMessage(ctx context.Context, q protocol.QueuedMessage, workspaceID string) (protocol.QueuedMessage, error) {
	if strings.TrimSpace(q.ID) == "" {
		q.ID = uuid.NewString()
	}
	atts := q.Attachments
	if atts == nil {
		atts = []protocol.TurnAttachment{}
	}
	attJSON, err := json.Marshal(atts)
	if err != nil {
		return protocol.QueuedMessage{}, fmt.Errorf("marshal attachments: %w", err)
	}
	var sourceJSON []byte
	if q.Source != nil && q.Source.Kind != "" {
		if sourceJSON, err = json.Marshal(q.Source); err != nil {
			return protocol.QueuedMessage{}, fmt.Errorf("marshal source: %w", err)
		}
	}
	var replyToJSON []byte
	if q.ReplyTo != nil && q.ReplyTo.TurnID != "" {
		if replyToJSON, err = json.Marshal(q.ReplyTo); err != nil {
			return protocol.QueuedMessage{}, fmt.Errorf("marshal reply_to: %w", err)
		}
	}
	optionsJSON, err := queuedOptionsJSON(q.Options)
	if err != nil {
		return protocol.QueuedMessage{}, err
	}
	tx, err := d.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return protocol.QueuedMessage{}, fmt.Errorf("begin enqueue tx: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	var locked string
	if err := tx.QueryRow(ctx, `SELECT id FROM threads WHERE id = $1 FOR UPDATE`, q.ThreadID).Scan(&locked); err != nil {
		return protocol.QueuedMessage{}, mapNotFound(err)
	}
	var n int
	if err := tx.QueryRow(ctx, `SELECT COUNT(*) FROM thread_queued_messages WHERE thread_id = $1 AND after_cut = ''`, q.ThreadID).Scan(&n); err != nil {
		return protocol.QueuedMessage{}, fmt.Errorf("count queued messages: %w", err)
	}
	var retryIssue *string
	if q.Replaces != "" {
		// Preserve even an unknown assignment before the failed turn goes:
		// a retry must not pick up a new job while it waits.
		if retryIssue, err = priorTurnIssue(ctx, tx, q.ThreadID, q.Replaces); err != nil {
			return protocol.QueuedMessage{}, err
		}
		if retryIssue == nil {
			retryIssue = new(string)
		}
		added, err := takeBackLastTurn(ctx, tx, protocol.TurnRecord{ThreadID: q.ThreadID, Replaces: q.Replaces, ReplacesWork: true})
		if err != nil {
			return protocol.QueuedMessage{}, err
		}
		if len(added) > 0 { // they have no place in the queue
			return protocol.QueuedMessage{}, ErrTurnsHeld
		}
	}
	limit := MaxQueuedMessagesPerThread
	if q.Held {
		limit = MaxHeldMessagesPerThread
	}
	if n >= limit {
		return protocol.QueuedMessage{}, ErrQueueFull
	}
	if err := settleCrewUpdates(ctx, tx, q.Source); err != nil {
		return protocol.QueuedMessage{}, err
	}
	out, err := scanQueuedMessage(tx.QueryRow(ctx, `
		INSERT INTO thread_queued_messages (id, thread_id, workspace_id, user_id, message, attachments, source, intent, reply_to, created_at, held, options, caused_by, caused_via, caused_directly, retry_crew_issue_id)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, clock_timestamp(), $10, $11, $12, $13, $14, $15)
		RETURNING `+queuedMessageCols,
		q.ID, q.ThreadID, workspaceID, strings.TrimSpace(q.SenderUserID), q.Message, attJSON, sourceJSON, string(q.Intent), replyToJSON, q.Held, optionsJSON, strings.TrimSpace(q.CausedBy), string(q.CausedVia), q.CausedDirectly, retryIssue))
	if err != nil {
		return protocol.QueuedMessage{}, fmt.Errorf("enqueue message: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return protocol.QueuedMessage{}, fmt.Errorf("commit enqueue: %w: %w", ErrCommitUnknown, err)
	}
	return out, nil
}

// queuedRetryIssue reads the binding before the run leaves the queue. A
// person's messages can run together: a retry with no assignment, or retries
// that disagree, must still prevent a fresh selection at launch.
func queuedRetryIssue(ctx context.Context, tx pgx.Tx, threadID string, ids []string) (issueID *string, retry bool, err error) {
	var issues []string
	if err := tx.QueryRow(ctx, `
		SELECT ARRAY(SELECT DISTINCT retry_crew_issue_id FROM thread_queued_messages
			WHERE thread_id = $1 AND id = ANY($2) AND retry_crew_issue_id IS NOT NULL)
	`, threadID, ids).Scan(&issues); err != nil {
		return nil, false, fmt.Errorf("read queued retry issues: %w", err)
	}
	if len(issues) == 1 {
		return nullableString(issues[0]), true, nil
	}
	return nil, len(issues) > 0, nil
}

// ListThreadQueuedMessages lists a thread's queued messages, oldest first.
func (d *DB) ListThreadQueuedMessages(ctx context.Context, threadID string) ([]protocol.QueuedMessage, error) {
	rows, err := d.pool.Query(ctx, `
		SELECT `+queuedMessageCols+`
		FROM thread_queued_messages WHERE thread_id = $1
		ORDER BY created_at, id`, threadID)
	if err != nil {
		return nil, fmt.Errorf("list queued messages: %w", err)
	}
	defer rows.Close()
	out := make([]protocol.QueuedMessage, 0)
	for rows.Next() {
		q, err := scanQueuedMessage(rows)
		if err != nil {
			return nil, fmt.Errorf("scan queued message: %w", err)
		}
		out = append(out, q)
	}
	return out, rows.Err()
}

// DeleteThreadQueuedMessage removes one queued message; senderUserID, when set, must be its
// sender (a person withdraws only their own). Reports whether a row was removed.
func (d *DB) DeleteThreadQueuedMessage(ctx context.Context, threadID, id, senderUserID string) (bool, error) {
	removed := false
	err := pgx.BeginFunc(ctx, d.pool, func(tx pgx.Tx) error {
		n, err := dropQueued(ctx, tx, "skipped", "Withdrawn", `thread_id = $1 AND id = $2 AND ($3 = '' OR user_id = $3)`, threadID, id, strings.TrimSpace(senderUserID))
		removed = n > 0
		return err
	})
	return removed, err
}

// QueuedRun is the head of an ordered queue that becomes one turn: the first message and the
// messages right after it from the same sender with the same intent, source kind, and reply target.
// A command (an intent) or a reply to a different message is never merged with unrelated chat.
//
// A plan is never merged into ordinary messages before it. What its sender wrote right after it belongs to
// the plan, as it would if the plan already ran: as a turn of its own it would start working while the plan
// still waits for the person's decision (TON-535).
func QueuedRun(queue []protocol.QueuedMessage) []protocol.QueuedMessage {
	if len(queue) == 0 {
		return nil
	}
	head := queue[0]
	behindPlan := head.Options.AsksForPlan()
	settings := func(q protocol.QueuedMessage) (opt protocol.QueuedTurnOptions) {
		if q.Options != nil {
			opt = *q.Options
		}
		opt.CountsAsWake = false // it says how the turn is counted, not how it runs
		if behindPlan {
			opt.PlanMode = nil // it runs in the plan, whatever it says
		}
		return opt
	}
	key := func(q protocol.QueuedMessage) string {
		// Who sent it: the person (no source), or the agent thread / integration conversation that
		// used their identity. A run never mixes a person with an agent, nor two agents (TON-332).
		kind := ""
		if q.Source != nil {
			kind = string(q.Source.Kind) + "/" + q.Source.Via + "/" + strings.TrimSpace(q.Source.ConversationID) +
				"/" + strings.TrimSpace(q.Source.ThreadID)
		}
		replyKey := ""
		if q.ReplyTo != nil {
			replyKey = strings.TrimSpace(q.ReplyTo.TurnID) + "/" + strings.TrimSpace(q.ReplyTo.MessageKey)
		}
		opt := settings(q)
		if behindPlan && opt == (protocol.QueuedTurnOptions{}) { // it runs with the thread's settings, and then those are the plan's
			opt = settings(head)
		}
		options, _ := queuedOptionsJSON(&opt)
		return strings.TrimSpace(q.SenderUserID) + "|" + q.CausedBy + "|" + string(q.Intent) + "|" + kind + "|" + replyKey + "|" + string(options)
	}
	out := []protocol.QueuedMessage{head}
	command := func(q protocol.QueuedMessage) bool { return strings.HasPrefix(strings.TrimSpace(q.Message), "/") }
	if head.Intent != "" || command(head) || !mergeableSource(head.Source) {
		return out
	}
	for _, q := range queue[1:] {
		if command(q) || !mergeableSource(q.Source) || key(q) != key(head) {
			break
		}
		out = append(out, q)
	}
	return out
}

// mergeableSource: ordinary messages people or agent threads wrote may become one turn.
// A dispatch, like a crew update or a timer, names the job for a turn of its own.
func mergeableSource(src *protocol.MessageSource) bool {
	return src == nil || src.Kind == protocol.MessageSourceConnector || (src.Kind == protocol.MessageSourceThread && src.IssueCode == "")
}

func queuedOptionsJSON(opt *protocol.QueuedTurnOptions) ([]byte, error) {
	if opt == nil || *opt == (protocol.QueuedTurnOptions{}) {
		return nil, nil
	}
	raw, err := json.Marshal(opt)
	if err != nil {
		return nil, fmt.Errorf("marshal queued message options: %w", err)
	}
	return raw, nil
}

// DeleteUserQueuedMessages drops every queued message userID sent to threadID ("" = every
// thread of the workspace): they left or were removed. Returns the thread ids that changed.
func (d *DB) DeleteUserQueuedMessages(ctx context.Context, workspaceID, threadID, userID string) ([]string, error) {
	const where = `workspace_id = $1 AND user_id = $2 AND ($3 = '' OR thread_id = $3)`
	args := []any{workspaceID, strings.TrimSpace(userID), strings.TrimSpace(threadID)}
	var out []string
	err := pgx.BeginFunc(ctx, d.pool, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `SELECT DISTINCT thread_id FROM thread_queued_messages WHERE `+where, args...)
		if err != nil {
			return fmt.Errorf("list user queued messages: %w", err)
		}
		if out, err = pgx.CollectRows(rows, pgx.RowTo[string]); err != nil {
			return err
		}
		if _, err = dropQueued(ctx, tx, "skipped", "Its sender left", where, args...); err != nil {
			return err
		}
		return dropUserNotes(ctx, tx, workspaceID, strings.TrimSpace(threadID), []string{strings.TrimSpace(userID)})
	})
	return out, err
}

// ThreadsWithQueuedMessages lists threads with messages that can still start, longest waiting first.
func (d *DB) ThreadsWithQueuedMessages(ctx context.Context) ([]string, error) {
	rows, err := d.pool.Query(ctx, `SELECT q.thread_id FROM thread_queued_messages q JOIN threads t ON t.id = q.thread_id
		WHERE q.start_error = '' AND q.after_cut = '' AND NOT t.archived GROUP BY q.thread_id ORDER BY MIN(q.created_at), q.thread_id`)
	if err != nil {
		return nil, fmt.Errorf("list queued threads: %w", err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

// BotHomeSnapshot is a cloud captain's home text files, kept so a new sandbox starts with them.
type BotHomeSnapshot struct {
	Soul      string `json:"soul,omitempty"`
	Memory    string `json:"memory,omitempty"`
	CrewRules string `json:"crewRules,omitempty"`
	Notes     string `json:"notes,omitempty"`
	SavedAt   string `json:"savedAt,omitempty"`
}

// MaxBotHomeSnapshotBytes caps a home snapshot (all files together).
const MaxBotHomeSnapshotBytes = 1 << 20

// Size is the snapshot's text size in bytes.
func (s BotHomeSnapshot) Size() int {
	return len(s.Soul) + len(s.Memory) + len(s.CrewRules) + len(s.Notes)
}

// Empty reports whether the snapshot holds no file.
func (s BotHomeSnapshot) Empty() bool { return s.Size() == 0 }

// SaveBotHomeSnapshot stores a captain's home snapshot. Larger than MaxBotHomeSnapshotBytes,
// the biggest files are dropped (NOTES first, then CREW, then MEMORY; SOUL stays) until it fits.
func (d *DB) SaveBotHomeSnapshot(ctx context.Context, threadID string, snap BotHomeSnapshot) error {
	snap = FitBotHomeSnapshot(snap)
	snap.SavedAt = formatTS(time.Now().UTC())
	raw, err := json.Marshal(snap)
	if err != nil {
		return err
	}
	if _, err := d.pool.Exec(ctx, `UPDATE threads SET bot_home_snapshot = $2 WHERE id = $1`, threadID, raw); err != nil {
		return fmt.Errorf("save bot home snapshot: %w", err)
	}
	return nil
}

// FitBotHomeSnapshot trims a snapshot to MaxBotHomeSnapshotBytes, dropping whole files (never
// half a file): NOTES, then CREW, then MEMORY. SOUL is cut only when it alone is too big.
func FitBotHomeSnapshot(snap BotHomeSnapshot) BotHomeSnapshot {
	if snap.Size() <= MaxBotHomeSnapshotBytes {
		return snap
	}
	snap.Notes = ""
	if snap.Size() <= MaxBotHomeSnapshotBytes {
		return snap
	}
	snap.CrewRules = ""
	if snap.Size() <= MaxBotHomeSnapshotBytes {
		return snap
	}
	snap.Memory = ""
	snap.Soul = textcut.Start(snap.Soul, MaxBotHomeSnapshotBytes)
	return snap
}

// GetBotHomeSnapshot reads a captain's home snapshot; ok is false when none was saved.
func (d *DB) GetBotHomeSnapshot(ctx context.Context, threadID string) (BotHomeSnapshot, bool, error) {
	var raw []byte
	if err := d.pool.QueryRow(ctx, `SELECT bot_home_snapshot FROM threads WHERE id = $1`, threadID).Scan(&raw); err != nil {
		return BotHomeSnapshot{}, false, mapNotFound(err)
	}
	if len(raw) == 0 || string(raw) == "null" {
		return BotHomeSnapshot{}, false, nil
	}
	var snap BotHomeSnapshot
	if err := json.Unmarshal(raw, &snap); err != nil {
		return BotHomeSnapshot{}, false, nil
	}
	return snap, !snap.Empty(), nil
}

// LastMessageTimes is when each user last started a turn on threadID (RFC 3339), for the
// workstream Members card.
func (d *DB) LastMessageTimes(ctx context.Context, threadID string) (map[string]string, error) {
	rows, err := d.pool.Query(ctx, `
		SELECT user_id, MAX(started_at) FROM turns
		WHERE thread_id = $1 AND user_id IS NOT NULL AND user_id <> ''
		GROUP BY user_id`, threadID)
	if err != nil {
		return nil, fmt.Errorf("last message times: %w", err)
	}
	defer rows.Close()
	out := map[string]string{}
	for rows.Next() {
		var uid string
		var at time.Time
		if err := rows.Scan(&uid, &at); err != nil {
			return nil, err
		}
		out[uid] = formatTS(at)
	}
	return out, rows.Err()
}

// ListWorkstreamIDsForMember lists the workstreams of workspaceID that userID belongs to (as
// creator or editor), for member-removal cleanup.
func (d *DB) ListWorkstreamIDsForMember(ctx context.Context, workspaceID, userID string) ([]string, error) {
	rows, err := d.pool.Query(ctx, `
		SELECT id FROM threads
		WHERE workspace_id = $1 AND captain_kind = 'workstream'
		  AND (created_by_user_id = $2 OR $2 = ANY(editor_user_ids))`, workspaceID, strings.TrimSpace(userID))
	if err != nil {
		return nil, fmt.Errorf("list member workstreams: %w", err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

// normalizeCaptainKind keeps a known captain kind on a captain thread and drops it elsewhere.
func normalizeCaptainKind(isCaptain bool, kind string) string {
	if !isCaptain {
		return ""
	}
	switch strings.TrimSpace(kind) {
	case protocol.CaptainKindWorkstream:
		return protocol.CaptainKindWorkstream
	case protocol.CaptainKindConnector:
		return protocol.CaptainKindConnector
	default:
		return ""
	}
}

// SetWorkstreamGoal stores a workstream's goal (bot_config.workstream.goal) and its list
// description, touching nothing else: a live turn's session id and status stay as they are.
func (d *DB) SetWorkstreamGoal(ctx context.Context, threadID, goal, description string) (protocol.Thread, error) {
	t, err := scanThread(d.pool.QueryRow(ctx, `
		UPDATE threads
		SET bot_config = jsonb_set(
				COALESCE(bot_config, '{}'::jsonb),
				'{workstream}',
				COALESCE(bot_config->'workstream', '{"template":"custom"}'::jsonb) || jsonb_build_object('goal', $2::text),
				true),
			captain_description = $3,
			updated_at = NOW()
		WHERE id = $1 AND captain_kind = 'workstream'
		RETURNING `+threadSelectCols, threadID, goal, description))
	if err != nil {
		return protocol.Thread{}, mapNotFound(err)
	}
	return t, nil
}

// ReassignCrewCreator moves the crew threads of captainID that fromUserID created to toUserID
// (a member left a workstream). The new creator drops out of the editor list. Returns the
// updated threads.
func (d *DB) ReassignCrewCreator(ctx context.Context, captainID, fromUserID, toUserID string) ([]protocol.Thread, error) {
	rows, err := d.pool.Query(ctx, `
		UPDATE threads
		SET created_by_user_id = $3,
			editor_user_ids = array_remove(editor_user_ids, $3),
			updated_at = NOW()
		WHERE captain_id = $1 AND created_by_user_id = $2
		RETURNING `+threadSelectCols, captainID, strings.TrimSpace(fromUserID), strings.TrimSpace(toUserID))
	if err != nil {
		return nil, fmt.Errorf("reassign crew: %w", err)
	}
	defer rows.Close()
	var out []protocol.Thread
	for rows.Next() {
		t, err := scanThread(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}
