package turn

import (
	"context"
	"testing"

	"github.com/SnowingFox/ton618/server/internal/auth"
)

// The same for a turn that still starts and folds in what comes meanwhile.
func TestARouteThatNeedsAPersonWhileATurnStarts(t *testing.T) {
	for _, tc := range []struct {
		needs     bool
		in        string
		wantFolds bool
	}{
		{false, "", true},
		{false, "bob", true},
		{true, "", false},
		{true, "bob", false},
		{true, "alice", true},
	} {
		m := &managedTurn{threadID: "th", turnID: "t1", actingUser: "alice", causedBy: "alice", needsPerson: tc.needs}
		m.openPending()
		c := &Coordinator{active: map[string]*managedTurn{"th": m}}
		ctx := auth.WithCause(context.Background(), tc.in)
		if _, ok, err := c.queueWhilePreparing(ctx, "th", "alice", "news", nil, nil, "", nil); err != nil || ok != tc.wantFolds {
			t.Errorf("%+v: folded %v, %v", tc, ok, err)
		}
		if err := c.checkTurnJoin("th", "alice", tc.in); (err == nil) != tc.wantFolds {
			t.Errorf("%+v: join %v", tc, err)
		}
	}
}
