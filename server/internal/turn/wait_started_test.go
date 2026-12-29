package turn_test

import (
	"testing"
	"time"
)

// startLimit is how long a test waits for something that has to happen. It is long because a busy computer is slow, and costs nothing
// where it happens (TON-626).
const startLimit = 30 * time.Second

// waitStarted waits until the test's runner has started its fake agent. SendOrSteer and StartTurn
// return while the turn still launches in the background, so reading the fake before that is a race
// (TON-390).
func waitStarted(t *testing.T, started <-chan struct{}) {
	t.Helper()
	select {
	case <-started:
	case <-time.After(startLimit):
		t.Fatal("the fake agent did not start")
	}
}
