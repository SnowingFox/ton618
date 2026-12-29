package sandbox_test

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/sandbox"
	"github.com/SnowingFox/ton618/server/internal/sandbox/providers/fake"
)

// holdStarts turns the database's hold on new turns on and off.
func holdStarts(t *testing.T, e *env) func(bool) {
	t.Helper()
	set := func(on bool) {
		t.Helper()
		var err error
		if on {
			_, err = e.store.StartTurnHold(context.Background(), "test", 1)
		} else {
			_, err = e.store.EndTurnHold(context.Background(), "test")
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	t.Cleanup(func() { set(false) })
	return set
}

// While starts are held (TON-386) nothing but a turn that is already there gets a sandbox, and
// nothing about the refused sandboxes changes.
func TestStartHold(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t, longLived, "a")
	hold := holdStarts(t, e)
	hold(true)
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
	// A shell joins a sandbox that a turn uses now: nothing is asked of the provider. One that only should be
	// running may be paused there, and connecting would wake it.
	release, err := e.svc.HoldChecked(ctx, st, "turn", "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.WakeForThread(ctx, shell, person); err != nil {
		t.Fatalf("a shell in a sandbox that a turn uses: %v", err)
	}
	release(ctx)
	if _, err := e.svc.WakeForThread(ctx, shell, person); !errors.Is(err, sandbox.ErrStartsHeld) {
		t.Fatalf("a shell in an idle sandbox = %v", err)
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
	hold(false)
	if _, err := e.svc.WakeForThread(ctx, shell, person); err != nil {
		t.Fatalf("after the hold: %v", err)
	}
}

// A snapshot build waits for the hold and then runs.
func TestStartHoldDelaysSnapshotBuilds(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t, nil, "a")
	e.svc.SetSetupRunner(&scrubRunner{})
	hold := holdStarts(t, e)
	hold(true)
	repo := "github.com/acme/hold-" + e.thread.ID[:6]
	t.Cleanup(func() {
		_, _ = e.store.Pool().Exec(context.Background(), `DELETE FROM cloud_snapshots WHERE repo = $1`, repo)
	})
	row, err := e.svc.RebuildSnapshot(ctx, projectOf(t, e, repo), e.ws, sandbox.RepoInfo{Repo: repo, DefaultBranch: "main", Enabled: true}, "")
	if err != nil {
		t.Fatal(err)
	}
	time.Sleep(200 * time.Millisecond)
	if got, _ := e.store.GetCloudSnapshot(ctx, row.ID); got.Status != string(protocol.CloudSnapshotQueued) {
		t.Fatalf("snapshot while held: %s", got.Status)
	}
	hold(false)
	waitSnapshot(t, e, row.ID, "ready")
}

// The provider paused the sandbox before we noticed: a shell doesn't wake it during a hold, a turn does.
func TestStartHoldWithASandboxTheProviderPaused(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t, longLived, "a")
	st, err := e.ensure()
	if err != nil {
		t.Fatal(err)
	}
	d := e.drivers[st.Row.ServiceID]
	if _, _, err := d.Pause(ctx, sandbox.CallMeta{}, st.Row.ProviderRef); err != nil {
		t.Fatal(err)
	}
	hold := holdStarts(t, e)
	hold(true)
	if _, err := e.svc.WakeForThread(ctx, sandbox.StartRequest{WorkspaceID: e.ws, ThreadID: e.thread.ID}, person); !errors.Is(err, sandbox.ErrStartsHeld) || d.State(st.Row.ProviderRef) != sandbox.ProviderPaused {
		t.Fatalf("a shell = %v, provider %s, want it still paused", err, d.State(st.Row.ProviderRef))
	}
	if again, err := e.ensure(); err != nil || again.Row.ID != st.Row.ID || d.State(st.Row.ProviderRef) != sandbox.ProviderRunning {
		t.Fatalf("a turn that was already there = %+v, %v", again, err)
	}
}

// holdAt is a store where the hold begins at one step of a start.
type holdAt struct {
	*db.DB
	admit, build bool
}

func (d *holdAt) hold(ctx context.Context, now *bool) {
	if *now {
		*now = false
		_, _ = d.StartTurnHold(ctx, "test", 1)
	}
}

func (d *holdAt) AdmitCreateCloudSandbox(ctx context.Context, row db.CloudSandboxRow, limit db.CloudLimits, c []db.CloudServiceAdmission, a, b db.CloudEventRow) (db.CloudAdmissionOutcome, error) {
	d.hold(ctx, &d.admit)
	return d.DB.AdmitCreateCloudSandbox(ctx, row, limit, c, a, b)
}

func (d *holdAt) StartCloudSnapshotBuild(ctx context.Context, id, sandboxID string, at time.Time) (bool, error) {
	ok, err := d.DB.StartCloudSnapshotBuild(ctx, id, sandboxID, at)
	d.hold(ctx, &d.build)
	return ok, err
}

func TestHoldBeginsWhileASandboxStarts(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t, longLived, "a")
	hold := holdStarts(t, e)
	svc, _ := e.sweeper(&holdAt{DB: e.store, admit: true})
	defer svc.Stop()
	shell := sandbox.StartRequest{WorkspaceID: e.ws, ThreadID: e.thread.ID}
	if _, err := svc.WakeForThread(ctx, shell, person); !errors.Is(err, sandbox.ErrStartsHeld) {
		t.Fatalf("a shell whose admission met the hold = %v", err)
	}
	if row, err := e.store.GetLiveThreadSandbox(ctx, e.thread.ID); err == nil {
		t.Fatalf("it left a sandbox: %+v", row)
	}
	hold(false)
	if _, err := svc.WakeForThread(ctx, shell, person); err != nil {
		t.Fatalf("after the hold: %v", err)
	}
}

// The hold begins right after a snapshot build was claimed: the build waits in the queue and runs once.
func TestHoldBeginsWhileASnapshotBuildStarts(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t, nil, "a")
	hold := holdStarts(t, e)
	svc, _ := e.sweeper(&holdAt{DB: e.store, build: true})
	defer svc.Stop()
	svc.SetSetupRunner(&scrubRunner{})
	repo := "github.com/acme/hold-claim-" + e.thread.ID[:6]
	t.Cleanup(func() {
		_, _ = e.store.Pool().Exec(context.Background(), `DELETE FROM cloud_snapshots WHERE repo = $1`, repo)
	})
	row, err := svc.RebuildSnapshot(ctx, projectOf(t, e, repo), e.ws, sandbox.RepoInfo{Repo: repo, DefaultBranch: "main", Enabled: true}, "")
	if err != nil {
		t.Fatal(err)
	}
	for until := time.Now().Add(3 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		h, _ := e.store.GetTurnHold(ctx)
		got, err := e.store.GetCloudSnapshot(ctx, row.ID)
		if err != nil || got.Status == "failed" || time.Now().After(until) {
			t.Fatalf("snapshot during the hold: %s %s, %v", got.Status, got.Error, err)
		}
		if h.Active && got.Status == string(protocol.CloudSnapshotQueued) {
			break
		}
	}
	hold(false)
	waitSnapshot(t, e, row.ID, "ready")
}

// probeDriver counts sandboxes that a connection test starts.
type probeDriver struct {
	*fake.Driver
	starts atomic.Int32
}

func (d *probeDriver) Capabilities() sandbox.Capabilities {
	c := d.Driver.Capabilities()
	c.Isolation = sandbox.IsolationMicroVM
	return c
}

func (d *probeDriver) Create(context.Context, sandbox.CallMeta, sandbox.CreateSpec) (sandbox.Conn, sandbox.Info, sandbox.CallResult, error) {
	d.starts.Add(1)
	return sandbox.Conn{}, sandbox.Info{}, sandbox.CallResult{}, errors.New("no test sandbox here")
}

func TestStartHoldRefusesTheConnectionTest(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t, longLived, "a")
	d := &probeDriver{}
	var id string
	svc := sandbox.New(sandbox.Options{Store: e.store, Config: e.cfg, Scope: e.svc.Scope(), Billing: e.bill, Tokens: tokens{}, Nodes: &nodes{up: map[string]bool{"*": true}},
		ServerBaseURL: "http://sandbox-test.invalid", ServerWSURL: "ws://test/ws/nodes",
		Factories: map[sandbox.ProviderID]sandbox.DriverFactory{sandbox.ProviderFake: func(row db.CloudServiceRow) (sandbox.Driver, error) {
			f, ok := e.drivers[row.ID]
			if !ok {
				return nil, errors.New("another test's service")
			}
			d.Driver, id = f, row.ID
			return d, nil
		}}})
	defer svc.Stop()
	if err := svc.LoadServices(ctx); err != nil {
		t.Fatal(err)
	}
	hold := holdStarts(t, e)
	hold(true)
	if out, err := svc.TestService(ctx, id); err != nil || out.OK || out.Error != sandbox.ErrStartsHeld.Error() || d.starts.Load() != 0 {
		t.Fatalf("test during a hold = %+v, %v, %d starts", out, err, d.starts.Load())
	}
	hold(false)
	if _, err := svc.TestService(ctx, id); err != nil || d.starts.Load() != 1 {
		t.Fatalf("test after it = %v, %d starts", err, d.starts.Load())
	}
}
