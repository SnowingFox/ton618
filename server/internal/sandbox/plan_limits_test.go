package sandbox_test

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/sandbox"
	"github.com/SnowingFox/ton618/server/internal/sandbox/providers/fake"
)

// planBilling is a billing with one plan for every workspace.
type planBilling struct {
	*billing
	mu      sync.Mutex
	plan    sandbox.PlanLimits
	off     bool // a server that doesn't bill
	broke   bool
	atFloor bool
}

func (b *planBilling) set(fn func(*planBilling)) { b.mu.Lock(); fn(b); b.mu.Unlock() }

func (b *planBilling) PlansApply() bool { b.mu.Lock(); defer b.mu.Unlock(); return !b.off }

func (b *planBilling) SandboxPlan(context.Context, string) (sandbox.PlanLimits, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.plan, nil
}

func (b *planBilling) PlanWithSize(_ context.Context, _, memoryMB int) string {
	if memoryMB > 64<<10 {
		return ""
	}
	return "Pro"
}

func (b *planBilling) Stopped(context.Context, string, string) (string, bool, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if !b.broke {
		return "", false, nil
	}
	return protocol.CloudErrOutOfCredits, b.atFloor, nil
}

func (b *planBilling) AdmitSandbox(context.Context, string, string) (bool, string, string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return !b.broke, protocol.CloudErrOutOfCredits, "Paused, no credits"
}

// newPlanEnv has sandboxes of 4 GB, and a plan with 8 GB at once and nothing larger than that.
func newPlanEnv(t *testing.T, mutate func(*sandbox.Config)) (*placeEnv, *planBilling) {
	t.Helper()
	e := newPlaceEnv(t, func(c *sandbox.Config) {
		if mutate != nil {
			mutate(c)
		}
	})
	b := &planBilling{billing: e.bill, plan: sandbox.PlanLimits{Name: "Free", MemoryMB: 8192, MaxVCPU: 2, MaxMemoryMB: 8192}}
	e.svc = e.serverWith(b)
	return e, b
}

// serverWith is another server on the same database and provider.
func (e *placeEnv) serverWith(b sandbox.Billing) *sandbox.Service {
	e.t.Helper()
	svc := sandbox.New(sandbox.Options{Store: e.store, Config: e.cfg, Scope: e.svc.Scope(), Billing: b, Tokens: tokens{}, Nodes: &nodes{up: map[string]bool{"*": true}}, ServerWSURL: "ws://test/ws/nodes",
		Factories: map[sandbox.ProviderID]sandbox.DriverFactory{sandbox.ProviderFake: func(r db.CloudServiceRow) (sandbox.Driver, error) {
			if e.drivers[r.ID] == nil {
				return nil, errors.New("not this test's service")
			}
			if r.WorkspaceID != "" {
				return e.drivers[r.ID], nil
			}
			return e.drv, nil
		}}})
	if err := svc.LoadServices(context.Background()); err != nil {
		e.t.Fatal(err)
	}
	svc.SetWorkSaver(proven)
	return svc
}

// The memory of a plan counts everybody's running sandboxes in the workspace, also when they start at once, and replaces the
// limits of the settings. An idle one makes room, whoever has it.
func TestMemoryOfThePlan(t *testing.T) {
	ctx := context.Background()
	e, b := newPlanEnv(t, func(c *sandbox.Config) { c.Person.Running, c.Person.MemoryMB, c.MaxRunning = 1, 4096, 1 })
	var wg sync.WaitGroup
	var mu sync.Mutex
	started := map[string]*sandbox.Started{}
	reqs := map[string]sandbox.StartRequest{}
	for _, user := range []string{"usr-a", "usr-a2", "usr-b", "usr-c", "usr-d"} {
		reqs[user] = e.req(strings.TrimSuffix(user, "2"), "trn_"+user)
	}
	for user, req := range reqs {
		wg.Go(func() {
			st, err := e.svc.Ensure(ctx, req)
			mu.Lock()
			defer mu.Unlock()
			if err == nil {
				started[user] = st
			} else if p := sandbox.FullPlace(err); p == nil || p.Scope != protocol.CloudPlaceWorkspace || p.Unit != protocol.CloudPlaceMemory || p.Used != 8192 || p.Limit != 8192 || p.Need != 4096 {
				t.Errorf("%s: %+v (%v)", user, p, err)
			}
		})
	}
	wg.Wait()
	if len(started) != 2 {
		t.Fatalf("%d run, want 2", len(started))
	}
	if _, err := e.otherWorkspace(t, e.svc, "usr-a"); err != nil {
		t.Errorf("another workspace has its own plan: %v", err)
	}
	req := e.req("usr-e", "trn_e")
	_, err := e.svc.Ensure(ctx, req)
	w := e.svc.WaitForPlace(req, *sandbox.FullPlace(err))
	for _, st := range started {
		e.svc.Hold(ctx, st, "t", "t")(ctx) // its turn is over
		break
	}
	if !w.MakeRoom(ctx) {
		t.Fatal("somebody else's idle sandbox made no room")
	}
	if _, err := e.svc.Ensure(ctx, req); err != nil {
		t.Errorf("with room: %v", err)
	}
	w.Leave()
	// The same server without billing: the limits of the settings again.
	b.set(func(b *planBilling) { b.off = true })
	_, err = e.svc.Ensure(ctx, e.req("usr-e", "trn_off"))
	if p := sandbox.FullPlace(err); p == nil || p.Scope != protocol.CloudPlacePerson {
		t.Errorf("a server that doesn't bill: %+v (%v)", p, err)
	}
}

func TestLargestSizeOfThePlan(t *testing.T) {
	ctx := context.Background()
	e, b := newPlanEnv(t, func(c *sandbox.Config) { c.DefaultSize = "big" })
	big := e.req("usr-a", "trn_big")
	big.Size = "big"
	_, err := e.svc.Ensure(ctx, big)
	if code, text := codeAndText(err); code != protocol.CloudErrPlanSize || !strings.Contains(text, "4 vCPU and 16 GB") || !strings.HasSuffix(text, "The Pro plan has it") || sandbox.FullPlace(err) != nil {
		t.Errorf("a size above the plan: %s: %s", code, text)
	}
	// Nobody chose the default, so the largest that the plan has takes its place.
	st, err := e.svc.Ensure(ctx, e.req("usr-a", "trn_default"))
	if err != nil || st.Row.Size != "small" {
		t.Fatalf("without a choice: %+v, %v", st, err)
	}
	// One from before the plan got smaller still runs, alone.
	b.set(func(b *planBilling) {
		b.plan = sandbox.PlanLimits{Name: "Pro", MemoryMB: 65536, MaxVCPU: 8, MaxMemoryMB: 32768}
	})
	old, err := e.svc.Ensure(ctx, big)
	if err != nil || old.Row.MemoryMB != 16384 {
		t.Fatalf("on the larger plan: %+v, %v", old, err)
	}
	b.set(func(b *planBilling) {
		b.plan = sandbox.PlanLimits{Name: "Free", MemoryMB: 8192, MaxVCPU: 2, MaxMemoryMB: 8192}
	})
	actor := sandbox.Actor{Kind: protocol.CloudActorUser, ID: "usr-a"}
	for _, r := range []*sandbox.Started{old, st} {
		e.svc.Hold(ctx, r, "t", "t")(ctx)
		if _, err := e.svc.Pause(ctx, r.Row.ID, actor, "user"); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := e.svc.Ensure(ctx, big); err != nil {
		t.Errorf("it doesn't wake alone: %v", err)
	}
	if _, err := e.svc.Ensure(ctx, e.req("usr-b", "trn_beside")); sandbox.FullPlace(err) == nil {
		t.Errorf("another one beside it: %v", err)
	}
}

// A workspace with a service of its own runs only there: outside the memory of its plan, its largest size and its credits, and
// with the service's own limit. Nobody else runs there.
func TestOwnServiceIsOutsideThePlan(t *testing.T) {
	ctx := context.Background()
	e, b := newPlanEnv(t, nil)
	if _, err := e.svc.Ensure(ctx, e.req("usr-a", "trn_before")); err != nil {
		t.Fatal(err)
	}
	id := sandbox.NewServiceID()
	e.drivers[id] = fake.New(fake.Options{Record: true, TickEvery: 20 * time.Millisecond, MemoryPause: true})
	t.Cleanup(e.drivers[id].Close)
	if _, err := e.store.UpsertCloudService(ctx, db.CloudServiceRow{ID: id, Name: id, Provider: "fake", Enabled: true, Priority: -5, MaxRunning: 3, WorkspaceID: e.ws, Source: "db", Config: json.RawMessage(`{}`)}, false); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = e.store.Pool().Exec(context.Background(), `DELETE FROM cloud_sandboxes WHERE service_id = $1`, id)
		_, _ = e.store.Pool().Exec(context.Background(), `DELETE FROM cloud_services WHERE id = $1`, id)
	})
	if err := e.svc.LoadServices(ctx); err != nil {
		t.Fatal(err)
	}
	b.set(func(b *planBilling) { b.broke = true })
	for _, turn := range []string{"own1", "own2", "own3"} {
		req := e.req("usr-a", turn)
		req.Size = "big"
		st, err := e.svc.Ensure(ctx, req)
		if err != nil || st.Row.ServiceID != id || st.Row.MemoryMB != 16384 {
			t.Fatalf("%s: %+v, %v", turn, st, err)
		}
	}
	_, err := e.svc.Ensure(ctx, e.req("usr-a", "own4"))
	if p := sandbox.FullPlace(err); p == nil || p.Scope != protocol.CloudPlaceService || p.ServiceID != id || p.Limit != 3 {
		t.Errorf("the fourth: %+v (%v)", p, err)
	}
	use, err := e.store.WorkspacePlanUse(ctx, e.ws)
	if err != nil || use.MemoryMB != 4096 {
		t.Errorf("the plan counts %d MB, %v: want the one from before", use.MemoryMB, err)
	}
	b.set(func(b *planBilling) { b.broke = false })
	if st, err := e.otherWorkspace(t, e.svc, "usr-b"); err != nil || st.Row.ServiceID == id {
		t.Errorf("another workspace: %+v, %v", st, err)
	}
}

// Whoever waits keeps the place when the server stops: the next one has the same line, and nobody new goes first.
func TestTheLineSurvivesARestart(t *testing.T) {
	ctx := context.Background()
	e, b := newPlanEnv(t, nil)
	_, endA := e.used("usr-a", "a")
	_, endB := e.used("usr-b", "b")
	wait := func(svc *sandbox.Service, req sandbox.StartRequest) *sandbox.PlaceWait {
		t.Helper()
		_, err := svc.Ensure(ctx, req)
		p := sandbox.FullPlace(err)
		if p == nil {
			t.Fatalf("%s: %v", req.TurnID, err)
		}
		return svc.WaitForPlace(req, *p)
	}
	first, second, third := e.req("usr-c", "first"), e.req("usr-d", "second"), e.req("usr-c", "third")
	w1, w2, w3 := wait(e.svc, first), wait(e.svc, second), wait(e.svc, third)
	if got := []int{w1.Ahead(), w2.Ahead(), w3.Ahead()}; !slices.Equal(got, []int{0, 1, 2}) {
		t.Fatalf("ahead: %v", got)
	}
	for _, w := range []*sandbox.PlaceWait{w1, w2, w3} {
		w.Keep()
	}
	if use, err := e.store.WorkspacePlanUse(ctx, e.ws); err != nil || use.Waiting != 3 {
		t.Errorf("%d wait, %v", use.Waiting, err)
	}

	next := e.serverWith(b)
	if err := next.RestorePlaces(ctx); err != nil {
		t.Fatal(err)
	}
	endA()
	endB()
	// Both rest, so there is room, but not for somebody new.
	e.sql(`UPDATE cloud_sandboxes SET state = 'paused' WHERE workspace_id = $1`, e.ws)
	if _, err := next.Ensure(ctx, e.req("usr-e", "new")); sandbox.FullPlace(err) == nil {
		t.Errorf("a new one overtook the line: %v", err)
	}
	// Their turns come back in another order and with other ids, and have the places from before.
	third.TurnID, first.TurnID, second.TurnID = "third-again", "first-again", "second-again"
	w3, w1 = wait(next, third), next.WaitForPlace(first, db.CloudPlace{Scope: protocol.CloudPlaceWorkspace, Unit: protocol.CloudPlaceMemory})
	if w1.Ahead() != 0 || w3.Ahead() != 2 { // the second has not come back yet, and is not passed
		t.Errorf("ahead after the restart: first %d, third %d", w1.Ahead(), w3.Ahead())
	}
	if _, err := next.Ensure(ctx, first); err != nil {
		t.Errorf("the first: %v", err)
	}
	w1.Leave()
	if err := next.LeavePlace(ctx, second.ThreadID, "second"); err != nil { // its turn was stopped
		t.Fatal(err)
	}
	if w3.Ahead() != 0 {
		t.Errorf("the third still has %d ahead", w3.Ahead())
	}
	w3.Leave()
	if rows, err := e.store.ListCloudPlaceWaits(ctx); err != nil || slices.ContainsFunc(rows, func(r db.CloudPlaceWait) bool { return r.WorkspaceID == e.ws }) {
		t.Errorf("left in the line: %+v, %v", rows, err)
	}
}

// Without credits a turn waits, and is told so. A sandbox that nobody uses is saved and paused at once. At the floor the turns
// that still run are ended.
func TestSandboxesWithoutCredits(t *testing.T) {
	ctx := context.Background()
	e, b := newPlanEnv(t, func(c *sandbox.Config) { c.IdleAfter = time.Hour })
	r, end := e.used("usr-a", "a")
	b.set(func(b *planBilling) { b.broke = true })
	_, err := e.svc.Ensure(ctx, e.req("usr-b", "waits"))
	if p := sandbox.FullPlace(err); p == nil || p.Scope != protocol.CloudPlaceCredits || p.Pause == nil || p.Pause.Code != protocol.CloudErrOutOfCredits || p.Pause.Message != "Paused, no credits" {
		t.Errorf("a new turn: %+v (%v)", p, err)
	}
	e.svc.Reconcile(ctx)
	if got := e.get(r.ID); got.State != protocol.CloudSandboxRunning {
		t.Errorf("its turn still runs, and the sandbox is %s", got.State)
	}
	end()
	e.svc.Reconcile(ctx)
	if got := e.get(r.ID); got.State != protocol.CloudSandboxPaused || got.SaveOutcome != db.CloudSaveSaved {
		t.Errorf("after its turn: %s, work %q", got.State, got.SaveOutcome)
	}
}

// While a turn waits for a machine or for credits nobody asks its Git host. It is asked once, right before the sandbox is made, and
// that answer counts, whatever it was before (TON-626).
func TestTheGitHostIsAskedOnceThereIsAPlace(t *testing.T) {
	ctx := context.Background()
	e, b := newPlanEnv(t, nil)
	e.svc.SetSetupRunner(&scrubRunner{})
	repo := sandbox.RepoInfo{Repo: "github.com/acme/asked-" + e.thread.ID[:6], DefaultBranch: "main", Enabled: true}
	t.Cleanup(func() {
		_, _ = e.store.Pool().Exec(context.Background(), `DELETE FROM cloud_snapshots WHERE repo = $1`, repo.Repo)
	})
	project := projectOf(t, e.env, repo.Repo)
	id := e.svc.PlanSnapshots(ctx, project, e.ws, repo, sandbox.DefaultBranchNow{Commit: "abc123", InputsHash: "h1"}).ID
	waitSnapshot(t, e.env, id, "ready")
	asked, may := 0, error(nil)
	req := func(user, turn string) sandbox.StartRequest {
		r := e.req(user, turn)
		r.Kind, r.ProjectID, r.Repo, r.DefaultBranch = protocol.CloudSandboxKindThread, project, repo.Repo, repo.DefaultBranch
		r.MayRead = func(context.Context) error { asked++; return may }
		return r
	}
	var ends []func()
	for _, turn := range []string{"one", "two"} { // the memory of the plan
		st, err := e.svc.Ensure(ctx, req("usr-a", turn))
		if err != nil || st.Row.StartedFrom != "snapshot" {
			t.Fatalf("%s: %+v, %v", turn, st, err)
		}
		release, err := e.svc.HoldChecked(ctx, st, turn, turn)
		if err != nil {
			t.Fatal(err)
		}
		ends = append(ends, func() { release(ctx); e.sql(`UPDATE cloud_sandboxes SET state = 'paused' WHERE id = $1`, st.Row.ID) })
	}
	if asked != 2 {
		t.Errorf("two starts asked %d times", asked)
	}
	for _, broke := range []bool{false, true} {
		b.set(func(b *planBilling) { b.broke = broke })
		asked = 0
		wait := req("usr-a", "waits")
		for range 20 {
			if _, err := e.svc.Ensure(ctx, wait); sandbox.FullPlace(err) == nil {
				t.Fatalf("no wait: %v", err)
			}
		}
		if asked != 0 {
			t.Errorf("without credits %v: 20 tries asked the Git host %d times", broke, asked)
		}
	}
	b.set(func(b *planBilling) { b.broke = false })
	for _, end := range ends {
		end()
	}
	asked, may = 0, errors.New("access was taken away while it waited")
	st, err := e.svc.Ensure(ctx, req("usr-b", "no longer"))
	if err != nil || asked != 1 || st.Row.StartedFrom != "template" || st.Snapshot != nil || !st.SnapshotNotTheirs {
		t.Errorf("without access: asked %d times, %+v, %v", asked, st, err)
	}
}

// The project's snapshot is at one service, and the sandbox gets a place only at another. It starts from the template, and says
// so: else its setup would be skipped, and the agent would have no dependencies (TON-626).
func TestASnapshotAtAnotherServiceIsNotUsed(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t, func(c *sandbox.Config) { c.MaxRunning = 0 }, "a", "b")
	e.svc.SetSetupRunner(&scrubRunner{})
	repo := sandbox.RepoInfo{Repo: "github.com/acme/elsewhere-" + e.thread.ID[:6], DefaultBranch: "main", Enabled: true}
	t.Cleanup(func() {
		_, _ = e.store.Pool().Exec(context.Background(), `DELETE FROM cloud_snapshots WHERE repo = $1`, repo.Repo)
	})
	project := projectOf(t, e, repo.Repo)
	snap := waitSnapshot(t, e, e.svc.PlanSnapshots(ctx, project, e.ws, repo, sandbox.DefaultBranchNow{Commit: "abc123", InputsHash: "h1"}).ID, "ready")
	asked := 0
	start := func(turn string) *sandbox.Started {
		t.Helper()
		th, err := e.store.CreateThread(ctx, protocol.Thread{WorkspaceID: e.ws, Title: turn, Harness: protocol.HarnessClaudeCode})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = e.store.DeleteThread(context.Background(), th.ID) })
		st, err := e.svc.Ensure(ctx, sandbox.StartRequest{WorkspaceID: e.ws, ThreadID: th.ID, ProjectID: project, OwnerUserID: "usr-a", TurnID: turn, Kind: protocol.CloudSandboxKindThread,
			Repo: repo.Repo, DefaultBranch: repo.DefaultBranch, MayRead: func(context.Context) error { asked++; return nil }})
		if err != nil {
			t.Fatal(err)
		}
		return st
	}
	if st := start("first"); st.Row.ServiceID != snap.ServiceID || st.Row.StartedFrom != "snapshot" || st.Snapshot == nil {
		t.Fatalf("where the snapshot is: %+v", st)
	}
	e.sql(`UPDATE cloud_services SET max_running = 1 WHERE id = $1`, snap.ServiceID) // it is full
	if err := e.svc.LoadServices(ctx); err != nil {
		t.Fatal(err)
	}
	asked = 0
	st := start("second")
	row := e.get(st.Row.ID)
	if row.ServiceID == snap.ServiceID || row.StartedFrom != "template" || row.SnapshotRef != "" || st.Snapshot != nil || st.SnapshotNotTheirs || st.SnapshotUnavailable || asked != 0 {
		t.Errorf("at the other service: from %s %q, snapshot %+v, not theirs %v, asked %d times", row.StartedFrom, row.SnapshotRef, st.Snapshot, st.SnapshotNotTheirs, asked)
	}
}
