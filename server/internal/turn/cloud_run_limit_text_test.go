package turn

import (
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/sandbox"
)

// What stops a turn for money says what helps: a top-up for the credits, a higher cap for a cap, and who can do it.
func TestUnpaidText(t *testing.T) {
	ada, bo := protocol.PauseRaiser{UserID: "a", Name: "Ada"}, protocol.PauseRaiser{UserID: "b", Name: "Bo"}
	for _, tc := range []struct {
		code  string
		pause *protocol.WorkPause
		want  string
	}{
		{"out_of_credits", nil, "The credits of this workspace are used up, so the agent stopped. The files are kept. Send a message to continue after a top-up."},
		{"out_of_credits", &protocol.WorkPause{Code: "out_of_credits", RaisedBy: []protocol.PauseRaiser{ada}}, "The credits of this workspace are used up, so the agent stopped. The files are kept. Send a message to continue after a top-up. Ada can add credits."},
		{"member_cap", &protocol.WorkPause{Code: "member_cap", ResetsAt: "2027-01-01T00:00:00Z", RaisedBy: []protocol.PauseRaiser{ada, {UserID: "x"}, bo}}, "A personal spending cap is reached, so the agent stopped. The files are kept. Send a message to continue once it is raised, or on Jan 1. Ada or Bo can raise it."},
		{"organization_cap", nil, "The spending cap of this workspace is reached, so the agent stopped. The files are kept. Send a message to continue once it is raised."},
		{"organization_cap", &protocol.WorkPause{Code: "out_of_credits", RaisedBy: []protocol.PauseRaiser{ada}}, "The spending cap of this workspace is reached, so the agent stopped. The files are kept. Send a message to continue once it is raised."},
	} {
		m := &managedTurn{}
		m.unpaid.Store(tc.pause)
		m.runLimit.Store(&sandbox.RunLimit{Unpaid: tc.code})
		if got, ok := m.overRunLimit(); !ok || got.Code != tc.code || got.Message != tc.want {
			t.Errorf("%s: %v %q", tc.code, ok, got.Message)
		}
	}
}

func TestRunLimitText(t *testing.T) {
	for want, limit := range map[string]sandbox.RunLimit{
		"On free Cloud time a sandbox runs for at most 2 hours without a pause, so the agent stopped. The files are kept. Send a message to continue.": {Max: 2 * time.Hour, Free: true},
		"A cloud sandbox runs for at most 90 minutes without a pause, so the agent stopped. The files are kept. Send a message to continue.":           {Max: 90 * time.Minute},
		"A cloud sandbox runs for at most 1 hour without a pause, so the agent stopped. The files are kept. Send a message to continue.":               {Max: time.Hour},
	} {
		m := &managedTurn{}
		if _, ok := m.overRunLimit(); ok {
			t.Fatal("a turn that nobody ended")
		}
		m.runLimit.Store(&limit)
		got, ok := m.overRunLimit()
		if !ok || got.Code != protocol.CloudErrRunLimit || got.Message != want {
			t.Errorf("%v %q", ok, got.Message)
		}
		m.stopped.Store(true)
		if _, ok := m.overRunLimit(); ok {
			t.Error("somebody pressed Stop, and that is what the turn says")
		}
	}
}
