package api

import (
	"context"
	"encoding/json"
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
				return a.Replied
			}
		}
		t.Fatal("the answer of the turn is not there")
		return false
	}
	path := "/api/connectors/conversations/" + f.conv.ID + "/reply"
	if !replied(func(tr protocol.TurnRecord) {
		p := turnP(f.intTh.ID, f.member.ID)
		p.TurnID = tr.ID
		rec := f.do(p, http.MethodPost, path, `{"text":"on it"}`)
		if rec.Code != http.StatusOK {
			t.Fatalf("reply: %d %s", rec.Code, rec.Body.String())
		}
		var res protocol.ConnectorReplyResult
		if err := json.Unmarshal(rec.Body.Bytes(), &res); err != nil || res.ReplyID == "" {
			t.Fatalf("no reply id: %s", rec.Body.String())
		}
		for body, want := range map[string]int{`{"retry":"` + res.ReplyID + `"}`: http.StatusOK, `{"retry":"nope"}`: http.StatusNotFound,
			`{"retry":"` + res.ReplyID + `","text":"x"}`: http.StatusBadRequest} {
			if rec := f.do(p, http.MethodPost, path, body); rec.Code != want {
				t.Fatalf("%s: %d %s, want %d", body, rec.Code, rec.Body.String(), want)
			}
		}
		if n := len(f.lark.replies); n != 1 {
			t.Fatalf("%d messages after a retry of a complete reply", n)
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
