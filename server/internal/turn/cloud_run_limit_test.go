package turn_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/automations"
	"github.com/SnowingFox/ton618/server/internal/harness"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/target"
	"github.com/SnowingFox/ton618/server/internal/turn"
)

// A sandbox reaches its longest run (TON-418): the turns on it end with the reason, the branch is pushed, and the next
// message runs in the same sandbox after a pause.
func TestRunLimitEndsTheTurnsOnASandbox(t *testing.T) {
	ctx := context.Background()
	running := make(chan string, 4)
	e := newCloudSideEnv(t, bareRemote(t), func(ctx context.Context, req harness.TurnRequest, _ harness.Callbacks) (*harness.TurnOutcome, error) {
		if strings.Contains(req.Prompt, "again") {
			return &harness.TurnOutcome{FinalText: "ok"}, nil
		}
		running <- req.TurnID
		<-ctx.Done()
		return &harness.TurnOutcome{Cancelled: true}, nil
	})
	start := func(thread, message string) string {
		t.Helper()
		rec, err := e.coord.StartTurn(ctx, thread, turn.StartTurnInput{Message: message})
		if err != nil {
			t.Fatal(err)
		}
		return rec.ID
	}
	wait := func(what string, ch <-chan string) {
		t.Helper()
		select {
		case <-ch:
		case <-time.After(20 * time.Second):
			t.Fatal(what)
		}
	}
	idle := func(thread string) {
		t.Helper()
		wctx, cancel := context.WithTimeout(ctx, 20*time.Second)
		defer cancel()
		if err := e.coord.WaitThreadIdle(wctx, thread); err != nil {
			t.Fatalf("%s: %v", thread, err)
		}
	}
	turns := []string{start("th-cloud", "go")}
	wait("the turn did not start", running)
	turns = append(turns, start("th-side", "look"))
	wait("the side turn did not start", running)
	sb, err := e.pg.GetLiveThreadSandbox(ctx, "th-cloud")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.pg.Pool().Exec(ctx, `UPDATE cloud_sandboxes SET last_running_at = NOW() - INTERVAL '24 hours 1 second' WHERE id = $1`, sb.ID); err != nil {
		t.Fatal(err)
	}
	idle("th-cloud")
	idle("th-side")
	e.f.store.mu.Lock()
	for _, id := range turns {
		if got := e.f.store.turns[id]; got.Status != protocol.TurnStatusFailed || got.ErrorCode != protocol.CloudErrRunLimit || !strings.Contains(got.ErrorMessage, "at most 24 hours without a pause") {
			t.Errorf("turn %s: %s %q", got.Status, got.ErrorCode, got.ErrorMessage)
		} else if automations.IsQuotaOrRateLimitError(got.ErrorCode, got.ErrorMessage) {
			t.Error("an automation would run it again")
		}
	}
	e.f.store.mu.Unlock()
	if e.f.mach.count(func(r target.ExecRequest) bool { return r.Shell && strings.Contains(r.Command, "push -q origin") }) == 0 {
		t.Error("the branch was not pushed")
	}
	next := start("th-cloud", "again")
	idle("th-cloud")
	e.f.store.mu.Lock()
	if got := e.f.store.turns[next]; got.Status != protocol.TurnStatusCompleted {
		t.Errorf("the next turn: %s %s %q", got.Status, got.ErrorCode, got.ErrorMessage)
	}
	e.f.store.mu.Unlock()
	after, err := e.pg.GetLiveThreadSandbox(ctx, "th-cloud")
	if err != nil || after.ID != sb.ID || after.ExecutionSeq != sb.ExecutionSeq+1 {
		t.Errorf("sandbox %s run %d, before %s run %d (%v)", after.ID, after.ExecutionSeq, sb.ID, sb.ExecutionSeq, err)
	}
}
