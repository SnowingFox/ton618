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

// sameAnswer: r is a reply the agent sent itself (or its crew) to what a answers.
const sameAnswer = `r.explicit AND r.conversation_id = a.conversation_id AND (r.turn_id = a.turn_id
	OR r.content->'messageIds' ?| ARRAY(SELECT jsonb_array_elements_text(a.content->'messageIds')))`

// ErrChatReplyRunning: the same reply of the same turn is being sent right now.
var ErrChatReplyRunning = errors.New("the same reply is still being sent")

// ChatAnswer is what a turn has to say in one chat conversation (table chat_answers).
type ChatAnswer struct {
	ID             string           `json:"-"`
	TurnID         string           `json:"-"`
	ConversationID string           `json:"-"` // "" = the one its integration thread answers
	ThreadID       string           `json:"threadId,omitempty"`
	Status         ChatAnswerStatus `json:"status,omitempty"`
	Text           string           `json:"text,omitempty"`
	Reason         string           `json:"reason,omitempty"`     // why the turn failed; never sent to the chat
	Author         string           `json:"author,omitempty"`     // who wrote the message
	MessageIDs     []string         `json:"messageIds,omitempty"` // what it answers; the last one gets the reply
	Integration    bool             `json:"integration,omitempty"`
	ContentKey     string           `json:"contentKey,omitempty"` // the agent's own replies: the same text and files

	Parts    []string `json:"-"` // already in the chat
	Tries    int      `json:"-"` // of this claim
	Replied  bool     `json:"-"` // the agent answered itself, at least in part
	ReplyCut bool     `json:"-"` // its last reply is not in the chat, or only in part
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
		// A turn that goes on after a restart keeps the conversation of the one that was cut (TON-374).
		if src == nil || (src.Kind != protocol.MessageSourceConnector && src.ConversationID == "") {
			continue
		}
		i, ok := at[src.ConversationID]
		if !ok {
			i = len(out)
			at[src.ConversationID] = i
			out = append(out, ChatAnswer{TurnID: turnID, ConversationID: src.ConversationID, ThreadID: th.ID, Status: status, Text: text, Reason: reason,
				Integration: th.IntegrationBotID != "" && !th.IsCaptain})
		}
		if src.Author != "" {
			out[i].Author = src.Author
		}
		for _, id := range append(append([]string{}, src.MergedMessageIDs...), src.ExternalMessageID) {
			out[i].addMessage(id)
		}
	}
	return out
}

// addMessage keeps the order in which the messages came.
func (a *ChatAnswer) addMessage(id string) {
	if id = strings.TrimSpace(id); id != "" && !slices.Contains(a.MessageIDs, id) {
		a.MessageIDs = append(a.MessageIDs, id)
	}
}

// PutChatAnswers stores the answers of a turn that ends, once: storing them again changes nothing.
func (d *DB) PutChatAnswers(ctx context.Context, answers []ChatAnswer) error {
	for _, a := range answers {
		for _, text := range []*string{&a.Text, &a.Reason, &a.Author} {
			*text = strings.ReplaceAll(*text, "\x00", "") // Postgres refuses it, and the turn could never end
		}
		content, err := json.Marshal(a)
		if err != nil {
			return fmt.Errorf("store chat answer: %w", err)
		}
		if _, err := d.pool.Exec(ctx, `INSERT INTO chat_answers (id, turn_id, conversation_id, explicit, content)
			SELECT id || '|' || $2, id, $2, FALSE, $3 FROM turns WHERE id = $1 ON CONFLICT (id) DO NOTHING`,
			a.TurnID, a.ConversationID, content); err != nil {
			return fmt.Errorf("store chat answer: %w", err)
		}
	}
	return nil
}

// TakeChatAnswers claims answers that wait to be sent, each for one caller, for as long as claim. A caller
// that stops before it is done loses the claim, and the next one goes on after the parts that are sent. An
// answer waits while the agent's own reply is still being sent.
func (d *DB) TakeChatAnswers(ctx context.Context, claim time.Duration, limit int) ([]ChatAnswer, error) {
	rows, err := d.pool.Query(ctx, `
		WITH due AS (
			SELECT a.id FROM chat_answers a
			WHERE a.settled_at IS NULL AND NOT a.explicit AND a.try_at <= clock_timestamp()
				AND NOT EXISTS (SELECT 1 FROM chat_answers r WHERE `+sameAnswer+` AND r.settled_at IS NULL AND r.try_at > clock_timestamp())
			ORDER BY a.created_at LIMIT $2 FOR UPDATE OF a SKIP LOCKED
		)
		UPDATE chat_answers a SET tries = a.tries + 1, try_at = clock_timestamp() + make_interval(secs => $1)
		FROM due WHERE a.id = due.id
		RETURNING a.id, a.turn_id, a.conversation_id, a.content, a.parts, a.tries,
			EXISTS (SELECT 1 FROM chat_answers r WHERE `+sameAnswer+` AND (r.settled_at IS NOT NULL OR r.parts <> '{}')),
			COALESCE((SELECT r.settled_at IS NULL FROM chat_answers r WHERE `+sameAnswer+` ORDER BY r.created_at DESC LIMIT 1), FALSE)`,
		claim.Seconds(), limit)
	if err != nil {
		return nil, fmt.Errorf("take chat answers: %w", err)
	}
	out, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (a ChatAnswer, err error) {
		var content []byte
		var id, turnID, convID string
		var parts []string
		if err := row.Scan(&id, &turnID, &convID, &content, &parts, &a.Tries, &a.Replied, &a.ReplyCut); err != nil {
			return a, err
		}
		if err := json.Unmarshal(content, &a); err != nil {
			return a, err
		}
		a.ID, a.TurnID, a.ConversationID, a.Parts = id, turnID, convID, parts
		return a, nil
	})
	if err != nil {
		return nil, fmt.Errorf("take chat answers: %w", err)
	}
	return out, nil
}

// BeginChatReply claims a reply the agent sends itself. A reply that failed half-way goes on when the turn
// sends the same content again; one that is complete is a new reply.
func (d *DB) BeginChatReply(ctx context.Context, a ChatAnswer, claim time.Duration) (ChatAnswer, error) {
	content, err := json.Marshal(a)
	if err != nil {
		return a, fmt.Errorf("begin chat reply: %w", err)
	}
	err = pgx.BeginFunc(ctx, d.pool, func(tx pgx.Tx) error {
		// One at a time per turn, so the same reply sent twice at once is seen.
		if err := tx.QueryRow(ctx, `SELECT id FROM turns WHERE id = $1 FOR NO KEY UPDATE`, a.TurnID).Scan(new(string)); err != nil {
			return mapNotFound(err)
		}
		var running bool
		err := tx.QueryRow(ctx, `SELECT id, parts, tries + 1, try_at > clock_timestamp() FROM chat_answers
			WHERE turn_id = $1 AND conversation_id = $2 AND explicit AND settled_at IS NULL AND content->>'contentKey' = $3
			ORDER BY created_at DESC LIMIT 1`, a.TurnID, a.ConversationID, a.ContentKey).Scan(&a.ID, &a.Parts, &a.Tries, &running)
		switch {
		case errors.Is(err, pgx.ErrNoRows):
			a.ID, a.Tries = uuid.NewString(), 1
			_, err = tx.Exec(ctx, `INSERT INTO chat_answers (id, turn_id, conversation_id, explicit, content, tries, try_at)
				VALUES ($1, $2, $3, TRUE, $4, 1, clock_timestamp() + make_interval(secs => $5))`, a.ID, a.TurnID, a.ConversationID, content, claim.Seconds())
			return err
		case err != nil:
			return err
		case running:
			return ErrChatReplyRunning
		}
		_, err = tx.Exec(ctx, `UPDATE chat_answers SET tries = $2, try_at = clock_timestamp() + make_interval(secs => $3) WHERE id = $1`, a.ID, a.Tries, claim.Seconds())
		return err
	})
	if err != nil {
		return a, fmt.Errorf("begin chat reply: %w", err)
	}
	return a, nil
}

// KeepChatAnswer extends the claim. It reports false when somebody else has the answer by now, or it is
// settled: then nothing more may be sent.
func (d *DB) KeepChatAnswer(ctx context.Context, id string, tries int, claim time.Duration) (bool, error) {
	tag, err := d.pool.Exec(ctx, `UPDATE chat_answers SET try_at = GREATEST(try_at, clock_timestamp() + make_interval(secs => $3))
		WHERE id = $1 AND tries = $2 AND settled_at IS NULL`, id, tries, claim.Seconds())
	if err != nil {
		return false, fmt.Errorf("keep chat answer: %w", err)
	}
	return tag.RowsAffected() == 1, nil
}

// ChatPartsSent notes parts that are in the chat.
func (d *DB) ChatPartsSent(ctx context.Context, id string, parts []string) error {
	if _, err := d.pool.Exec(ctx, `UPDATE chat_answers SET parts = parts || $2 WHERE id = $1`, id, parts); err != nil {
		return fmt.Errorf("note sent chat parts: %w", err)
	}
	return nil
}

// SettleChatAnswer ends an answer: it is in the chat, or, with failure, it never will be.
func (d *DB) SettleChatAnswer(ctx context.Context, id, failure string) error {
	if _, err := d.pool.Exec(ctx, `UPDATE chat_answers SET settled_at = clock_timestamp(), error = $2 WHERE id = $1 AND settled_at IS NULL`, id, failure); err != nil {
		return fmt.Errorf("settle chat answer: %w", err)
	}
	return nil
}

// ReleaseChatAnswer gives a claim back after a failure: the next try is after the wait.
func (d *DB) ReleaseChatAnswer(ctx context.Context, id string, tries int, wait time.Duration, failure string) error {
	if _, err := d.pool.Exec(ctx, `UPDATE chat_answers SET try_at = clock_timestamp() + make_interval(secs => $3), error = $4
		WHERE id = $1 AND tries = $2 AND settled_at IS NULL`, id, tries, wait.Seconds(), failure); err != nil {
		return fmt.Errorf("release chat answer: %w", err)
	}
	return nil
}

// PruneChatAnswers removes rows older than maxAge.
func (d *DB) PruneChatAnswers(ctx context.Context, maxAge time.Duration) error {
	_, err := d.pool.Exec(ctx, `DELETE FROM chat_answers WHERE created_at < clock_timestamp() - make_interval(secs => $1)`, maxAge.Seconds())
	return err
}

// AddTurnError puts an error line at the end of a turn that is over. The id makes it one line.
func (d *DB) AddTurnError(ctx context.Context, threadID, turnID, id, code, message string) error {
	var seq int64
	if err := d.pool.QueryRow(ctx, `SELECT COALESCE(MAX(seq), 0) FROM thread_blocks WHERE turn_id = $1`, turnID).Scan(&seq); err != nil {
		return fmt.Errorf("add turn error: %w", err)
	}
	_, err := d.UpsertBlock(ctx, protocol.ChatBlock{ID: id, ThreadID: threadID, TurnID: turnID, Kind: protocol.BlockKindError, Seq: seq, Code: code, Message: message})
	return err
}
