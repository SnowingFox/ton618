package turn_test

import (
	"testing"
	"time"
)

// waitStarted waits until the test's runner has started its fake agent. SendOrSteer and StartTurn
// return while the turn still launches in the background, so reading the fake before that is a race
// (TON-390).
func waitStarted(t *testing.T, started <-chan struct{}) {
	t.Helper()
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("the fake agent did not start")
	}
}
