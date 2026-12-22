package connectors

import (
	"context"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// A chat message that waits for an update is delivered once, and the chat says that it waits
// (TON-386).
func TestHeldChatMessageTellsTheChat(t *testing.T) {
	h := newSlackHarness(t, protocol.Thread{IsCaptain: true, Title: "Atlas", TargetID: "tgt-1", BotHome: "/home/atlas"})
	h.ids.links["conn-slack|U_ADA"] = "user-ada"
	h.ids.members["ws-1|user-ada"] = true
	h.sender.held = true
	push := h.start(t)
	_ = push(context.Background(), slackRawEvent{TS: "1.1", Channel: "D_ADA", ChanType: "im", User: "U_ADA", Text: "hello"})
	h.sender.wait(t)
	deadline := time.Now().Add(3 * time.Second)
	for h.slack.sentCount() == 0 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if got := h.slack.lastSent(); !got.IsNotice || got.Text != protocol.TurnHoldMessage {
		t.Fatalf("sent to the chat: %+v", got)
	}
	if h.sender.count() != 1 {
		t.Fatalf("%d deliveries, want 1", h.sender.count())
	}
}
