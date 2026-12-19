package connectors

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/turn"
)

type failingIssues struct{}

func (failingIssues) CreateIssueFromChat(context.Context, protocol.Connector, string, string, string) (protocol.Issue, string, error) {
	return protocol.Issue{}, "", errors.New(`pq: duplicate key value violates unique constraint "issues_workspace_code"`)
}

// TON-133 L10: a failed /issue tells the chat something plain; the database error only goes
// to the connector notice that the bot's managers see in galaxia.
func TestLarkIssueErrorStaysOutOfTheChat(t *testing.T) {
	h, _, ids, _ := bindingHarness(t, protocol.LarkConnectorConfig{AppID: "cli", AppSecret: "s"})
	h.m.deps.Issues = failingIssues{}
	ids.links["conn-lark|ou_ada"] = "user-ada"
	ids.members["ws-1|user-ada"] = true
	stream := h.start(t)
	stream.push(t, larkEvent("e1", "om_1", "oc_dm", "p2p", "ou_ada", "text", `{"text":"/issue Fix login"}`, ""))
	waitFor(t, "issue reply", func() bool { return h.api.replyCount() == 1 })
	txt := replyText(t, h.api.lastReply(t))
	if txt != larkGenericIssueError || strings.Contains(txt, "pq:") || strings.Contains(txt, "constraint") {
		t.Fatalf("chat got %q", txt)
	}
	waitFor(t, "connector notice", func() bool {
		c, _ := h.store.GetConnector(context.Background(), "conn-lark")
		return strings.Contains(c.LastError, "duplicate key")
	})
}

// idleSender refuses input while "another person's turn" runs, like the coordinator does
// (turn.ErrTurnOwnerOnly wraps ErrTurnAlreadyActive), until that turn ends.
type idleSender struct {
	*fakeSender
	mu    sync.Mutex
	busy  bool
	idle  chan struct{}
	waits int
}

func (s *idleSender) SendOrSteer(ctx context.Context, threadID string, in turn.StartTurnInput) (turn.SendResult, error) {
	s.mu.Lock()
	busy := s.busy
	s.mu.Unlock()
	if busy {
		return turn.SendResult{}, turn.ErrTurnAlreadyActive
	}
	return s.fakeSender.SendOrSteer(ctx, threadID, in)
}

func (s *idleSender) WaitThreadIdle(ctx context.Context, _ string) error {
	s.mu.Lock()
	s.waits++
	s.mu.Unlock()
	select {
	case <-s.idle:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// A message that arrives while the thread's live turn acts for someone else waits for that
// turn to end and then starts its own turn, as its own sender; it is not dropped after a few
// seconds of retries.
func TestLarkDeliveryWaitsForAnotherPersonsTurn(t *testing.T) {
	sender := &idleSender{fakeSender: newFakeSender(), busy: true, idle: make(chan struct{})}
	h, _ := newLarkHarnessWith(t, protocol.LarkConnectorConfig{AppID: "cli", AppSecret: "s", AllowedUsers: []string{"ou_me"}}, func(d *Deps) {
		d.Sender = sender
		d.SendRetryDelay = time.Millisecond
	})
	h.sender = sender.fakeSender
	stream := h.start(t)
	stream.push(t, larkEvent("e1", "om_1", "oc_dm", "p2p", "ou_me", "text", `{"text":"hi"}`, ""))
	waitFor(t, "a wait for the live turn", func() bool {
		sender.mu.Lock()
		defer sender.mu.Unlock()
		return sender.waits > 0
	})
	time.Sleep(100 * time.Millisecond) // far longer than 10 retries at 1ms
	if sender.fakeSender.count() != 0 {
		t.Fatal("delivered into a turn that acts for someone else")
	}
	sender.mu.Lock()
	sender.busy = false
	sender.mu.Unlock()
	close(sender.idle)
	got := sender.fakeSender.wait(t)
	if got.userID != "user-me" {
		t.Fatalf("delivered as %q, want the sender", got.userID)
	}
}

// When a Lark person's turn fails before it runs (e.g. a model only the captain's owner may
// use), the chat gets one short line and the reason goes to the connector notice.
func TestLarkTurnLaunchFailureIsGenericInChat(t *testing.T) {
	h, is, c := newIntegrationHarness(t, nil)
	stream := h.start(t)
	stream.push(t, larkEvent("ev-1", "om_1", "oc_dm", "p2p", "ou_me", "text", `{"text":"hi"}`, ""))
	got := h.sender.wait(t)
	th, err := is.GetThread(context.Background(), got.threadID)
	if err != nil {
		t.Fatal(err)
	}
	before := h.api.replyCount()
	tr := protocol.TurnRecord{ID: "turn-1", ThreadID: th.ID, UserID: "user-me",
		Source: &protocol.MessageSource{Kind: protocol.MessageSourceConnector, Via: "lark", Author: "Me"}}
	h.m.NotifyTurnLaunchFailed(th, tr, "personal_route_not_yours", errors.New("this model uses Olive's personal API key: pick your own model"))
	waitFor(t, "chat notice", func() bool { return h.api.replyCount() == before+1 })
	if txt := replyText(t, h.api.lastReply(t)); txt != larkTurnFailedText || strings.Contains(txt, "Olive") {
		t.Fatalf("chat got %q", txt)
	}
	if conn, _ := h.store.GetConnector(context.Background(), c.ID); !strings.Contains(conn.LastError, "personal API key") {
		t.Fatalf("notice %q should carry the reason", conn.LastError)
	}
	// Not for the captain's own threads, nor turns nobody sent from chat.
	h.m.NotifyTurnLaunchFailed(protocol.Thread{ID: c.BotID, IsCaptain: true}, tr, "x", errors.New("x"))
	h.m.NotifyTurnLaunchFailed(th, protocol.TurnRecord{ID: "turn-2", ThreadID: th.ID}, "x", errors.New("x"))
	time.Sleep(50 * time.Millisecond)
	if h.api.replyCount() != before+1 {
		t.Fatal("notified a chat for a turn it did not start")
	}
}

func (s *memStore) GetConversationByThread(_ context.Context, threadID string) (protocol.ExternalConversation, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, c := range s.convs {
		if c.ThreadID == threadID {
			return c, nil
		}
	}
	return protocol.ExternalConversation{}, errors.New("not found")
}
