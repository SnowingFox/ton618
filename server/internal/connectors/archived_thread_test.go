package connectors

import (
	"context"
	"strings"
	"testing"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// A chat whose thread is archived hears that its waiting message was not read (TON-645). When the thread goes on, only the
// typing sign goes, as before.
func TestAnArchivedThreadTellsItsChat(t *testing.T) {
	h, is, _ := newIntegrationHarness(t, nil)
	stream := h.start(t)
	stream.push(t, larkEvent("ev-1", "om_1", "oc_dm", "p2p", "ou_me", "text", `{"text":"hi"}`, ""))
	got := h.sender.wait(t)
	th, err := is.GetThread(context.Background(), got.threadID)
	if err != nil {
		t.Fatal(err)
	}
	conv, ok := h.store.convByKey("lark:oc_dm")
	if !ok {
		t.Fatal("no conversation")
	}
	source := &protocol.MessageSource{Kind: protocol.MessageSourceConnector, Via: "lark", ConversationID: conv.ID, ExternalMessageID: "om_1"}
	before := h.api.replyCount()
	h.m.NotifyMessagesDropped(th, []*protocol.MessageSource{source}, true, db.ReasonThreadArchived)
	if n := h.api.replyCount(); n != before {
		t.Fatalf("%d replies for a thread that goes on, want none", n-before)
	}
	th.Archived = true
	h.m.NotifyMessagesDropped(th, []*protocol.MessageSource{source}, true, db.ReasonThreadArchived)
	if n := h.api.replyCount(); n != before+1 || !strings.Contains(h.api.lastReply(t).content, chatTurnFailedText) {
		t.Fatalf("%d replies, last %+v", n-before, h.api.lastReply(t))
	}
}
