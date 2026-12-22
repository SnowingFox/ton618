package turn_test

import (
	"context"
	"strings"
	"testing"

	"github.com/SnowingFox/ton618/server/internal/target"
	"github.com/SnowingFox/ton618/server/internal/turn"
)

// stubExec answers a stub target's commands: its project folders are Git repositories (TON-367),
// everything else prints nothing.
func stubExec(req target.ExecRequest) *target.ExecResult {
	if strings.Contains(req.Command, "git rev-parse --git-dir") {
		return &target.ExecResult{Stdout: "git\n"}
	}
	return &target.ExecResult{}
}

// wantProjectNotHere checks that threadID's only turn was refused, before the agent started,
// because its project isn't on the thread's target.
func wantProjectNotHere(t *testing.T, store *memStore, threadID string, started bool) {
	t.Helper()
	turns, _ := store.ListTurns(context.Background(), threadID)
	if started || len(turns) != 1 || turns[0].ErrorCode != turn.ErrorCodeCheckoutFailed || !strings.Contains(turns[0].ErrorMessage, "Add a machine") {
		t.Fatalf("started=%v turns=%+v, want one refused with how to connect the project (TON-367)", started, turns)
	}
}
