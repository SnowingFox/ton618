package sandbox_test

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/sandbox"
	"github.com/SnowingFox/ton618/server/internal/sandbox/providers/fake"
)

// awakeAfterCopy has a sandbox of usr-a that a copy left running, because the provider refused both pauses. Beside it others
// sandboxes of the same person work, and most may run at once.
func awakeAfterCopy(t *testing.T, most, others int) (*env, *sandbox.Service, db.CloudSandboxRow) {
	t.Helper()
	ctx := context.Background()
	e, c, r := newCopyEnv(t, func(cfg *sandbox.Config) { cfg.Person.Running, cfg.Person.MemoryMB = 0, 0 })
	e.sql(`UPDATE cloud_sandboxes SET owner_user_id = 'usr-a' WHERE id = $1`, r.ID)
	e.cfg.Person.Running, e.cfg.MaxKeptPerson, e.cfg.MaxKeptService, e.cfg.MaxRunningService = most, 0, 0, 0
	svc, _ := e.sweeper(e.store)
	svc.SetDiskCopier(c)
	for range others {
		st, err := e.otherWorkspace(t, svc, "usr-a")
		if err != nil {
			t.Fatal(err)
		}
		release, err := svc.HoldChecked(ctx, st, st.Row.ThreadID, st.Row.ThreadID)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { release(ctx) })
	}
	no := &sandbox.ProviderError{Op: "pause sandbox", Status: 400, Message: "refused"}
	e.drivers[r.ServiceID].FailNext("pause", no, no)
	svc.CopyDisks(ctx)
	e.expireOperation(r.ID)
	svc.Reconcile(ctx)
	left := e.get(r.ID)
	if !left.AwakeAfterCopy() || left.ShownState() != protocol.CloudSandboxPaused || svc.View(left).State != protocol.CloudSandboxPaused {
		t.Fatalf("setup: %s, copy %d", left.State, left.CopyOp)
	}
	return e, svc, left
}

// Every way to use a sandbox that a copy left running asks for credits and takes one of the person's places first, as if it slept
// (TON-497).
func TestWhoeverTakesASandboxOverNeedsAPlace(t *testing.T) {
	ctx := context.Background()
	who := sandbox.Actor{Kind: protocol.CloudActorUser, ID: "usr-a"}
	for name, take := range map[string]func(svc *sandbox.Service, e *env, r db.CloudSandboxRow) error{
		"a turn that can wait": func(svc *sandbox.Service, e *env, r db.CloudSandboxRow) error {
			_, err := svc.Ensure(ctx, sandbox.StartRequest{WorkspaceID: e.ws, ThreadID: r.ThreadID, TurnID: "trn_2", OwnerUserID: "usr-a", Waits: true})
			return err
		},
		"a turn that can't wait": func(svc *sandbox.Service, e *env, r db.CloudSandboxRow) error {
			_, err := svc.Ensure(ctx, sandbox.StartRequest{WorkspaceID: e.ws, ThreadID: r.ThreadID, TurnID: "trn_2", OwnerUserID: "usr-a"})
			return err
		},
		"a turn that only holds it": func(svc *sandbox.Service, _ *env, r db.CloudSandboxRow) error {
			_, err := svc.HoldChecked(ctx, &sandbox.Started{Row: r}, "turn", "")
			return err
		},
		"somebody opens the thread": func(svc *sandbox.Service, e *env, r db.CloudSandboxRow) error {
			_, err := svc.WakeForThread(ctx, sandbox.StartRequest{WorkspaceID: e.ws, ThreadID: r.ThreadID, OwnerUserID: "usr-a"}, who)
			return err
		},
		"a terminal": func(svc *sandbox.Service, _ *env, r db.CloudSandboxRow) error {
			_, err := svc.ResumeForInteractive(ctx, r.ID, who)
			return err
		},
		"an edit in the browser": func(svc *sandbox.Service, _ *env, r db.CloudSandboxRow) error { return svc.Use(ctx, r.ID) },
		"Wake": func(svc *sandbox.Service, _ *env, r db.CloudSandboxRow) error {
			_, err := svc.Resume(ctx, r.ID, who)
			return err
		},
		"one more hour": func(svc *sandbox.Service, _ *env, r db.CloudSandboxRow) error {
			_, err := svc.Extend(ctx, r.ID, 60, who)
			return err
		},
		"Save now": func(svc *sandbox.Service, _ *env, r db.CloudSandboxRow) error {
			_, err := svc.SaveNow(ctx, r.ID, who)
			var kept *sandbox.KeptError
			if errors.As(err, &kept) { // it was taken over, and then nothing could be saved here
				return nil
			}
			return err
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Run("there is one", func(t *testing.T) {
				e, svc, r := awakeAfterCopy(t, 2, 1)
				if n := e.runningOf("usr-a"); n != 1 {
					t.Fatalf("the copy takes a place: %d", n)
				}
				if err := take(svc, e, r); err != nil {
					t.Fatal(err)
				}
				if got := e.get(r.ID); got.CopyOp != 0 {
					t.Errorf("%s, copy %d", got.State, got.CopyOp)
				}
				if n := e.runningOf("usr-a"); n != 2 && name != "Save now" { // that one pauses it again
					t.Errorf("%d of theirs run", n)
				}
			})
			t.Run("there is none", func(t *testing.T) {
				e, svc, r := awakeAfterCopy(t, 1, 1)
				err := take(svc, e, r)
				if p := sandbox.FullPlace(err); p == nil || p.Scope != protocol.CloudPlacePerson || p.Used != 1 || p.Limit != 1 {
					t.Fatalf("%v, place %+v", err, p)
				}
				if got := e.get(r.ID); !got.AwakeAfterCopy() || got.BusyHolder != "" || got.UseCount != r.UseCount {
					t.Errorf("a refusal changed it: %s, copy %d, held by %q, used %d", got.State, got.CopyOp, got.BusyHolder, got.UseCount)
				}
				if n := e.runningOf("usr-a"); n != 1 {
					t.Errorf("%d of theirs run", n)
				}
			})
			t.Run("there is one, but no credits", func(t *testing.T) {
				e, svc, r := awakeAfterCopy(t, 2, 1)
				e.bill.deny = true
				if err := take(svc, e, r); !errors.Is(err, sandbox.ErrOutOfCredits) {
					t.Fatalf("%v", err)
				}
				if got := e.get(r.ID); !got.AwakeAfterCopy() || got.BusyHolder != "" || got.UseCount != r.UseCount || got.MeteredAt == nil != (r.MeteredAt == nil) || got.MeteredAt != nil && !got.MeteredAt.Equal(*r.MeteredAt) {
					t.Errorf("a refusal changed it: %s, copy %d, held by %q, used %d, metered at %v", got.State, got.CopyOp, got.BusyHolder, got.UseCount, got.MeteredAt)
				}
				if n := e.runningOf("usr-a"); n != 1 {
					t.Errorf("%d of theirs run", n)
				}
			})
		})
	}
}

// screen has a desktop, and counts what the server asks of it.
type screen struct {
	*fake.Driver
	asked int
}

func (d *screen) Capabilities() sandbox.Capabilities {
	c := d.Driver.Capabilities()
	c.Desktop, c.Ports = true, true
	return c
}

func (d *screen) Connect(ctx context.Context, m sandbox.CallMeta, ref string, timeout time.Duration) (sandbox.Conn, sandbox.Info, sandbox.CallResult, error) {
	d.asked++
	return d.Driver.Connect(ctx, m, ref, timeout)
}

func (d *screen) ResizeDesktop(context.Context, sandbox.CallMeta, sandbox.Conn, int, int) (sandbox.DesktopStatus, error) {
	d.asked++
	return sandbox.DesktopStatus{}, nil
}

// A page that was open before the pause still sends the size of its window, and loads from a port. To them it sleeps.
func TestADesktopFromBeforeTheCopyGetsNothing(t *testing.T) {
	ctx := context.Background()
	e, _, r := awakeAfterCopy(t, 2, 1)
	var d *screen
	svc := e.serves(func(f *fake.Driver) sandbox.Driver { d = &screen{Driver: f}; return d })
	_, resize := svc.ResizeDesktop(ctx, r.ID, 1280, 720)
	_, port := svc.PortTarget(ctx, r.ID, 3000, "/", false)
	if !errors.Is(resize, db.ErrConflict) || !errors.Is(port, db.ErrConflict) || d.asked != 0 || !e.get(r.ID).AwakeAfterCopy() {
		t.Errorf("resize: %v, port: %v, the provider was asked %d times", resize, port, d.asked)
	}
}

// Nobody gets in past the question, whatever way a later change adds.
func TestTheDatabaseRefusesAUseWithoutAPlace(t *testing.T) {
	ctx := context.Background()
	e, _, r := awakeAfterCopy(t, 1, 1)
	for name, use := range map[string]func() error{
		"a use":       func() error { _, err := e.store.UseCloudSandbox(ctx, r.ID); return err },
		"a use alone": func() error { _, err := e.store.UseCloudSandboxAlone(ctx, r.ID); return err },
		"a hold": func() error {
			_, err := e.store.TakeCloudHold(ctx, db.CloudHold{SandboxID: r.ID, Server: "s", Number: 1, Holder: "turn"}, true)
			return err
		},
	} {
		if err := use(); !errors.Is(err, db.ErrCloudAwakeAfterCopy) || !errors.Is(err, db.ErrConflict) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

// The last place, and two who want it at the same moment: a new sandbox, and the one that a copy left running.
func TestTheLastPlaceIsGivenOnce(t *testing.T) {
	ctx := context.Background()
	for range 5 {
		t.Run("", func(t *testing.T) { // the person's sandboxes of one round are gone in the next
			e, svc, r := awakeAfterCopy(t, 2, 1)
			th, err := e.store.CreateThread(ctx, protocol.Thread{WorkspaceID: e.ws, Title: "new", Harness: protocol.HarnessClaudeCode})
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = e.store.DeleteThread(context.Background(), th.ID) })
			var wg sync.WaitGroup
			errs, begin := make([]error, 2), make(chan struct{})
			for i, id := range []string{r.ThreadID, th.ID} {
				wg.Go(func() {
					<-begin
					_, errs[i] = svc.Ensure(ctx, sandbox.StartRequest{WorkspaceID: e.ws, ThreadID: id, TurnID: "trn_" + id, OwnerUserID: "usr-a", Waits: true})
				})
			}
			close(begin)
			wg.Wait()
			if (errs[0] == nil) == (errs[1] == nil) || sandbox.FullPlace(errors.Join(errs...)) == nil {
				t.Errorf("%v", errs)
			}
			if n := e.runningOf("usr-a"); n != 2 {
				t.Errorf("%d run, 2 are allowed", n)
			}
		})
	}
}

// Nobody needs it: the next passes pause it, and until then it is in nobody's way.
func TestASandboxThatACopyLeftRunningIsPausedLater(t *testing.T) {
	ctx := context.Background()
	e, svc, r := awakeAfterCopy(t, 1, 0)
	if _, err := e.otherWorkspace(t, svc, "usr-a"); err != nil {
		t.Errorf("their only place isn't free: %v", err)
	}
	svc.Reconcile(ctx)
	if got := e.get(r.ID); got.State != protocol.CloudSandboxPaused || got.UseCount != r.UseCount {
		t.Errorf("%s, used %d", got.State, got.UseCount)
	}
}
