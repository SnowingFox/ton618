package api

import (
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// TON-395: `ton connectors reply` is noted under its turn, so what the turn ends with is not sent on top. A
// person who writes there from ton618 changes nothing about the turn.
func TestReplyOfATurnIsNotedUnderIt(t *testing.T) {
	f := newLarkReachFixture(t, "workspace")
	ctx := context.Background()
	replied := func(send func(tr protocol.TurnRecord)) bool {
		t.Helper()
		tr, err := f.store.CreateTurn(ctx, protocol.TurnRecord{ThreadID: f.intTh.ID, UserMessage: "hi", Status: protocol.TurnStatusRunning,
			Source: &protocol.MessageSource{Kind: protocol.MessageSourceConnector, ConversationID: f.conv.ID, ExternalMessageID: "om_" + time.Now().Format("150405.000000000")}})
		if err != nil {
			t.Fatal(err)
		}
		send(tr)
		if err := f.store.EndTurnWithAnswers(ctx, tr.ID, protocol.TurnStatusCompleted, "", "", nil, db.ChatAnswersFor(f.intTh, tr.ID, db.ChatAnswerCompleted, "done", "", tr.Source)); err != nil {
			t.Fatal(err)
		}
		taken, err := f.store.TakeChatAnswers(ctx, time.Minute, 100)
		if err != nil {
			t.Fatal(err)
		}
		for _, a := range taken {
			if a.TurnID == tr.ID {
				return len(a.Parts) > 0
			}
		}
		t.Fatal("the answer of the turn is not there")
		return false
	}
	path := "/api/connectors/conversations/" + f.conv.ID + "/reply"
	if !replied(func(tr protocol.TurnRecord) {
		p := turnP(f.intTh.ID, f.member.ID)
		p.TurnID = tr.ID
		if rec := f.do(p, http.MethodPost, path, `{"text":"on it"}`); rec.Code != http.StatusOK {
			t.Fatalf("reply: %d %s", rec.Code, rec.Body.String())
		}
	}) {
		t.Error("the turn's own reply is not noted")
	}
	if replied(func(protocol.TurnRecord) {
		if rec := f.do(userP(f.owner), http.MethodPost, path, `{"text":"I'll look too"}`); rec.Code != http.StatusOK {
			t.Fatalf("reply of a person: %d %s", rec.Code, rec.Body.String())
		}
	}) {
		t.Error("a person's message counts as the turn's reply")
	}
}
