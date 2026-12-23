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

// ErrChatReplyRunning: this reply is being sent right now.
var ErrChatReplyRunning = errors.New("this reply is still being sent")

// ChatAnswer is one delivery to a chat conversation (table chat_answers): a reply of the agent's own, or
// what a turn ended with.
type ChatAnswer struct {
	ID             string `json:"-"`
	TurnID         string `json:"-"`
	ThreadID       string `json:"-"`
	ConversationID string `json:"-"`
	Own            bool   `json:"-"`

	Text        string           `json:"text,omitempty"`
	Files       []string         `json:"files,omitempty"` // their names
	Status      ChatAnswerStatus `json:"status,omitempty"`
	Reason      string           `json:"reason,omitempty"`     // why the turn failed; never sent to the chat
	Author      string           `json:"author,omitempty"`     // who wrote the message
	MessageIDs  []string         `json:"messageIds,omitempty"` // what it answers; the last one gets the reply
	Integration bool             `json:"integration,omitempty"`

	Messages []string `json:"-"` // empty until they are stored
	Sent     int      `json:"-"`
	Claim    int      `json:"-"`
	Tries    int      `json:"-"`
	Error    string   `json:"-"`
	Replied  bool     `json:"-"` // what the turn ended with stays unsaid: the agent replied itself
	Old      bool     `json:"-"` // stored more than a day ago: nobody in a chat wants it any more
}

// ChatAnswerStatus is how the turn ended.
type ChatAnswerStatus string

const (
	ChatAnswerCompleted   ChatAnswerStatus = "completed"
	ChatAnswerFailed      ChatAnswerStatus = "failed"
	ChatAnswerNotStarted  ChatAnswerStatus = "not_started"
	ChatAnswerNothingToDo ChatAnswerStatus = "cancelled" // only the typing sign goes
)

// ChatAnswersFor makes the answers of a turn: one for each conversation that wrote to it, at its start or
// while it ran.
func ChatAnswersFor(th protocol.Thread, turnID string, status ChatAnswerStatus, text, reason string, sources ...*protocol.MessageSource) []ChatAnswer {
	var out []ChatAnswer
	at := map[string]int{}
	for _, src := range sources {
		// Connector messages have a conversation, and so has a turn that goes on after a restart (TON-374).
		if src == nil || src.ConversationID == "" {
			continue
		}
		i, ok := at[src.ConversationID]
		if !ok {
			i = len(out)
			at[src.ConversationID] = i
			out = append(out, ChatAnswer{ID: turnID + "|" + src.ConversationID, TurnID: turnID, ThreadID: th.ID, ConversationID: src.ConversationID,
				Status: status, Text: text, Reason: reason, Integration: th.IntegrationBotID != "" && !th.IsCaptain})
		}
		if src.Author != "" {
			out[i].Author = src.Author
		}
		for _, id := range append(slices.Clone(src.MergedMessageIDs), src.ExternalMessageID) {
			if id = strings.TrimSpace(id); id != "" && !slices.Contains(out[i].MessageIDs, id) {
				out[i].MessageIDs = append(out[i].MessageIDs, id)
			}
		}
	}
	return out
}

// insertChatAnswer adds a row unless it is there, or its conversation is gone. Postgres refuses NUL characters.
func insertChatAnswer(ctx context.Context, tx pgx.Tx, a ChatAnswer, claim time.Duration) error {
	for _, text := range []*string{&a.Text, &a.Reason, &a.Author} {
		*text = strings.ReplaceAll(*text, "\x00", "")
	}
	content, err := json.Marshal(a)
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `INSERT INTO chat_answers (id, turn_id, conversation_id, own, content, claim, try_at, error)
		SELECT $1, $2, id, $4, $5, $6, clock_timestamp() + make_interval(secs => $7), $8 FROM external_conversations WHERE id = $3
		ON CONFLICT (id) DO NOTHING`, a.ID, a.TurnID, a.ConversationID, a.Own, content, a.Claim, claim.Seconds(), a.Error)
	return err
}

// lockTurn lets one at a time decide whether the agent's own reply or the turn's text goes to the chat.
func lockTurn(ctx context.Context, tx pgx.Tx, turnID string) error {
	return mapNotFound(tx.QueryRow(ctx, `SELECT id FROM turns WHERE id = $1 FOR NO KEY UPDATE`, turnID).Scan(new(string)))
}

// EndTurnWithAnswers stores how a turn ended together with what it has to say in chats, both or neither: a
// turn that a restart cut and that goes on has said nothing yet. Storing it again adds nothing.
func (d *DB) EndTurnWithAnswers(ctx context.Context, turnID string, status protocol.TurnStatus, errCode, errMsg string, durationMS *int64, answers []ChatAnswer) error {
	return pgx.BeginFunc(ctx, d.pool, func(tx pgx.Tx) error {
		if _, err := updateTurnStatus(ctx, tx, turnID, status, errCode, errMsg, durationMS); err != nil {
			return err
		}
		for _, a := range answers {
			if err := insertChatAnswer(ctx, tx, a, 0); err != nil {
				return fmt.Errorf("store chat answer: %w", err)
			}
		}
		return nil
	})
}

// BeginChatReply stores that the agent sends a reply of its own. From now on, what its turn ends with is
// not sent to that conversation.
func (d *DB) BeginChatReply(ctx context.Context, a ChatAnswer, claim time.Duration) (ChatAnswer, error) {
	a.ID, a.Own, a.Claim, a.Error = uuid.NewString(), true, 1, "the server stopped while it was being sent"
	err := pgx.BeginFunc(ctx, d.pool, func(tx pgx.Tx) error {
		if err := lockTurn(ctx, tx, a.TurnID); err != nil {
			return err
		}
		return insertChatAnswer(ctx, tx, a, claim)
	})
	if err != nil {
		return a, fmt.Errorf("begin chat reply: %w", err)
	}
	return a, nil
}

// RetryChatReply claims a stored reply again. ErrNotFound: the conversation has none with this id whose
// messages are stored.
func (d *DB) RetryChatReply(ctx context.Context, conversationID, id string, claim time.Duration) (ChatAnswer, error) {
	rows, err := d.pool.Query(ctx, `UPDATE chat_answers a SET claim = a.claim + 1, try_at = clock_timestamp() + make_interval(secs => $3),
			settled_at = CASE WHEN a.error = '' THEN a.settled_at END
		FROM turns t WHERE t.id = a.turn_id AND a.id = $1 AND a.conversation_id = $2 AND a.own AND a.messages IS NOT NULL
			AND (a.settled_at IS NOT NULL OR a.try_at <= clock_timestamp())
		RETURNING `+chatAnswerColumns, id, conversationID, claim.Seconds())
	if err != nil {
		return ChatAnswer{}, fmt.Errorf("retry chat reply: %w", err)
	}
	a, err := pgx.CollectExactlyOneRow(rows, scanChatAnswer)
	if errors.Is(err, pgx.ErrNoRows) {
		err = mapNotFound(d.pool.QueryRow(ctx, `SELECT id FROM chat_answers WHERE id = $1 AND conversation_id = $2 AND own
			AND settled_at IS NULL AND try_at > clock_timestamp()`, id, conversationID).Scan(new(string)))
		if err == nil {
			err = ErrChatReplyRunning
		}
	}
	if err != nil {
		return ChatAnswer{}, fmt.Errorf("retry chat reply: %w", err)
	}
	return a, nil
}

const chatAnswerColumns = `a.id, a.turn_id, t.thread_id, a.conversation_id, a.own, a.content, a.messages, a.sent, a.claim, a.tries, a.error,
	NOT a.own AND EXISTS (SELECT 1 FROM chat_answers o WHERE o.own AND o.turn_id = a.turn_id AND o.conversation_id = a.conversation_id),
	a.created_at < clock_timestamp() - INTERVAL '24 hours'`

func scanChatAnswer(row pgx.CollectableRow) (a ChatAnswer, err error) {
	var content []byte
	if err := row.Scan(&a.ID, &a.TurnID, &a.ThreadID, &a.ConversationID, &a.Own, &content, &a.Messages, &a.Sent, &a.Claim, &a.Tries, &a.Error, &a.Replied, &a.Old); err != nil {
		return a, err
	}
	return a, json.Unmarshal(content, &a)
}

// TakeChatAnswers claims what is left to do, each for one caller, for as long as claim: what turns ended
// with, and replies of the agent's own that are not complete although their turn is over. A caller that
// stops before it is done loses the claim, and the next one goes on.
func (d *DB) TakeChatAnswers(ctx context.Context, claim time.Duration, limit int) ([]ChatAnswer, error) {
	rows, err := d.pool.Query(ctx, `
		WITH due AS (
			SELECT c.id FROM chat_answers c JOIN turns ct ON ct.id = c.turn_id
			WHERE c.settled_at IS NULL AND c.try_at <= clock_timestamp() AND (NOT c.own OR ct.status NOT IN ('queued', 'running'))
			ORDER BY c.created_at LIMIT $2 FOR UPDATE OF c SKIP LOCKED
		)
		UPDATE chat_answers a SET claim = a.claim + 1, tries = a.tries + 1, try_at = clock_timestamp() + make_interval(secs => $1)
		FROM due, turns t WHERE a.id = due.id AND t.id = a.turn_id
		RETURNING `+chatAnswerColumns, claim.Seconds(), limit)
	if err != nil {
		return nil, fmt.Errorf("take chat answers: %w", err)
	}
	out, err := pgx.CollectRows(rows, scanChatAnswer)
	if err != nil {
		return nil, fmt.Errorf("take chat answers: %w", err)
	}
	return out, nil
}

// SaveChatMessages stores the messages of an answer before the first one goes out. False: nothing may be
// sent, because somebody else has the answer by now, or the agent has begun a reply of its own.
func (d *DB) SaveChatMessages(ctx context.Context, a ChatAnswer, messages []string) (mine bool, err error) {
	err = pgx.BeginFunc(ctx, d.pool, func(tx pgx.Tx) error {
		if err := lockTurn(ctx, tx, a.TurnID); err != nil {
			return err
		}
		tag, err := tx.Exec(ctx, `UPDATE chat_answers a SET messages = $3 WHERE a.id = $1 AND a.claim = $2 AND a.messages IS NULL AND (a.own OR NOT EXISTS (
			SELECT 1 FROM chat_answers o WHERE o.own AND o.turn_id = a.turn_id AND o.conversation_id = a.conversation_id))`, a.ID, a.Claim, messages)
		mine = err == nil && tag.RowsAffected() == 1
		return err
	})
	if err != nil {
		return false, fmt.Errorf("store chat messages: %w", err)
	}
	return mine, nil
}

// KeepChatAnswer extends the claim. False: somebody else has the answer by now, and nothing may be sent.
func (d *DB) KeepChatAnswer(ctx context.Context, a ChatAnswer, claim time.Duration) (bool, error) {
	tag, err := d.pool.Exec(ctx, `UPDATE chat_answers SET try_at = clock_timestamp() + make_interval(secs => $3) WHERE id = $1 AND claim = $2`, a.ID, a.Claim, claim.Seconds())
	if err != nil {
		return false, fmt.Errorf("keep chat answer: %w", err)
	}
	return tag.RowsAffected() == 1, nil
}

// ChatMessagesSent notes that the first n messages are in the chat. Noting it again changes nothing.
func (d *DB) ChatMessagesSent(ctx context.Context, id string, n int) error {
	if _, err := d.pool.Exec(ctx, `UPDATE chat_answers SET sent = GREATEST(sent, $2) WHERE id = $1`, id, n); err != nil {
		return fmt.Errorf("note a sent chat message: %w", err)
	}
	return nil
}

// ChatAnswerBlockID is the line in the thread that says that a delivery is not complete.
func ChatAnswerBlockID(id string) string { return "chat-answer-" + id }

// SettleChatAnswer ends a delivery: it is complete, or, with failure, the thread says that it is not. Once
// it is complete, that line goes.
func (d *DB) SettleChatAnswer(ctx context.Context, a ChatAnswer, failure string) error {
	if _, err := d.pool.Exec(ctx, `WITH line AS (DELETE FROM thread_blocks WHERE $3 = '' AND id = $4)
		UPDATE chat_answers SET settled_at = clock_timestamp(), error = $3 WHERE id = $1 AND claim = $2`, a.ID, a.Claim, failure, ChatAnswerBlockID(a.ID)); err != nil {
		return fmt.Errorf("settle chat answer: %w", err)
	}
	return nil
}

// ReleaseChatAnswer gives the claim back after a failure: the next try is after the wait.
func (d *DB) ReleaseChatAnswer(ctx context.Context, a ChatAnswer, wait time.Duration, failure string) error {
	if _, err := d.pool.Exec(ctx, `UPDATE chat_answers SET try_at = clock_timestamp() + make_interval(secs => $3), error = $4 WHERE id = $1 AND claim = $2`,
		a.ID, a.Claim, wait.Seconds(), failure); err != nil {
		return fmt.Errorf("release chat answer: %w", err)
	}
	return nil
}

// PruneChatAnswers removes deliveries that ended longer than maxAge ago, never one that is still open, nor
// a reply that keeps the text of its turn out of the chat: the turn runs, or its text is still open.
func (d *DB) PruneChatAnswers(ctx context.Context, maxAge time.Duration) error {
	_, err := d.pool.Exec(ctx, `DELETE FROM chat_answers a USING turns t WHERE t.id = a.turn_id AND t.status NOT IN ('queued', 'running')
		AND a.settled_at < clock_timestamp() - make_interval(secs => $1)
		AND NOT EXISTS (SELECT 1 FROM chat_answers o WHERE o.turn_id = a.turn_id AND o.settled_at IS NULL)`, maxAge.Seconds())
	return err
}

// AddTurnError puts an error line at the end of a turn that is over. The id makes it one line.
func (d *DB) AddTurnError(ctx context.Context, threadID, turnID, id, code, message string) error {
	var seq int64
	if err := d.pool.QueryRow(ctx, `SELECT COALESCE((SELECT MAX(seq) FROM thread_blocks WHERE turn_id = $1), 0) FROM turns WHERE id = $1`, turnID).Scan(&seq); err != nil {
		return mapNotFound(err)
	}
	_, err := d.UpsertBlock(ctx, protocol.ChatBlock{ID: id, ThreadID: threadID, TurnID: turnID, Kind: protocol.BlockKindError, Seq: seq, Code: code, Message: message})
	return err
}
