package api

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// socketCauses takes a thread socket's commands and records who caused each.
type socketCauses struct{ got chan string }

func (s socketCauses) note(ctx context.Context, what string) error {
	s.got <- what + " " + auth.CauseFrom(ctx)
	return nil
}
func (s socketCauses) ActiveTurnID(string) string { return "" }
func (s socketCauses) CancelTurn(ctx context.Context, _ string) error {
	return s.note(ctx, "cancel")
}
func (s socketCauses) SteerTurn(ctx context.Context, _, _ string) error { return s.note(ctx, "steer") }
func (s socketCauses) DecideApproval(ctx context.Context, _, _ string, _ protocol.ApprovalDecision) error {
	return s.note(ctx, "approve")
}
func (s socketCauses) AnswerQuestion(ctx context.Context, _, _ string, _ protocol.QuestionAnswers, _ bool) error {
	return s.note(ctx, "answer")
}
func (s socketCauses) DecidePlan(ctx context.Context, _, _ string, _ protocol.PlanDecision, _, _ string) error {
	return s.note(ctx, "plan")
}

// What a person sends over a thread's socket is their own doing, as over HTTP. An agent on their computer uses their
// sign-in and names its thread: that confirms nobody.
func TestAThreadSocketNamesThePersonBehindIt(t *testing.T) {
	f := newWSFixture(t)
	took := socketCauses{got: make(chan string, 1)}
	f.hub.SetActions(took)
	for name, tc := range map[string]struct {
		header http.Header
		want   string
	}{
		"the person":         {nil, f.owner.ID},
		"an agent of theirs": {http.Header{ActingThreadHeader: {f.thread.ID}}, ""},
	} {
		t.Run(name, func(t *testing.T) {
			conn, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(f.ts.URL, "http")+"/ws/threads/"+f.thread.ID+"?token="+f.ownerSess, tc.header)
			if err != nil {
				t.Fatal(err)
			}
			defer conn.Close()
			for what, msg := range map[string]map[string]any{
				"steer":   {"type": "turn.steer", "text": "one more thing"},
				"approve": {"type": "approval.decide", "approvalId": "a", "decision": "approve"},
				"answer":  {"type": "question.answer", "questionId": "q"},
				"plan":    {"type": "plan.decide", "planId": "p", "decision": "approve"},
			} {
				msg["threadId"] = f.thread.ID
				if err := conn.WriteJSON(msg); err != nil {
					t.Fatal(err)
				}
				select {
				case got := <-took.got:
					if got != what+" "+tc.want {
						t.Errorf("%q, want the cause %q", got, tc.want)
					}
				case <-time.After(5 * time.Second):
					t.Fatalf("%s did not arrive", what)
				}
			}
		})
	}
}
