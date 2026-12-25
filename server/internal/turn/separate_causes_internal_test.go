package turn

import (
	"context"
	"testing"

	"github.com/SnowingFox/ton618/server/internal/auth"
)

// The same for a turn that still starts and folds in what comes meanwhile.
func TestSeparateCausesWhileATurnStarts(t *testing.T) {
	for _, tc := range []struct {
		apart     bool
		turn, in  string
		wantFolds bool
	}{
		{false, "alice", "", true},
		{true, "alice", "", false},
		{true, "alice", "bob", false},
		{true, "alice", "alice", true},
		{true, "", "", true},
	} {
		m := &managedTurn{threadID: "th", turnID: "t1", actingUser: "alice", causedBy: tc.turn}
		m.openPending()
		c := &Coordinator{active: map[string]*managedTurn{"th": m}}
		c.SetSeparateCauses(tc.apart)
		ctx := auth.WithCause(context.Background(), tc.in)
		if _, ok, err := c.queueWhilePreparing(ctx, "th", "alice", "news", nil, nil, "", nil); err != nil || ok != tc.wantFolds {
			t.Errorf("%+v: folded %v, %v", tc, ok, err)
		}
		if err := c.checkTurnJoin("th", "alice", tc.in); (err == nil) != tc.wantFolds {
			t.Errorf("%+v: join %v", tc, err)
		}
	}
}
