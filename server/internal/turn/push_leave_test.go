package turn_test

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/githost"
	"github.com/SnowingFox/ton618/server/internal/harness"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/sandbox"
	"github.com/SnowingFox/ton618/server/internal/turn"
)

// A Git host lets only the person themself push (TON-505): the turn they caused pushes, another one doesn't even try, and
// their Save pushes with settings of its own.
func TestOnlyThePersonsTurnPushes(t *testing.T) {
	ctx, remote := context.Background(), bareRemote(t)
	n := 0
	e := newCloudSideEnv(t, remote, func(_ context.Context, req harness.TurnRequest, _ harness.Callbacks) (*harness.TurnOutcome, error) {
		n++
		if err := os.WriteFile(filepath.Join(req.Cwd, "work.txt"), []byte(fmt.Sprintf("turn %d\n", n)), 0o600); err != nil {
			return nil, err
		}
		for _, args := range [][]string{{"add", "work.txt"}, {"commit", "-q", "-m", fmt.Sprintf("turn %d", n)}} {
			c := exec.Command("git", append([]string{"-c", "core.hooksPath=/dev/null", "-c", "user.name=a", "-c", "user.email=a@example.com"}, args...)...)
			c.Dir = req.Cwd
			if out, err := c.CombinedOutput(); err != nil {
				return nil, fmt.Errorf("%w: %s", err, out)
			}
		}
		return &harness.TurnOutcome{SessionID: "s"}, nil
	})
	th := e.f.store.threads["th-cloud"]
	th.CreatedByUserID = "ada"
	e.f.store.threads[th.ID] = th
	var mu sync.Mutex
	var asked []string
	ended := 0
	e.coord.SetPushLeaveSource(func(_ context.Context, in turn.PushLeaveInput) (turn.PushLeave, error) {
		mu.Lock()
		defer mu.Unlock()
		asked = append(asked, string(in.By))
		if in.PersonID != "ada" || in.By != githost.PushByOwnTurn && in.By != githost.PushByRequest {
			return turn.PushLeave{}, fmt.Errorf("%w: %w", sandbox.ErrWaitsForPerson, &githost.WaitsForPerson{Reason: "Only Ada can push there"})
		}
		if in.TurnID != "" || in.OnlyAsk {
			return turn.PushLeave{}, nil
		}
		return turn.PushLeave{Git: turn.GitSettings{Config: [][2]string{{"push.pushOption", "saved-by-ada"}}}, Done: func() { ended++ }}, nil
	})
	run := func(cause string) db.CloudSandboxRow {
		t.Helper()
		if _, err := e.coord.StartTurn(ctx, th.ID, turn.StartTurnInput{Message: "go", UserID: "ada", CausedBy: cause}); err != nil {
			t.Fatal(err)
		}
		if err := e.coord.WaitThreadIdle(ctx, th.ID); err != nil {
			t.Fatal(err)
		}
		r, err := e.pg.GetLiveThreadSandbox(ctx, th.ID)
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	pushed := func() string {
		out, _ := exec.Command("git", "-C", remote, "log", "-1", "--format=%s", "ton/fix").Output()
		return strings.TrimSpace(string(out))
	}
	if r := run("ada"); pushed() != "turn 1" || r.StateReason != "" {
		t.Fatalf("their own turn: %q is pushed, %s %q", pushed(), r.StateReason, r.Error)
	}
	r := run("bob")
	if pushed() != "turn 1" || r.StateReason != protocol.CloudStateWaits || r.Error != "Work in it isn't pushed. Only Ada can push there" {
		t.Errorf("a turn that bob caused: %q is pushed, %s %q", pushed(), r.StateReason, r.Error)
	}
	gitT(t, remote, "config", "receive.advertisePushOptions", "true")
	out, err := e.svc.SaveNow(ctx, r.ID, sandbox.Actor{Kind: protocol.CloudActorUser, ID: "ada", Confirmed: true})
	if err != nil || pushed() != "turn 2" || out.SaveOutcome != db.CloudSaveSaved || out.StateReason != "" || ended != 1 {
		t.Errorf("their Save: %v, %q is pushed, outcome %q, %s %q, ended %d, asked %v", err, pushed(), out.SaveOutcome, out.StateReason, out.Error, ended, asked)
	}
}
