package db

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

var (
	// ErrChatReplyRunning: the same reply is being sent right now.
	ErrChatReplyRunning = errors.New("the same reply is still being sent")
	// ErrChatBusy: something else is being sent there right now.
	ErrChatBusy = errors.New("another answer to the same message is being sent")
)

// ChatAnswer is what is said in a chat in answer to a message there (table chat_answers): what a turn ended
// with, or a reply of the captain's own.
type ChatAnswer struct {
	ID             string           `json:"-"`
	ConversationID string           `json:"-"`
	MessageIDs     []string         `json:"messageIds,omitempty"` // what it answers; the last one gets the reply
	TurnID         string           `json:"turnId,omitempty"`
	ThreadID       string           `json:"threadId,omitempty"`
	Status         ChatAnswerStatus `json:"status,omitempty"`
	Text           string           `json:"text,omitempty"`
	Reason         string           `json:"reason,omitempty"` // why the turn failed; never sent to the chat
	Author         string           `json:"author,omitempty"` // who wrote the message
	Integration    bool             `json:"integration,omitempty"`

	Reply      int      `json:"-"` // the captain's own reply with this number; 0 = what the turn ended with
	ReplyError string   `json:"-"` // why the captain's last own reply is not complete
	Parts      []string `json:"-"` // the messages in the chat so far, see Entry
	Claim      int      `json:"-"`
	Tries      int      `json:"-"`
}

// ChatAnswerStatus is how the turn ended.
type ChatAnswerStatus string

const (
	ChatAnswerCompleted   ChatAnswerStatus = "completed"
	ChatAnswerFailed      ChatAnswerStatus = "failed"
	ChatAnswerNotStarted  ChatAnswerStatus = "not_started"
	ChatAnswerNothingToDo ChatAnswerStatus = "cancelled" // only the typing sign goes
)

// Entry is a message of this answer in Parts: who said it, and the names of what it carries.
func (a ChatAnswer) Entry(names ...string) string {
	return fmt.Sprintf("%d %s", a.Reply, strings.Join(names, " "))
}

// Sent reports whether this answer has brought the named thing into the chat.
func (a ChatAnswer) Sent(name string) bool {
	return slices.ContainsFunc(a.Parts, func(entry string) bool {
		f := strings.Fields(entry)
		return f[0] == fmt.Sprint(a.Reply) && slices.Contains(f[1:], name)
	})
}

// Said reports whether anything is in the chat that match says yes to: 0 is what the turn ended with.
func (a ChatAnswer) Said(match func(reply int) bool) bool {
	return slices.ContainsFunc(a.Parts, func(entry string) bool {
		var reply int
		_, err := fmt.Sscan(entry, &reply)
		return err == nil && match(reply)
	})
}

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
			out = append(out, ChatAnswer{TurnID: turnID, ConversationID: src.ConversationID, ThreadID: th.ID, Status: status, Text: text, Reason: reason,
				Integration: th.IntegrationBotID != "" && !th.IsCaptain})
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

// answered is what the row of an answer is found by. GitHub comments have no message to answer.
func answered(messageIDs []string, turnID string) []string {
	if len(messageIDs) == 0 {
		return []string{"turn:" + turnID}
	}
	return messageIDs
}

// chatAnswerRow locks the row for messages in a conversation, or makes it. With several, one in which the
// captain replied goes first. "" when the conversation is gone.
func chatAnswerRow(ctx context.Context, tx pgx.Tx, conversationID string, messages []string) (id string, err error) {
	// One at a time per conversation, so nobody makes a second row for the same message.
	err = tx.QueryRow(ctx, `SELECT id FROM external_conversations WHERE id = $1 FOR NO KEY UPDATE`, conversationID).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	err = tx.QueryRow(ctx, `SELECT id FROM chat_answers WHERE conversation_id = $1 AND messages && $2
		ORDER BY replies > 0 DESC, created_at DESC LIMIT 1 FOR UPDATE`, conversationID, messages).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		id = conversationID + "|" + messages[0]
		_, err = tx.Exec(ctx, `INSERT INTO chat_answers (id, conversation_id, messages) VALUES ($1, $2, $3)`, id, conversationID, messages)
	}
	return id, err
}

// EndTurnWithAnswers stores how a turn ended together with what it has to say in chats, both or neither: a
// turn that a restart cut and that goes on has said nothing yet. A message that has its answer gets no other.
func (d *DB) EndTurnWithAnswers(ctx context.Context, turnID string, status protocol.TurnStatus, errCode, errMsg string, durationMS *int64, answers []ChatAnswer) error {
	answers = slices.SortedFunc(slices.Values(answers), func(a, b ChatAnswer) int { return cmp.Compare(a.ConversationID, b.ConversationID) })
	return pgx.BeginFunc(ctx, d.pool, func(tx pgx.Tx) error {
		if _, err := updateTurnStatus(ctx, tx, turnID, status, errCode, errMsg, durationMS); err != nil {
			return err
		}
		for _, a := range answers {
			for _, text := range []*string{&a.Text, &a.Reason, &a.Author} {
				*text = strings.ReplaceAll(*text, "\x00", "") // Postgres refuses it, and the turn could never end
			}
			ending, err := json.Marshal(a)
			if err != nil {
				return fmt.Errorf("store chat answer: %w", err)
			}
			messages := answered(a.MessageIDs, turnID)
			id, err := chatAnswerRow(ctx, tx, a.ConversationID, messages)
			if err == nil && id != "" {
				_, err = tx.Exec(ctx, `UPDATE chat_answers SET ending = $2, messages = ARRAY(SELECT DISTINCT unnest(messages || $3)) WHERE id = $1 AND ending IS NULL`,
					id, ending, messages)
			}
			if err != nil {
				return fmt.Errorf("store chat answer: %w", err)
			}
		}
		return nil
	})
}

// TakeChatAnswers claims what turns ended with and what is not dealt with, each for one caller, for as long
// as claim. A caller that stops before it is done loses the claim, and the next one goes on after what is
// sent. An ending waits while a reply of the captain's own is being sent.
func (d *DB) TakeChatAnswers(ctx context.Context, claim time.Duration, limit int) ([]ChatAnswer, error) {
	rows, err := d.pool.Query(ctx, `
		WITH due AS (
			SELECT id FROM chat_answers WHERE ending IS NOT NULL AND settled_at IS NULL AND try_at <= clock_timestamp()
			ORDER BY created_at LIMIT $2 FOR UPDATE SKIP LOCKED
		)
		UPDATE chat_answers a SET holder = 'ending', claim = a.claim + 1, tries = a.tries + 1, try_at = clock_timestamp() + make_interval(secs => $1)
		FROM due WHERE a.id = due.id
		RETURNING a.id, a.conversation_id, a.ending, a.reply_error, a.parts, a.claim, a.tries`, claim.Seconds(), limit)
	if err != nil {
		return nil, fmt.Errorf("take chat answers: %w", err)
	}
	out, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (a ChatAnswer, err error) {
		var ending []byte
		if err := row.Scan(&a.ID, &a.ConversationID, &ending, &a.ReplyError, &a.Parts, &a.Claim, &a.Tries); err != nil {
			return a, err
		}
		return a, json.Unmarshal(ending, &a)
	})
	if err != nil {
		return nil, fmt.Errorf("take chat answers: %w", err)
	}
	return out, nil
}

// BeginChatReply claims the row of a message for a reply of the captain's own. It goes before the ending of
// the turn, unless that is being sent right now (ErrChatBusy: wait). After a reply that is not complete it
// goes on with that one: what is in the chat stays, the rest follows.
func (d *DB) BeginChatReply(ctx context.Context, a ChatAnswer, contentKey string, claim time.Duration) (ChatAnswer, error) {
	err := pgx.BeginFunc(ctx, d.pool, func(tx pgx.Tx) (err error) {
		if a.ID, err = chatAnswerRow(ctx, tx, a.ConversationID, answered(a.MessageIDs, a.TurnID)); err != nil {
			return err
		}
		if a.ID == "" {
			return ErrNotFound
		}
		var holder string
		if err := tx.QueryRow(ctx, `SELECT CASE WHEN try_at > clock_timestamp() THEN holder ELSE '' END FROM chat_answers WHERE id = $1`, a.ID).Scan(&holder); err != nil {
			return err
		}
		switch holder {
		case contentKey:
			return ErrChatReplyRunning
		case "", "ending":
		default:
			return ErrChatBusy
		}
		return tx.QueryRow(ctx, `UPDATE chat_answers SET holder = $2, claim = claim + 1,
				tries = tries - CASE WHEN holder = 'ending' AND try_at > clock_timestamp() THEN 1 ELSE 0 END, -- it was not tried
				try_at = clock_timestamp() + make_interval(secs => $3),
				replies = replies + CASE WHEN reply_error = '' THEN 1 ELSE 0 END, reply_error = 'the server stopped while it was being sent'
			WHERE id = $1 RETURNING replies, parts, claim`, a.ID, contentKey, claim.Seconds()).Scan(&a.Reply, &a.Parts, &a.Claim)
	})
	if err != nil {
		return a, fmt.Errorf("begin chat reply: %w", err)
	}
	return a, nil
}

// EndChatReply gives the row back after a reply of the captain's own. With a failure the reply stays open.
func (d *DB) EndChatReply(ctx context.Context, a ChatAnswer, failure string) error {
	if _, err := d.pool.Exec(ctx, `UPDATE chat_answers SET holder = '', try_at = clock_timestamp(), reply_error = $3 WHERE id = $1 AND claim = $2`,
		a.ID, a.Claim, failure); err != nil {
		return fmt.Errorf("end chat reply: %w", err)
	}
	return nil
}

// KeepChatAnswer extends the claim before a message is sent. False: somebody else has the row by now, and
// nothing more may be sent.
func (d *DB) KeepChatAnswer(ctx context.Context, a ChatAnswer, claim time.Duration) (bool, error) {
	tag, err := d.pool.Exec(ctx, `UPDATE chat_answers SET holder = CASE holder WHEN 'ending' THEN 'ending-sending' ELSE holder END,
			try_at = GREATEST(try_at, clock_timestamp() + make_interval(secs => $3))
		WHERE id = $1 AND claim = $2 AND holder <> ''`, a.ID, a.Claim, claim.Seconds())
	if err != nil {
		return false, fmt.Errorf("keep chat answer: %w", err)
	}
	return tag.RowsAffected() == 1, nil
}

// ChatPartSent notes a message that is in the chat.
func (d *DB) ChatPartSent(ctx context.Context, id, entry string) error {
	if _, err := d.pool.Exec(ctx, `UPDATE chat_answers SET parts = array_append(parts, $2) WHERE id = $1`, id, entry); err != nil {
		return fmt.Errorf("note a sent chat message: %w", err)
	}
	return nil
}

// SettleChatAnswer ends the ending of a turn: it is in the chat, or, with failure, it never will be.
func (d *DB) SettleChatAnswer(ctx context.Context, a ChatAnswer, failure string) error {
	if _, err := d.pool.Exec(ctx, `UPDATE chat_answers SET holder = '', settled_at = clock_timestamp(), error = $3 WHERE id = $1 AND claim = $2`,
		a.ID, a.Claim, failure); err != nil {
		return fmt.Errorf("settle chat answer: %w", err)
	}
	return nil
}

// ReleaseChatAnswer gives the claim back after a failure: the next try is after the wait.
func (d *DB) ReleaseChatAnswer(ctx context.Context, a ChatAnswer, wait time.Duration, failure string) error {
	if _, err := d.pool.Exec(ctx, `UPDATE chat_answers SET holder = '', try_at = clock_timestamp() + make_interval(secs => $3), error = $4 WHERE id = $1 AND claim = $2`,
		a.ID, a.Claim, wait.Seconds(), failure); err != nil {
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
	if err := d.pool.QueryRow(ctx, `SELECT COALESCE((SELECT MAX(seq) FROM thread_blocks WHERE turn_id = $1), 0) FROM turns WHERE id = $1`, turnID).Scan(&seq); err != nil {
		return mapNotFound(err)
	}
	_, err := d.UpsertBlock(ctx, protocol.ChatBlock{ID: id, ThreadID: threadID, TurnID: turnID, Kind: protocol.BlockKindError, Seq: seq, Code: code, Message: message})
	return err
}
