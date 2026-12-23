package hotreload

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/turn"
)

// A draining server is lost. Nobody may start a turn in its threads before its own turns are recorded as cut,
// also when that fails at first.
func TestALostPeerKeepsItsTurnsUntilTheyAreRecorded(t *testing.T) {
	dir, err := os.MkdirTemp("", "t618lp-") // short: a socket path may have 104 characters
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	peer, err := StartDrainServer(filepath.Join(dir, "p-4243.sock"), &fakeTurnController{activeTurns: map[string]string{"thread-1": "turn-1", "thread-2": "launching"}})
	if err != nil {
		t.Fatal(err)
	}
	calls, answers := make(chan map[string]string), make(chan error)
	hub := NewPeerHub(PeerHubConfig{Dir: dir, OnPeerDropped: func(turns map[string]string) error {
		calls <- turns
		return <-answers
	}})
	t.Cleanup(hub.Close)
	if got := hub.DiscoverAndAttach(context.Background()); len(got) != 2 {
		t.Fatalf("attached to %v", got)
	}
	peer.Close()

	for _, answer := range []error{errors.New("the database is away"), nil} {
		select {
		case turns := <-calls:
			if len(turns) != 2 || turns["thread-1"] != "turn-1" || turns["thread-2"] != "" {
				t.Errorf("recorded as cut: %v", turns)
			}
		case <-time.After(10 * time.Second):
			t.Fatal("nobody records the lost turns")
		}
		if hub.ActiveTurnID("thread-1") != "turn-1" || hub.ActiveTurnID("thread-2") == "" {
			t.Error("a new turn may start before the lost one is recorded")
		}
		if _, err := hub.SteerTurn(context.Background(), "thread-1", "hello", nil); !errors.Is(err, turn.ErrNoActiveTurn) {
			t.Errorf("a message for a server that is gone: %v", err)
		}
		answers <- answer
	}
	for deadline := time.Now().Add(5 * time.Second); hub.ActiveTurnID("thread-1")+hub.ActiveTurnID("thread-2") != ""; time.Sleep(5 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the threads are never free again")
		}
	}
	if n := hub.PeerCount(); n != 0 {
		t.Errorf("%d peers left", n)
	}
}
