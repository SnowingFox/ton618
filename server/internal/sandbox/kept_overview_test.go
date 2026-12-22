package sandbox_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/sandbox"
)

// The operator sees what is kept and has no thread that shows it (TON-362).
func TestKeptOverview(t *testing.T) {
	ctx := context.Background()
	e, d, r := newUsedEnv(t, sandbox.OnTimeoutPause, fixedSaver{})
	d.Inject("left1", map[string]string{"ton618.scope": e.svc.Scope()})
	d.Inject("other1", map[string]string{"ton618.scope": "someone-else"})
	d.FailNext("pause", errors.New("too many paused"))
	e.idle(r.ID)
	e.svc.Reconcile(ctx)
	got, err := e.svc.KeptOverview(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var mine []protocol.CloudSandbox
	for _, sb := range got.CantPause {
		if sb.ID == r.ID {
			mine = append(mine, sb)
		}
	}
	if len(mine) != 1 || mine[0].PauseError != "too many paused" || mine[0].KeepUntil == "" {
		t.Fatalf("can't pause: %+v", got.CantPause)
	}
	if len(got.Leftovers) != 1 || got.Leftovers[0].ProviderRef != "left1" {
		t.Fatalf("leftovers: %+v", got.Leftovers)
	}
}

// Deleting a project leaves its threads, so their sandboxes are paused and kept.
func TestDeletedProjectKeepsItsSandboxes(t *testing.T) {
	ctx := context.Background()
	e, d, r := newUsedEnv(t, sandbox.OnTimeoutKill, fixedSaver{saved: sandbox.SavedWork{Branch: "ton/x", Commit: "0123456789abcdef"}})
	e.sql(`UPDATE cloud_sandboxes SET project_id = 'p-gone' WHERE id = $1`, r.ID)
	e.svc.KeepProjectSandboxes(ctx, "p-other")
	if got := e.get(r.ID); got.State != protocol.CloudSandboxRunning {
		t.Fatalf("another project's deletion: sandbox %s", got.State)
	}
	e.svc.KeepProjectSandboxes(ctx, "p-gone")
	if got := e.get(r.ID); got.State != protocol.CloudSandboxPaused || d.State(r.ProviderRef) != sandbox.ProviderPaused || got.ThreadID != e.thread.ID {
		t.Fatalf("sandbox %s, provider %q, thread %q", got.State, d.State(r.ProviderRef), got.ThreadID)
	}
}

// A used sandbox that the provider lost: the API says so, and when its work was last pushed. One that it removed
// at the date is not lost.
func TestLostWorkIsReported(t *testing.T) {
	ctx := context.Background()
	for name, tc := range map[string]struct{ pushed, atDate, lost bool }{
		"never pushed": {lost: true}, "pushed": {pushed: true, lost: true}, "at its date": {atDate: true},
	} {
		t.Run(name, func(t *testing.T) {
			e, d, r := newUsedEnv(t, sandbox.OnTimeoutPause, fixedSaver{})
			if tc.pushed {
				e.svc.NotePush(ctx, r.ID, "ton/x", nil, false, nil)
			}
			if _, err := e.svc.Pause(ctx, r.ID, person, "user"); err != nil {
				t.Fatal(err)
			}
			if tc.atDate {
				e.sql(`UPDATE cloud_sandboxes SET keep_until = NOW() + INTERVAL '1 minute', expires_at = NOW() + INTERVAL '1 minute' WHERE id = $1`, r.ID)
			}
			d.Forget(r.ProviderRef)
			e.svc.Reconcile(ctx)
			got := e.svc.View(e.get(r.ID))
			if got.State != protocol.CloudSandboxKilled || got.WorkLost != tc.lost || (got.SavedAt != "") != tc.pushed {
				t.Fatalf("sandbox %s (%s), lost %v, saved %q", got.State, got.EndReason, got.WorkLost, got.SavedAt)
			}
		})
	}
}

// A refusal at the end of a turn sets the date at once, so the thread can show it while the sandbox still runs.
func TestRefusedPushAtTheEndOfATurnSetsTheDate(t *testing.T) {
	ctx := context.Background()
	e, _, r := newUsedEnv(t, sandbox.OnTimeoutPause, fixedSaver{})
	refuse := func() { e.svc.NotePush(ctx, r.ID, "ton/x", []string{".env"}, false, sandbox.SecretsInCommits([]string{".env"})) }
	refuse()
	first := e.get(r.ID)
	if first.KeepUntil == nil || time.Until(*first.KeepUntil) < 50*time.Minute {
		t.Fatalf("date %v", first.KeepUntil)
	}
	refuse()
	if got := e.get(r.ID); !got.KeepUntil.Equal(*first.KeepUntil) {
		t.Fatalf("date %v, want %v", got.KeepUntil, first.KeepUntil)
	}
}
