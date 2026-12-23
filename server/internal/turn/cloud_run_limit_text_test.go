package turn

import (
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/sandbox"
)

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
