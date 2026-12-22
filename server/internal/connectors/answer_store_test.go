package connectors

import (
	"context"
	"fmt"
	"slices"
	"sync"
	"time"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// memAnswers keeps chat answers in memory, for tests about what is said where. What two servers and a
// crash do to them is tested on Postgres (chat_answers_test.go).
type memAnswers struct {
	amu     sync.Mutex
	waiting []db.ChatAnswer
	replies []db.ChatAnswer
	settled map[string]string
	lines   []string // error lines in threads
}

func (s *memAnswers) TakeChatAnswers(context.Context, time.Duration, int) ([]db.ChatAnswer, error) {
	s.amu.Lock()
	defer s.amu.Unlock()
	out := s.waiting
	s.waiting = nil
	for i := range out {
		out[i].Tries = 1
		for _, r := range s.replies {
			if r.ConversationID == out[i].ConversationID && slices.ContainsFunc(r.MessageIDs, func(id string) bool { return slices.Contains(out[i].MessageIDs, id) }) {
				out[i].Parts = []string{r.Entry("said")}
			}
		}
	}
	return out, nil
}

func (s *memAnswers) BeginChatReply(_ context.Context, a db.ChatAnswer, _ string, _ time.Duration) (db.ChatAnswer, error) {
	s.amu.Lock()
	defer s.amu.Unlock()
	a.ID, a.Reply = fmt.Sprintf("reply-%d", len(s.replies)), 1
	s.replies = append(s.replies, a)
	return a, nil
}

func (s *memAnswers) EndChatReply(context.Context, db.ChatAnswer, string) error { return nil }
func (s *memAnswers) KeepChatAnswer(context.Context, db.ChatAnswer, time.Duration) (bool, error) {
	return true, nil
}
func (s *memAnswers) ChatPartSent(context.Context, string, string) error { return nil }
func (s *memAnswers) SettleChatAnswer(_ context.Context, a db.ChatAnswer, failure string) error {
	s.amu.Lock()
	defer s.amu.Unlock()
	if s.settled == nil {
		s.settled = map[string]string{}
	}
	s.settled[a.ID] = failure
	return nil
}
func (s *memAnswers) ReleaseChatAnswer(ctx context.Context, a db.ChatAnswer, _ time.Duration, failure string) error {
	return s.SettleChatAnswer(ctx, a, failure)
}
func (s *memAnswers) PruneChatAnswers(context.Context, time.Duration) error { return nil }
func (s *memAnswers) AddTurnError(_ context.Context, _, _, _, _, message string) error {
	s.amu.Lock()
	defer s.amu.Unlock()
	s.lines = append(s.lines, message)
	return nil
}

func (s *memAnswers) put(answers []db.ChatAnswer) {
	s.amu.Lock()
	defer s.amu.Unlock()
	for i := range answers {
		answers[i].ID = answers[i].TurnID + "|" + answers[i].ConversationID
	}
	for _, a := range answers {
		delete(s.settled, a.ID)
	}
	s.waiting = append(s.waiting, answers...)
}

func (s *memAnswers) done(answers []db.ChatAnswer) bool {
	s.amu.Lock()
	defer s.amu.Unlock()
	return !slices.ContainsFunc(answers, func(a db.ChatAnswer) bool { _, ok := s.settled[a.ID]; return !ok })
}

// endTurn does what the coordinator does when a turn ends, and sends the answers.
func (m *Manager) endTurn(answers []db.ChatAnswer) {
	store := m.deps.Store.(interface {
		put([]db.ChatAnswer)
		done([]db.ChatAnswer) bool
	})
	store.put(answers)
	m.takeAnswers()
	for end := time.Now().Add(5 * time.Second); !store.done(answers) && time.Now().Before(end); {
		time.Sleep(time.Millisecond) // the manager's own loop may have taken them
	}
}

func (m *Manager) turnEnded(th protocol.Thread, tr protocol.TurnRecord, status protocol.TurnStatus, text string, steers ...*protocol.MessageSource) {
	how := map[protocol.TurnStatus]db.ChatAnswerStatus{protocol.TurnStatusCompleted: db.ChatAnswerCompleted, protocol.TurnStatusFailed: db.ChatAnswerFailed,
		protocol.TurnStatusCancelled: db.ChatAnswerNothingToDo}[status]
	m.endTurn(db.ChatAnswersFor(th, tr.ID, how, text, tr.ErrorMessage, append([]*protocol.MessageSource{tr.Source}, steers...)...))
}

func (m *Manager) turnNotStarted(th protocol.Thread, tr protocol.TurnRecord, _ string, err error) {
	m.endTurn(db.ChatAnswersFor(th, tr.ID, db.ChatAnswerNotStarted, "", err.Error(), tr.Source))
}
