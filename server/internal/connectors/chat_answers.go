package connectors

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/errkind"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// What a turn has to say in a chat is stored when the turn ends (turn.Coordinator, table chat_answers). A
// server that serves takes it from there and sends it: the one that ran the turn, or after a hot reload the
// new one (TON-395). When it is unclear whether a message arrived, it is sent again: twice is better than
// never, and Lark drops the second one within an hour.

// ChatAnswerStore keeps the answers (satisfied by *db.DB).
type ChatAnswerStore interface {
	TakeChatAnswers(ctx context.Context, claim time.Duration, limit int) ([]db.ChatAnswer, error)
	BeginChatReply(ctx context.Context, a db.ChatAnswer, claim time.Duration) (db.ChatAnswer, error)
	RetryChatReply(ctx context.Context, conversationID, id string, claim time.Duration) (db.ChatAnswer, error)
	SaveChatMessages(ctx context.Context, a db.ChatAnswer, messages []string) (bool, error)
	KeepChatAnswer(ctx context.Context, a db.ChatAnswer, claim time.Duration) (bool, error)
	ChatMessagesSent(ctx context.Context, id string, n int) error
	SettleChatAnswer(ctx context.Context, a db.ChatAnswer, failure string) error
	ReleaseChatAnswer(ctx context.Context, a db.ChatAnswer, wait time.Duration, failure string) error
	PruneChatAnswers(ctx context.Context, maxAge time.Duration) error
	AddTurnError(ctx context.Context, threadID, turnID, id, code, message string) error
}

const (
	answersEvery   = 2 * time.Second // how soon an answer from another server is seen
	answersAtOnce  = 8
	answerTimeout  = 5 * time.Minute
	answersKept    = 7 * 24 * time.Hour
	answersClosing = 2 * time.Second // how long Close waits for messages on their way
)

// answerWaits are the pauses after a failed send. After the last try the thread says that the answer did
// not arrive.
var answerWaits = []time.Duration{5 * time.Second, 20 * time.Second, time.Minute, 3 * time.Minute}

// errAnswerOld: it could not be sent for a day (db.ChatAnswer.Old).
var errAnswerOld = errors.New("it is more than a day old")

// answerSending is the state of the loop that sends answers.
type answerSending struct {
	wake    chan struct{}
	running sync.WaitGroup // the loop and every answer it sends
	sending atomic.Int32
	failing atomic.Bool // the last look into the database failed
}

// SendAnswers looks for stored answers now. After Close it does nothing: another server sends them.
func (m *Manager) SendAnswers() {
	select {
	case m.answers.wake <- struct{}{}:
	default:
	}
}

func (m *Manager) startAnswers() {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed {
		return
	}
	m.answers.running.Add(1)
	go func() {
		defer m.answers.running.Done()
		_ = m.deps.Store.PruneChatAnswers(m.baseCtx, answersKept)
		tick := time.NewTicker(answersEvery)
		defer tick.Stop()
		for m.baseCtx.Err() == nil {
			m.takeAnswers()
			select {
			case <-m.baseCtx.Done():
			case <-tick.C:
			case <-m.answers.wake:
			}
		}
	}()
}

func (m *Manager) waitForAnswers(ctx context.Context) {
	done := make(chan struct{})
	go func() {
		m.answers.running.Wait()
		close(done)
	}()
	select {
	case <-done:
	case <-ctx.Done():
	case <-time.After(answersClosing):
	}
}

// takeAnswers starts sending what waits. What it has taken it sends, also when the manager closes.
func (m *Manager) takeAnswers() {
	room := answersAtOnce - int(m.answers.sending.Load())
	if room <= 0 {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	list, err := m.deps.Store.TakeChatAnswers(ctx, answerClaim, room)
	if err != nil {
		if !m.answers.failing.Swap(true) {
			m.log.Printf("chat answers wait: %s", errkind.Of(err))
		}
		return
	}
	m.answers.failing.Store(false)
	for _, a := range list {
		m.answers.running.Add(1)
		m.answers.sending.Add(1)
		go func() {
			defer m.answers.running.Done()
			defer m.answers.sending.Add(-1)
			m.sendAnswer(a)
		}()
	}
}

func (m *Manager) sendAnswer(a db.ChatAnswer) {
	ctx, cancel := context.WithTimeout(context.Background(), answerTimeout)
	defer cancel()
	settle := func(failure string) {
		_ = m.save("settle an answer", func(ctx context.Context) error {
			if failure != "" {
				if err := m.tellThread(ctx, a, failure); err != nil {
					return err
				}
			}
			return m.deps.Store.SettleChatAnswer(ctx, a, failure)
		})
	}
	if n := len(a.Messages); n > 0 && a.Sent == n {
		settle("") // all of it is in the chat, only that was not noted
		return
	}
	if a.Own {
		settle(a.Error) // its agent can't retry it any more
		return
	}
	err := errors.New("the server stopped each time it was being sent")
	if a.Tries <= len(answerWaits)+1 {
		err = m.answerChat(ctx, &a)
	}
	switch {
	case errors.Is(err, errAnswerTaken):
		return
	case err == nil:
		settle("")
		return
	}
	m.log.Printf("thread %s: the answer of turn %s did not reach its chat (try %d): %s", a.ThreadID, a.TurnID, a.Tries, errkind.Of(err))
	if a.Tries <= len(answerWaits) && !errors.Is(err, ErrConnectorDisabled) && !errors.Is(err, errAnswerOld) {
		_ = m.save("keep an answer", func(ctx context.Context) error {
			return m.deps.Store.ReleaseChatAnswer(ctx, a, answerWaits[a.Tries-1], err.Error())
		})
		return
	}
	settle(err.Error())
}

// answerChat sends what the turn has to say. Personal captains answer with `ton connectors reply`; the text
// a turn ends with goes to a bound group only, and only when the captain has not replied there itself.
func (m *Manager) answerChat(ctx context.Context, a *db.ChatAnswer) error {
	conv, err := m.deps.Store.GetExternalConversation(ctx, a.ConversationID)
	if err != nil {
		return ignoreGone(err)
	}
	c, err := m.deps.Store.GetConnector(ctx, conv.ConnectorID)
	if err != nil {
		return ignoreGone(err)
	}
	bound, err := m.isBoundConversationForThread(ctx, c, conv, a.ThreadID)
	if err != nil {
		return err
	}
	text, kind := "", "bot"
	switch {
	case a.Replied && len(a.Messages) == 0:
	case a.Status == db.ChatAnswerCompleted && bound:
		text = strings.TrimSpace(a.Text)
	case a.Status == db.ChatAnswerFailed && bound:
		text = chatTurnFailedText
	case a.Status == db.ChatAnswerNotStarted && (bound || a.Integration):
		text, kind = chatTurnFailedText, "connector"
	}
	p, ok := m.provider(c.Kind)
	if !ok || (!c.Enabled && text == "") {
		return nil // GitHub gets only the agent's own replies
	}
	target := conv.Meta.ReplyToMessageID
	if n := len(a.MessageIDs); n > 0 {
		target = a.MessageIDs[n-1]
		for _, id := range a.MessageIDs[:n-1] {
			m.clearChatTypingForMessage(ctx, p, c, conv, id)
		}
	}
	if text == "" {
		m.clearChatTypingForMessage(ctx, p, c, conv, target)
		return nil
	}
	if a.Old {
		m.clearChatTypingForMessage(ctx, p, c, conv, target)
		return errAnswerOld
	}
	if !c.Enabled {
		return ErrConnectorDisabled
	}
	if a.Status != db.ChatAnswerCompleted && a.Tries == 1 {
		verb := " failed: "
		if a.Status == db.ChatAnswerNotStarted {
			verb = " could not start a turn: "
		}
		m.setStatus(c.ID, protocol.ConnectorStatusRunning, "A message from "+firstNonEmpty(cleanProviderName(p, a.Author), "a chat")+verb+firstNonEmpty(a.Reason, "turn failed"))
	}
	_, err = m.sendReply(ctx, c, conv, ReplyInput{Text: text, ReplyToMessageID: target}, kind, a)
	return err
}

func ignoreGone(err error) error {
	if errors.Is(err, db.ErrNotFound) {
		return nil
	}
	return err
}

// tellThread adds a line to the turn, so its thread shows that a or a part of it may not be in the chat.
func (m *Manager) tellThread(ctx context.Context, a db.ChatAnswer, failure string) error {
	what := "This answer"
	if a.Own {
		what = "The agent's own reply"
	}
	how := what + " could not be sent: "
	if len(a.Messages) > 0 {
		how = fmt.Sprintf("%s is not confirmed (%d of %d messages are): ", what, a.Sent, len(a.Messages))
		if a.Own { // before the reason, which may be cut
			how += fmt.Sprintf("`ton connectors reply %s --retry %s` sends the rest. ", a.ConversationID, a.ID)
		}
	}
	if err := m.deps.Store.AddTurnError(ctx, a.ThreadID, a.TurnID, db.ChatAnswerBlockID(a.ID), "answer_not_delivered", truncateRunes(how+failure, 300)); err != nil {
		return ignoreGone(err)
	}
	if tg, ok := m.deps.Store.(ThreadGetter); ok && m.deps.Broadcaster != nil {
		if th, err := tg.GetThread(ctx, a.ThreadID); err == nil {
			m.deps.Broadcaster.BroadcastWorkspaceEvent(protocol.WorkspaceEvent{Type: "thread.updated", ThreadID: th.ID, Thread: &th})
		}
	}
	return nil
}
