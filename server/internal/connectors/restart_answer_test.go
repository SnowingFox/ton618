package connectors

import (
	"context"
	"testing"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// The captain has answered the group itself when a planned stop cuts its turn. The turn does not go on, so the
// group never hears a second answer.
func TestAGroupHearsNoSecondAnswerAfterARestart(t *testing.T) {
	g := newChatGroup(t)
	ctx := context.Background()
	if _, err := g.store.Pool().Exec(ctx, `UPDATE threads SET harness_session_id = 'session' WHERE id = $1`, g.captain.ID); err != nil {
		t.Fatal(err)
	}
	first, err := g.store.StartThreadTurn(ctx, protocol.TurnRecord{ThreadID: g.captain.ID, UserID: db.DefaultUserID, UserMessage: "work", Harness: protocol.HarnessClaudeCode, Status: protocol.TurnStatusRunning,
		Source: &protocol.MessageSource{Kind: protocol.MessageSourceConnector, Via: "lark", ConversationID: g.conv.ID, ExternalMessageID: "om_1"}}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := g.reply(g.server(), first, "group reply"); err != nil {
		t.Fatal(err)
	}
	if err := g.store.EndCutTurn(ctx, first.ID, protocol.TurnStatusCancelled, "server_restarted", "", nil, true, db.GoOn{UserID: db.DefaultUserID, TargetID: g.captain.TargetID}); err != nil {
		t.Fatal(err)
	}
	list, err := g.store.TurnsToContinue(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, w := range list {
		if w.TurnID == first.ID {
			t.Error("the turn goes on")
		}
	}
	g.round(g.server())
	g.said("group reply")
}
