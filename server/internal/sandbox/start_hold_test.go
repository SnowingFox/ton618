package sandbox_test

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/sandbox"
)

// While starts are held (TON-386) nothing but a turn that is already there gets a sandbox, and
// nothing about the refused sandboxes changes.
func TestStartHold(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t, longLived, "a")
	var held atomic.Bool
	e.svc.SetStartHold(func(context.Context) bool { return held.Load() })
	held.Store(true)
	shell := sandbox.StartRequest{WorkspaceID: e.ws, ThreadID: e.thread.ID}
	if _, err := e.svc.WakeForThread(ctx, shell, person); !errors.Is(err, sandbox.ErrStartsHeld) {
		t.Fatalf("a shell without a sandbox = %v", err)
	}
	if _, err := e.store.GetLiveThreadSandbox(ctx, e.thread.ID); err == nil {
		t.Fatal("a refused start left a sandbox")
	}
	st, err := e.ensure() // a turn from before the hold
	if err != nil {
		t.Fatalf("a running turn's sandbox: %v", err)
	}
	if _, err := e.svc.WakeForThread(ctx, shell, person); err != nil {
		t.Fatalf("a shell in a running sandbox: %v", err)
	}
	if _, err := e.svc.Pause(ctx, st.Row.ID, person, "user"); err != nil {
		t.Fatal(err)
	}
	version := e.get(st.Row.ID).StateVersion
	for name, wake := range map[string]func() error{
		"shell":  func() error { _, err := e.svc.WakeForThread(ctx, shell, person); return err },
		"wake":   func() error { _, err := e.svc.Resume(ctx, st.Row.ID, person); return err },
		"attach": func() error { _, err := e.svc.ResumeForInteractive(ctx, st.Row.ID, person); return err },
	} {
		if err := wake(); !errors.Is(err, sandbox.ErrStartsHeld) {
			t.Errorf("%s on a paused sandbox = %v", name, err)
		}
	}
	if r := e.get(st.Row.ID); r.State != protocol.CloudSandboxPaused || r.StateVersion != version {
		t.Fatalf("sandbox %s, version %d, want it untouched", r.State, r.StateVersion)
	}
	held.Store(false)
	if _, err := e.svc.WakeForThread(ctx, shell, person); err != nil {
		t.Fatalf("after the hold: %v", err)
	}
}

// A snapshot build waits for the hold and then runs.
func TestStartHoldDelaysSnapshotBuilds(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t, nil, "a")
	e.svc.SetSetupRunner(&scrubRunner{})
	var held atomic.Bool
	held.Store(true)
	e.svc.SetStartHold(func(context.Context) bool { return held.Load() })
	repo := "github.com/acme/hold-" + e.thread.ID[:6]
	t.Cleanup(func() {
		_, _ = e.store.Pool().Exec(context.Background(), `DELETE FROM cloud_snapshots WHERE repo = $1`, repo)
	})
	row, err := e.svc.RebuildSnapshot(ctx, "", e.ws, sandbox.RepoInfo{Repo: repo, DefaultBranch: "main", Enabled: true}, "")
	if err != nil {
		t.Fatal(err)
	}
	time.Sleep(200 * time.Millisecond)
	if got, _ := e.store.GetCloudSnapshot(ctx, row.ID); got.Status != string(protocol.CloudSnapshotQueued) {
		t.Fatalf("snapshot while held: %s", got.Status)
	}
	held.Store(false)
	waitSnapshot(t, e, row.ID, "ready")
}
