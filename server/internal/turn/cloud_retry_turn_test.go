package turn_test

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/target"
	"github.com/SnowingFox/ton618/server/internal/turn"
)

// TON-212: the upstream relay drops a sandbox's first clone; the injection retries once and the
// Fetch step says "retried once" (a muted note in its detail), and the turn runs.
func TestCloudTurnRetriesAFlakyCloneOnce(t *testing.T) {
	t.Cleanup(turn.SetCheckoutRetryBackoffForTest(10 * time.Millisecond))
	ctx := context.Background()
	remote := bareRemote(t)
	e := newCloudTurnEnv(t, remote, nil)
	var mu sync.Mutex
	dropped := 0
	e.f.mach.fail = func(r target.ExecRequest) *target.ExecResult {
		if !isClone(r) {
			return nil
		}
		mu.Lock()
		defer mu.Unlock()
		if dropped > 0 {
			return nil
		}
		dropped++
		return &target.ExecResult{ExitCode: 128, Stderr: "fetch-pack: unexpected disconnect while reading sideband packet\nfatal: early EOF"}
	}
	if _, err := e.coord.StartTurn(ctx, "th-cloud", turn.StartTurnInput{Message: "go"}); err != nil {
		t.Fatalf("StartTurn: %v", err)
	}
	if err := e.coord.WaitThreadIdle(ctx, "th-cloud"); err != nil {
		t.Fatal(err)
	}
	if len(*e.reqs) != 1 {
		t.Fatalf("harness runs = %d, want the turn to run after the retry", len(*e.reqs))
	}
	if n := e.f.mach.count(isClone); n != 2 {
		t.Fatalf("clone attempts = %d, want 2 (one retry)", n)
	}
	st := e.lastCheckout()
	if st == nil {
		t.Fatal("no Setup block")
	}
	var fetch *protocol.CheckoutStep
	for i := range st.Steps {
		if st.Steps[i].ID == protocol.CheckoutStepGitFetch {
			fetch = &st.Steps[i]
		}
	}
	if fetch == nil || fetch.Status != protocol.CheckoutStepCompleted || !strings.HasSuffix(fetch.Detail, "retried once") {
		t.Fatalf("Fetch step = %+v, want completed with \"retried once\"", fetch)
	}
}

// An auth failure is never retried: one clone attempt, the step fails with no retry note.
func TestCloudTurnNeverRetriesAnAuthFailure(t *testing.T) {
	t.Cleanup(turn.SetCheckoutRetryBackoffForTest(10 * time.Millisecond))
	ctx := context.Background()
	e := newCloudTurnEnv(t, bareRemote(t), nil)
	e.f.mach.fail = func(r target.ExecRequest) *target.ExecResult {
		if isClone(r) {
			return &target.ExecResult{ExitCode: 128, Stderr: "remote: Invalid username or token.\nfatal: Authentication failed for 'https://github.com/acme/skills.git/'"}
		}
		return nil
	}
	if _, err := e.coord.StartTurn(ctx, "th-cloud", turn.StartTurnInput{Message: "go"}); err != nil {
		t.Fatalf("StartTurn: %v", err)
	}
	_ = e.coord.WaitThreadIdle(ctx, "th-cloud")
	if n := e.f.mach.count(isClone); n != 1 {
		t.Fatalf("clone attempts = %d, want 1 (auth never retries)", n)
	}
	st := e.lastCheckout()
	for _, s := range st.Steps {
		if s.ID == protocol.CheckoutStepGitFetch && (s.Status != protocol.CheckoutStepError || strings.Contains(s.Detail, "retried")) {
			t.Fatalf("Fetch step = %+v, want an error without a retry note", s)
		}
	}
}
