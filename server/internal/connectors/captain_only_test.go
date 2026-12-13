package connectors

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// threadStore is a memStore that also knows threads, so the manager can check that a
// connector's bot is a captain (as the real *db.DB does).
type threadStore struct {
	*memStore
	tmu     sync.Mutex
	threads map[string]protocol.Thread
}

func (s *threadStore) GetThread(_ context.Context, id string) (protocol.Thread, error) {
	s.tmu.Lock()
	defer s.tmu.Unlock()
	t, ok := s.threads[id]
	if !ok {
		return protocol.Thread{}, db.ErrNotFound
	}
	return t, nil
}

func (s *threadStore) setThread(t protocol.Thread) {
	s.tmu.Lock()
	defer s.tmu.Unlock()
	s.threads[t.ID] = t
}

func newCaptainHarness(t *testing.T, bot protocol.Thread) (*larkHarness, *threadStore, protocol.Connector) {
	t.Helper()
	var ts *threadStore
	h, c := newLarkHarnessWith(t, protocol.LarkConnectorConfig{AppID: "cli_test", AppSecret: "s3cret", Domain: "feishu", AllowedUsers: []string{"ou_me"}}, func(d *Deps) {
		ts = &threadStore{memStore: d.Store.(*memStore), threads: map[string]protocol.Thread{}}
		d.Store = ts
	})
	bot.ID = c.BotID
	ts.setThread(bot)
	return h, ts, c
}

func TestLarkMessagesRouteToTheBoundCaptain(t *testing.T) {
	h, _, c := newCaptainHarness(t, protocol.Thread{IsCaptain: true})
	stream := h.start(t)
	stream.push(t, larkEvent("ev-1", "om_1", "oc_dm", "p2p", "ou_me", "text", `{"text":"start a crew for the login bug"}`, ""))
	got := h.sender.wait(t)
	if got.threadID != c.BotID {
		t.Fatalf("delivered to %q, want the captain %q", got.threadID, c.BotID)
	}
	conv, ok := h.store.convByKey("lark:oc_dm")
	if !ok || conv.ThreadID != c.BotID {
		t.Fatalf("conversation should belong to the captain: %+v", conv)
	}
}

func TestLarkConnectorOnNonCaptainNeverStarts(t *testing.T) {
	// A crew thread (its captain_id names a captain) cannot be connected.
	h, _, c := newCaptainHarness(t, protocol.Thread{CaptainID: "cap-1", CrewOfCaptain: true})
	h.m.Start(context.Background())
	select {
	case <-h.stream:
		t.Fatal("a Lark stream started for a connector bound to a crew thread")
	case <-time.After(150 * time.Millisecond):
	}
	st, lastErr := h.store.status(c.ID)
	if st != protocol.ConnectorStatusError || !strings.Contains(lastErr, "only captains") {
		t.Fatalf("status = %q %q, want error mentioning captains", st, lastErr)
	}
}

func TestLarkDeliveryStopsWhenCaptainIsDemoted(t *testing.T) {
	h, ts, c := newCaptainHarness(t, protocol.Thread{IsCaptain: true})
	stream := h.start(t)
	// The captain is demoted to a plain thread while its runner is live.
	ts.setThread(protocol.Thread{ID: c.BotID})
	stream.push(t, larkEvent("ev-2", "om_2", "oc_dm", "p2p", "ou_me", "text", `{"text":"hello"}`, ""))
	time.Sleep(150 * time.Millisecond)
	if n := h.sender.count(); n != 0 {
		t.Fatalf("a demoted captain still received %d Lark message(s)", n)
	}
	if err := h.m.checkCaptain(context.Background(), c); err == nil || !strings.Contains(err.Error(), "not a captain") {
		t.Fatalf("checkCaptain = %v", err)
	}
}

// A reply that read the conversation before a newer message arrived must not revert that
// message's reply target or typing reaction when it clears its own typing indicator.
func TestClearTypingKeepsNewerMessageMeta(t *testing.T) {
	h, _, c := newCaptainHarness(t, protocol.Thread{IsCaptain: true})
	conv, _ := h.store.UpsertExternalConversation(context.Background(), protocol.ExternalConversation{
		ConnectorID: c.ID, ExternalKey: "lark:oc_dm",
		Meta: protocol.ExternalConversationMeta{ReplyToMessageID: "om_1", TypingMessageID: "om_1", TypingReactionID: "re_1"},
	})
	stale := conv
	// Message 2 arrives and records its own reply target and reaction.
	_, _ = h.store.UpsertExternalConversation(context.Background(), protocol.ExternalConversation{
		ConnectorID: c.ID, ExternalKey: "lark:oc_dm",
		Meta: protocol.ExternalConversationMeta{ReplyToMessageID: "om_2", TypingMessageID: "om_2", TypingReactionID: "re_2"},
	})
	h.m.clearLarkTyping(context.Background(), h.api, stale)
	got, _ := h.store.GetExternalConversation(context.Background(), conv.ID)
	if got.Meta.ReplyToMessageID != "om_2" || got.Meta.TypingReactionID != "re_2" {
		t.Fatalf("stale clear reverted newer meta: %+v", got.Meta)
	}
}

// Allow-listed senders (no linked account) run as the captain's creator, not the server's
// local default user (who is not a member of other workspaces).
func TestAllowListedSenderRunsAsCaptainOwner(t *testing.T) {
	h, _, c := newCaptainHarness(t, protocol.Thread{IsCaptain: true, CreatedByUserID: "user-owner"})
	stream := h.start(t)
	stream.push(t, larkEvent("ev-o", "om_o", "oc_dm", "p2p", "ou_me", "text", `{"text":"hi"}`, ""))
	got := h.sender.wait(t)
	if got.threadID != c.BotID || got.userID != "user-owner" {
		t.Fatalf("delivered to %q as %q, want captain as user-owner", got.threadID, got.userID)
	}
}

// connectors.updated carries the connector's workspace, so a status change reaches that
// workspace's clients on a multi-workspace server (untagged events only reach "default").
func TestConnectorEventsAreTaggedWithWorkspace(t *testing.T) {
	h, _, _ := newCaptainHarness(t, protocol.Thread{IsCaptain: true})
	h.start(t)
	h.bc.mu.Lock()
	defer h.bc.mu.Unlock()
	if len(h.bc.events) == 0 {
		t.Fatal("no events")
	}
	for _, ev := range h.bc.events {
		if ev.Type == protocol.ConnectorsUpdatedEvent && ev.WorkspaceID != "ws-1" {
			t.Fatalf("event without the connector's workspace: %+v", ev)
		}
	}
}
