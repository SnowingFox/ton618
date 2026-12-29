package turn

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// A turn that money stopped names who can help and when it goes on by itself, whatever stopped it.
func TestMoneyStop(t *testing.T) {
	ada := []protocol.PauseRaiser{{UserID: "a", Name: "Ada"}}
	const jan = "2027-01-01T00:00:00Z"
	pause := func(code string) *protocol.WorkPause {
		return &protocol.WorkPause{Code: code, ResetsAt: jan, RaisedBy: ada}
	}
	for _, tc := range []struct {
		name, code      string
		billing, unpaid *protocol.WorkPause
		err             error
		want            moneyStop
	}{
		{"a refused model call at a cap", "member_cap", pause("member_cap"), nil, nil, moneyStop{jan, ada}},
		{"the hosted gateway's name for no credits", "model_out_of_credits", pause("out_of_credits"), nil, nil, moneyStop{jan, ada}},
		{"billing has another reason by now: only its people", "organization_cap", pause("member_cap"), nil, nil, moneyStop{"", ada}},
		{"a stopped sandbox keeps its own answer", "member_cap", nil, pause("member_cap"), nil, moneyStop{jan, ada}},
		{"billing doesn't answer", "member_cap", nil, nil, errors.New("away"), moneyStop{}},
		{"nothing waits any more", "member_cap", nil, nil, nil, moneyStop{}},
		{"another failure asks nobody", "user_gateway_error", pause("member_cap"), nil, nil, moneyStop{}},
	} {
		asked := PausedWork{}
		c := &Coordinator{}
		c.SetWorkPause(func(_ context.Context, w PausedWork) (*protocol.WorkPause, bool, error) {
			asked = w
			return tc.billing, false, tc.err
		})
		m := &managedTurn{actingUser: "u-1"}
		m.unpaid.Store(tc.unpaid)
		got := c.moneyStopOf(context.Background(), m, protocol.Thread{WorkspaceID: "ws", CreatedByUserID: "u-2"}, tc.code)
		if !reflect.DeepEqual(got, tc.want) {
			t.Errorf("%s: got %+v, want %+v", tc.name, got, tc.want)
		}
		if tc.billing != nil && tc.want.raisedBy != nil && (asked.WorkspaceID != "ws" || asked.UserID != "u-1") {
			t.Errorf("%s: asked for %+v, want the turn's person", tc.name, asked)
		}
	}
	if got := (&Coordinator{}).moneyStopOf(context.Background(), &managedTurn{}, protocol.Thread{}, "member_cap"); !reflect.DeepEqual(got, moneyStop{}) {
		t.Errorf("a server without billing: %+v", got)
	}
}

// Caps are ton618's own refusals: they keep their code, and never look like a broken gateway.
func TestCapsKeepTheirCode(t *testing.T) {
	const text = "A personal spending cap is reached. New work of this person waits until Jan 1, or until an owner or admin raises it"
	for _, code := range []string{"member_cap", "organization_cap", "out_of_credits"} {
		got := classifyTurnFailure(turnFailureInput{Harness: protocol.HarnessClaudeCode, RouteKind: protocol.RouteKindOfficial, Code: code, Message: text})
		if got.Code != code || got.Message != text {
			t.Errorf("%s became %+v", code, got)
		}
	}
}
