package sandbox_test

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/sandbox"
	"github.com/SnowingFox/ton618/server/internal/sandbox/providers/fake"
)

// accountDriver has an account with a memory limit, and says what runs in a sandbox.
type accountDriver struct {
	*fake.Driver
	mu       sync.Mutex
	memoryMB int
	diskDay  float64
	usd      float64
	inside   map[string]string // by ref, "" = idle
	refuse   error             // of the next create
}

func (d *accountDriver) set(fn func(*accountDriver)) { d.mu.Lock(); fn(d); d.mu.Unlock() }

func (d *accountDriver) Capabilities() sandbox.Capabilities {
	c := d.Driver.Capabilities()
	c.Isolation = sandbox.IsolationContainer
	return c
}

func (d *accountDriver) Balance(context.Context, sandbox.CallMeta) (sandbox.Balance, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	return sandbox.Balance{USD: d.usd, At: time.Now(), MemoryMB: d.memoryMB, DiskGBDayUSD: d.diskDay}, nil
}

func (d *accountDriver) Create(ctx context.Context, meta sandbox.CallMeta, spec sandbox.CreateSpec) (sandbox.Conn, sandbox.Info, sandbox.CallResult, error) {
	d.mu.Lock()
	err := d.refuse
	d.refuse = nil
	d.mu.Unlock()
	if err != nil {
		return sandbox.Conn{}, sandbox.Info{}, sandbox.CallResult{}, err
	}
	return d.Driver.Create(ctx, meta, spec)
}

func (d *accountDriver) Exec(ctx context.Context, meta sandbox.CallMeta, c sandbox.Conn, spec sandbox.ExecSpec) (sandbox.ExecResult, error) {
	if strings.Contains(strings.Join(spec.Cmd, " "), "TON618_THREAD_ID") {
		d.mu.Lock()
		defer d.mu.Unlock()
		if d.inside[c.Ref] == "" {
			return sandbox.ExecResult{Stdout: "idle\n"}, nil
		}
		return sandbox.ExecResult{Stdout: d.inside[c.Ref]}, nil
	}
	return d.Driver.Exec(ctx, meta, c, spec)
}

type placeEnv struct {
	*env
	drv *accountDriver
}

// newPlaceEnv has sandboxes of 4 GB.
func newPlaceEnv(t *testing.T, mutate func(*sandbox.Config)) *placeEnv {
	t.Helper()
	e := &placeEnv{}
	e.env = newEnv(t, func(c *sandbox.Config) {
		c.IdleAfter, c.PausedRetention, c.MaxRunning = 5*time.Minute, time.Hour, 0
		c.Sizes, c.DefaultSize = []sandbox.Size{{ID: "small", VCPU: 2, MemoryMB: 4096, DiskMB: 8192}, {ID: "big", VCPU: 4, MemoryMB: 16384, DiskMB: 8192}}, "small"
		mutate(c)
	}, "a")
	for _, d := range e.drivers {
		e.drv = &accountDriver{Driver: d, usd: 100, inside: map[string]string{}}
	}
	e.svc = sandbox.New(sandbox.Options{Store: e.store, Config: e.cfg, Scope: e.svc.Scope(), Tokens: tokens{}, Nodes: &nodes{up: map[string]bool{"*": true}}, ServerWSURL: "ws://test/ws/nodes",
		Factories: map[sandbox.ProviderID]sandbox.DriverFactory{sandbox.ProviderFake: func(r db.CloudServiceRow) (sandbox.Driver, error) {
			if e.drivers[r.ID] == nil {
				return nil, errors.New("not this test's service")
			}
			return e.drv, nil
		}}})
	if err := e.svc.LoadServices(context.Background()); err != nil {
		t.Fatal(err)
	}
	e.svc.SetWorkSaver(proven)
	return e
}

func memoryOf(mb int) func(*sandbox.Config) {
	return func(c *sandbox.Config) { c.Person.MemoryMB = mb }
}

func (e *placeEnv) req(user, turn string) sandbox.StartRequest {
	e.t.Helper()
	th, err := e.store.CreateThread(context.Background(), protocol.Thread{WorkspaceID: e.ws, Title: turn, Harness: protocol.HarnessClaudeCode})
	if err != nil {
		e.t.Fatal(err)
	}
	e.t.Cleanup(func() { _ = e.store.DeleteThread(context.Background(), th.ID) })
	return sandbox.StartRequest{WorkspaceID: e.ws, ThreadID: th.ID, OwnerUserID: user, TurnID: turn, Waits: true}
}

// used starts a sandbox and lets a turn run in it. It returns the end of the turn.
func (e *placeEnv) used(user, turn string) (db.CloudSandboxRow, func()) {
	e.t.Helper()
	st, err := e.svc.Ensure(context.Background(), e.req(user, turn))
	if err != nil {
		e.t.Fatal(err)
	}
	release, err := e.svc.HoldChecked(context.Background(), st, turn, turn)
	if err != nil {
		e.t.Fatal(err)
	}
	return st.Row, func() { release(context.Background()) }
}

func (e *placeEnv) states(want map[string]protocol.CloudSandboxState) {
	e.t.Helper()
	for id, s := range want {
		if got := e.get(id).State; got != s {
			e.t.Errorf("sandbox %s is %s, want %s", id, got, s)
		}
	}
}

// The memory of a person's running sandboxes has a limit, over all workspaces. Paused ones don't count.
func TestMemoryLimitPerPerson(t *testing.T) {
	ctx := context.Background()
	e := newPlaceEnv(t, memoryOf(8192))
	person := sandbox.Actor{Kind: protocol.CloudActorUser, ID: "usr-a"}
	var wg sync.WaitGroup
	var mu sync.Mutex
	var in []*sandbox.Started
	for range 6 {
		wg.Go(func() {
			st, err := e.otherWorkspace(t, e.svc, "usr-a")
			mu.Lock()
			defer mu.Unlock()
			if err == nil {
				in = append(in, st)
			} else if code, text := codeAndText(err); code != protocol.CloudErrLimitReached || text != "Your running sandboxes use 8 of 8 GB of memory. Pause one first" {
				t.Errorf("%s: %s", code, text)
			}
		})
	}
	wg.Wait()
	if len(in) != 2 {
		t.Fatalf("%d run, want 2", len(in))
	}
	if _, err := e.otherWorkspace(t, e.svc, "usr-b"); err != nil {
		t.Fatalf("somebody else: %v", err)
	}
	_, err := e.svc.Ensure(ctx, e.req("usr-a", "trn_third"))
	if p := sandbox.FullPlace(err); p == nil || !reflect.DeepEqual(*p, db.CloudPlace{Scope: "person", Unit: "memory", Used: 8192, Limit: 8192, Need: 4096}) {
		t.Fatalf("what is full: %+v (%v)", p, err)
	}
	e.svc.Hold(ctx, in[0], "t", "t")(ctx)
	if _, err := e.svc.Pause(ctx, in[0].Row.ID, person, "user"); err != nil {
		t.Fatal(err)
	}
	if _, err := e.otherWorkspace(t, e.svc, "usr-a"); err != nil {
		t.Fatalf("with one paused: %v", err)
	}
	if _, err := e.svc.Resume(ctx, in[0].Row.ID, person); err == nil {
		t.Fatal("a wake over the limit")
	} else if code, _ := codeAndText(err); code != protocol.CloudErrLimitReached {
		t.Errorf("wake: %v", err)
	}
	big := e.req("usr-c", "trn_big")
	big.Size = "big"
	_, err = e.svc.Ensure(ctx, big)
	if code, text := codeAndText(err); sandbox.FullPlace(err) != nil || code != protocol.CloudErrLimitReached || !strings.Contains(text, "needs 16 GB") {
		t.Errorf("one that never fits: %v, to wait for %+v", err, sandbox.FullPlace(err))
	}
}

// The provider's account has a limit of its own. A top-up raises it, and nobody has to change a setting or restart.
func TestMemoryLimitOfTheAccount(t *testing.T) {
	ctx := context.Background()
	e := newPlaceEnv(t, memoryOf(0))
	e.drv.set(func(d *accountDriver) { d.memoryMB = 8192 })
	for _, user := range []string{"usr-a", "usr-b"} {
		if _, err := e.svc.Ensure(ctx, e.req(user, "trn_"+user)); err != nil {
			t.Fatal(err)
		}
	}
	req := e.req("usr-c", "trn_c")
	_, err := e.svc.Ensure(ctx, req)
	if p := sandbox.FullPlace(err); p == nil || p.Scope != "service" || p.Used != 8192 || p.Limit != 8192 {
		t.Fatalf("what is full: %+v (%v)", p, err)
	}
	if _, text := codeAndText(err); strings.ContainsAny(text, "0123456789") || !strings.Contains(text, "busy") {
		t.Errorf("people read %q", text)
	}
	e.drv.set(func(d *accountDriver) { d.memoryMB = 40960 })
	if _, err := e.svc.Ensure(ctx, req); err != nil {
		t.Fatalf("after the top-up: %v", err)
	}
	// Something else runs in the account, so it refuses although we counted a place. A turn waits, whatever is missing there.
	for reason, account := range map[string]bool{"memory": false, "count": false, "balance": true, "disk": true} {
		e.drv.set(func(d *accountDriver) {
			d.refuse = &sandbox.ProviderError{Op: "create sandbox", Message: "no room", Kind: sandbox.ErrNoRoom, Reason: reason}
		})
		if _, err := e.svc.Ensure(ctx, e.req("usr-d", "trn_"+reason)); sandbox.FullPlace(err) == nil || sandbox.FullPlace(err).Account != account {
			t.Errorf("no room because of %s: %v, to wait for %+v", reason, err, sandbox.FullPlace(err))
		}
	}
}

// At a limit the person's own sandbox that has been idle longest makes room. One with a turn, a terminal, a preview, a
// running command or a longer time that somebody asked for stays, and so does everybody else's.
func TestMakeRoom(t *testing.T) {
	ctx := context.Background()
	e := newPlaceEnv(t, memoryOf(6*4096))
	rows := map[string]db.CloudSandboxRow{}
	for i, name := range []string{"command", "terminal", "extended", "older", "newer"} {
		r, end := e.used("usr-a", name)
		end()
		e.sql(`UPDATE cloud_sandboxes SET last_active_at = NOW() - make_interval(mins => $2) WHERE id = $1`, r.ID, 60-i)
		rows[name] = e.get(r.ID)
	}
	working, end := e.used("usr-a", "working")
	defer end()
	other, endOther := e.used("usr-b", "other")
	endOther()
	e.sql(`UPDATE cloud_sandboxes SET last_active_at = NOW() - INTERVAL '3 hours' WHERE id = $1`, other.ID)
	e.drv.set(func(d *accountDriver) { d.inside[rows["command"].ProviderRef] = "busy\n" })
	closeTerminal := e.svc.Using(rows["terminal"].ID, 0)
	if _, err := e.svc.Extend(ctx, rows["extended"].ID, 60, sandbox.Actor{Kind: protocol.CloudActorUser, ID: "usr-a"}); err != nil {
		t.Fatal(err)
	}

	req := e.req("usr-a", "trn_new")
	full := func() *db.CloudPlace {
		t.Helper()
		_, err := e.svc.Ensure(ctx, req)
		p := sandbox.FullPlace(err)
		if p == nil {
			t.Fatalf("it is not full: %v", err)
		}
		return p
	}
	w := e.svc.WaitForPlace(req, *full())
	defer w.Leave()
	run, rest := protocol.CloudSandboxRunning, protocol.CloudSandboxPaused
	want := map[string]protocol.CloudSandboxState{working.ID: run, other.ID: run}
	for _, r := range rows {
		want[r.ID] = run
	}
	for _, step := range []struct {
		paused string
		before func()
	}{{paused: "older"}, {paused: "newer"}, {paused: ""}, {paused: "terminal", before: closeTerminal}, {paused: ""}} {
		if step.before != nil {
			step.before()
		}
		if made := w.MakeRoom(ctx); made != (step.paused != "") {
			t.Errorf("made room: %v, want %q", made, step.paused)
		}
		if step.paused != "" {
			want[rows[step.paused].ID] = rest
		}
		e.states(want)
	}
	if r := e.get(rows["older"].ID); r.SaveOutcome != db.CloudSaveSaved || e.drv.State(r.ProviderRef) != sandbox.ProviderPaused {
		t.Errorf("its work: %q, provider %q", r.SaveOutcome, e.drv.State(r.ProviderRef))
	}
	if st, err := e.svc.Ensure(ctx, req); err != nil || st.Row.State != run {
		t.Errorf("with room: %v", err)
	}
}

// Whoever came first starts first, also when a place is free for a moment. Somebody at a limit of their own holds up nobody.
func TestPlacesGoInTheOrderOfArrival(t *testing.T) {
	ctx := context.Background()
	e := newPlaceEnv(t, memoryOf(8192))
	e.drv.set(func(d *accountDriver) { d.memoryMB = 3 * 4096 })
	_, endA1 := e.used("usr-a", "a1")
	_, _ = e.used("usr-a", "a2")
	third, _ := e.used("usr-b", "b1")

	wait := func(req sandbox.StartRequest) *sandbox.PlaceWait {
		t.Helper()
		_, err := e.svc.Ensure(ctx, req)
		p := sandbox.FullPlace(err)
		if p == nil {
			t.Fatalf("%s: %v", req.TurnID, err)
		}
		return e.svc.WaitForPlace(req, *p)
	}
	own, c, d := e.req("usr-a", "own"), e.req("usr-c", "c"), e.req("usr-d", "d")
	wOwn, wC, wD := wait(own), wait(c), wait(d)
	defer wOwn.Leave()
	defer wD.Leave()
	if !wOwn.First() || !wC.First() || wD.First() {
		t.Fatalf("first: own %v, c %v, d %v", wOwn.First(), wC.First(), wD.First())
	}
	if _, err := e.svc.Kill(ctx, third.ID, seenNow(t, e.store, third.ID), sandbox.Actor{Kind: protocol.CloudActorUser, ID: "usr-b"}, protocol.CloudEndRequest); err != nil {
		t.Fatal(err)
	}
	for _, late := range []sandbox.StartRequest{d, e.req("usr-e", "e")} {
		if _, err := e.svc.Ensure(ctx, late); sandbox.FullPlace(err) == nil {
			t.Fatalf("%s overtook c: %v", late.TurnID, err)
		}
	}
	if _, err := e.svc.Ensure(ctx, c); err != nil {
		t.Fatalf("c is first: %v", err)
	}
	wC.Leave()
	if !wD.First() {
		t.Error("d is not next")
	}
	endA1()
	if !wOwn.MakeRoom(ctx) {
		t.Fatal("a's idle sandbox made no room")
	}
	if _, err := e.svc.Ensure(ctx, own); err != nil {
		t.Errorf("a at the own limit: %v", err)
	}
	var failed int
	if err := e.store.Pool().QueryRow(ctx, `SELECT COUNT(*) FROM cloud_sandboxes WHERE workspace_id = $1 AND state = 'failed'`, e.ws).Scan(&failed); err != nil || failed != 0 {
		t.Errorf("%d rows of tries that only waited, %v", failed, err)
	}
}

// New starts and wakes at once, each in a workspace of its own: one gets the last place.
func TestStartsAndWakesForTheLastPlace(t *testing.T) {
	ctx := context.Background()
	for _, scope := range []string{"person", "service"} {
		t.Run(scope, func(t *testing.T) {
			e := newPlaceEnv(t, memoryOf(map[string]int{"person": 4096}[scope]))
			if scope == "service" {
				e.drv.set(func(d *accountDriver) { d.memoryMB = 4096 })
			}
			var reqs []sandbox.StartRequest
			for i := range 4 {
				user := "usr-a"
				if scope == "service" {
					user = fmt.Sprintf("usr-%d", i)
				}
				st, err := e.otherWorkspace(t, e.svc, user)
				if err != nil {
					t.Fatal(err)
				}
				e.svc.Hold(ctx, st, "t", "t")(ctx)
				if _, err := e.svc.Pause(ctx, st.Row.ID, sandbox.Actor{Kind: protocol.CloudActorUser, ID: user}, "user"); err != nil {
					t.Fatal(err)
				}
				req := sandbox.StartRequest{WorkspaceID: st.Row.WorkspaceID, OwnerUserID: user, ThreadID: st.Row.ThreadID, TurnID: fmt.Sprintf("try-%d", i), Waits: true}
				if i >= 2 {
					req.ThreadID = e.req(user, "new").ThreadID
				}
				reqs = append(reqs, req)
			}
			begin, done := make(chan struct{}), make(chan error, len(reqs))
			for _, req := range reqs {
				go func() { <-begin; _, err := e.svc.Ensure(ctx, req); done <- err }()
			}
			close(begin)
			started := 0
			for range reqs {
				if err := <-done; err == nil {
					started++
				} else if p := sandbox.FullPlace(err); p == nil || p.Scope != scope || p.Used != 4096 || p.Need != 4096 {
					t.Errorf("what is full: %+v (%v)", p, err)
				}
			}
			if started != 1 {
				t.Errorf("%d started, want one", started)
			}
		})
	}
}

// The same size can have more memory at the next service, and that counts for the person there.
func TestMemoryOfTheServiceThatIsUsed(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t, func(c *sandbox.Config) {
		c.Person.MemoryMB, c.IdleAfter, c.PausedRetention, c.DefaultSize = 8192, time.Hour, time.Hour, "small"
		c.Sizes = []sandbox.Size{{ID: "small", VCPU: 2, MemoryMB: 4096, DiskMB: 8192}}
	}, "first", "second")
	rows, err := e.store.ListCloudServices(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range rows {
		switch {
		case e.drivers[r.ID] == nil:
			continue
		case r.Priority == 0:
			r.MaxRunning = 1
		default:
			r.Sizes = []protocol.CloudSize{{ID: "small", Label: "Small", VCPU: 4, MemoryMB: 16384, DiskMB: 8192}}
		}
		if _, err := e.store.UpsertCloudService(ctx, r, false); err != nil {
			t.Fatal(err)
		}
	}
	if err := e.svc.LoadServices(ctx); err != nil {
		t.Fatal(err)
	}
	if st, err := e.otherWorkspace(t, e.svc, "usr-a"); err != nil || st.Row.MemoryMB != 4096 {
		t.Fatalf("the first: %+v, %v", st, err)
	}
	_, err = e.otherWorkspace(t, e.svc, "usr-a")
	if p := sandbox.FullPlace(err); p == nil || p.Scope != "service" { // the second one never fits, the first has room again
		t.Errorf("4 and 16 GB with a limit of 8: %v, to wait for %+v", err, p)
	}
}

// Somebody opens a preview while the work is being saved: the sandbox stays.
func TestOpenedDuringTheSave(t *testing.T) {
	ctx := context.Background()
	e := newPlaceEnv(t, memoryOf(4096))
	r, end := e.used("usr-a", "one")
	end()
	req := e.req("usr-a", "two")
	_, err := e.svc.Ensure(ctx, req)
	w := e.svc.WaitForPlace(req, *sandbox.FullPlace(err))
	defer w.Leave()
	var closed func()
	e.svc.SetWorkSaver(saverFunc(func() (sandbox.SavedWork, error) {
		closed = e.svc.Using(r.ID, time.Minute)
		return sandbox.SavedWork{Complete: true}, nil
	}))
	if made := w.MakeRoom(ctx); made || closed == nil || e.get(r.ID).State != protocol.CloudSandboxRunning {
		t.Errorf("made room: %v, saved: %v, sandbox %s", made, closed != nil, e.get(r.ID).State)
	}
}

// A turn that no service had room for keeps its place in front of a later wake.
func TestNoWakeOvertakesAWaitingStart(t *testing.T) {
	ctx := context.Background()
	e := newPlaceEnv(t, memoryOf(8192))
	r, end := e.used("usr-a", "old")
	end()
	if _, err := e.svc.Pause(ctx, r.ID, sandbox.Actor{Kind: protocol.CloudActorUser, ID: "usr-a"}, "user"); err != nil {
		t.Fatal(err)
	}
	first := e.req("usr-b", "first")
	e.drv.set(func(d *accountDriver) {
		d.refuse = &sandbox.ProviderError{Op: "create", Kind: sandbox.ErrNoRoom, Reason: "memory", Message: "full"}
	})
	_, err := e.svc.Ensure(ctx, first)
	w := e.svc.WaitForPlace(first, *sandbox.FullPlace(err))
	wake := sandbox.StartRequest{WorkspaceID: r.WorkspaceID, OwnerUserID: r.OwnerUserID, ThreadID: r.ThreadID, TurnID: "later", Waits: true}
	if _, err := e.svc.Ensure(ctx, wake); sandbox.FullPlace(err) == nil {
		t.Errorf("the wake overtook it: %v", err)
	}
	w.Leave()
	if _, err := e.svc.Ensure(ctx, wake); err != nil {
		t.Errorf("nobody waits any more: %v", err)
	}
}

// Kept disks cost money also when nothing starts any more: the more there are, the earlier the guard stops.
func TestBalanceGuardCountsKeptDisks(t *testing.T) {
	ctx := context.Background()
	e := newPlaceEnv(t, func(c *sandbox.Config) { c.Person.BalanceStop, c.Person.BalanceLow = 2, 2.5 })
	e.drv.set(func(d *accountDriver) { d.usd, d.diskDay = 2.6, 0.1 }) // 8 GB cost 2.40 USD in 3 days
	if _, err := e.svc.Ensure(ctx, e.req("usr-a", "one")); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.Ensure(ctx, e.req("usr-a", "two")); err != nil {
		t.Fatalf("one disk, 2.60 USD: %v", err)
	}
	_, err := e.svc.Ensure(ctx, e.req("usr-a", "three")) // two disks cost 4.80 USD
	if code, _ := codeAndText(err); code != protocol.CloudErrFull {
		t.Errorf("two disks, 2.60 USD: %v", err)
	}
}

// When the service keeps as many as it may, somebody with sandboxes of their own reads what helps.
func TestKeptLimitOfTheServiceSaysWhatHelps(t *testing.T) {
	ctx := context.Background()
	e := newPlaceEnv(t, func(c *sandbox.Config) { c.MaxKeptService = 1 })
	if _, err := e.svc.Ensure(ctx, e.req("usr-a", "one")); err != nil {
		t.Fatal(err)
	}
	for user, want := range map[string]string{"usr-a": protocol.CloudErrKeptLimitReached, "usr-b": protocol.CloudErrFull} {
		_, err := e.svc.Ensure(ctx, e.req(user, "two-"+user))
		code, text := codeAndText(err)
		p := sandbox.FullPlace(err)
		if code != want || (p != nil) != (user == "usr-b") || (user == "usr-a") != strings.Contains(text, "End one of yours") {
			t.Errorf("%s: %s %q, to wait for %+v", user, code, text, p)
		}
	}
}

// A turn waits also when every service keeps as many sandboxes as it may, or the account has no money or disk left (TON-546).
// It keeps its place in front of later new sandboxes, holds up no wake, and nobody's sandbox is paused for it.
func TestATurnWaitsWhenCloudIsFull(t *testing.T) {
	ctx := context.Background()
	for name, full := range map[string]struct {
		limit      func(*sandbox.Config)
		begin, end func(e *placeEnv, old db.CloudSandboxRow)
		inOrder    bool
	}{
		"kept": {limit: func(c *sandbox.Config) { c.MaxKeptService = 2 }, inOrder: true, end: func(e *placeEnv, old db.CloudSandboxRow) {
			if _, err := e.svc.Kill(ctx, old.ID, seenNow(e.t, e.store, old.ID), sandbox.Actor{Kind: protocol.CloudActorUser, ID: "usr-a"}, protocol.CloudEndRequest); err != nil {
				e.t.Fatal(err)
			}
		}},
		"balance": {limit: func(c *sandbox.Config) { c.Person.BalanceStop, c.Person.BalanceLow = 2, 2 },
			begin: func(e *placeEnv, _ db.CloudSandboxRow) { e.drv.set(func(d *accountDriver) { d.usd = 1 }) },
			end:   func(e *placeEnv, _ db.CloudSandboxRow) { e.drv.set(func(d *accountDriver) { d.usd = 100 }) }},
	} {
		t.Run(name, func(t *testing.T) {
			e := newPlaceEnv(t, full.limit)
			old, endOld := e.used("usr-a", "old")
			endOld()
			idle, endIdle := e.used("usr-b", "idle")
			endIdle()
			if _, err := e.svc.Pause(ctx, old.ID, sandbox.Actor{Kind: protocol.CloudActorUser, ID: "usr-a"}, "user"); err != nil {
				t.Fatal(err)
			}
			if full.begin != nil {
				full.begin(e, old)
			}
			first, later := e.req("usr-c", "first"), e.req("usr-d", "later")
			_, err := e.svc.Ensure(ctx, first)
			p := sandbox.FullPlace(err)
			if p == nil || p.Scope != "service" || p.PauseHelps() {
				t.Fatalf("what is full: %+v (%v)", p, err)
			}
			w := e.svc.WaitForPlace(first, *p)
			defer w.Leave()
			if !w.First() || w.MakeRoom(ctx) || e.get(idle.ID).State != protocol.CloudSandboxRunning {
				t.Errorf("first %v, the idle one is %s", w.First(), e.get(idle.ID).State)
			}
			wake := sandbox.StartRequest{WorkspaceID: old.WorkspaceID, OwnerUserID: "usr-a", ThreadID: old.ThreadID, TurnID: "wake", Waits: true}
			if _, err := e.svc.Ensure(ctx, wake); err != nil {
				t.Errorf("a wake is held up: %v", err)
			}
			if full.inOrder { // somebody with an own sandbox reads what helps, also while others wait
				if _, err := e.svc.Ensure(ctx, e.req("usr-a", "own")); sandbox.FullPlace(err) != nil {
					t.Errorf("with an own sandbox: %v", err)
				} else if code, _ := codeAndText(err); code != protocol.CloudErrKeptLimitReached {
					t.Errorf("with an own sandbox: %s, %v", code, err)
				}
			}
			full.end(e, e.get(old.ID))
			if full.inOrder {
				if _, err := e.svc.Ensure(ctx, later); sandbox.FullPlace(err) == nil {
					t.Errorf("a later one overtook it: %v", err)
				}
			}
			if _, err := e.svc.Ensure(ctx, first); err != nil {
				t.Errorf("with room: %v", err)
			}
			var failed int
			if err := e.store.Pool().QueryRow(ctx, `SELECT COUNT(*) FROM cloud_sandboxes WHERE workspace_id = $1 AND state = 'failed' AND owner_user_id IN ('usr-c', 'usr-d')`, e.ws).Scan(&failed); err != nil || failed != 0 {
				t.Errorf("%d rows of tries that only waited, %v", failed, err)
			}
		})
	}
}

// No service may keep another sandbox: then a pause makes no room, whatever other limit is reached as well, and the person's
// idle sandbox runs on (TON-561). When one service may, the pause helps and the new sandbox starts there.
func TestNoPauseThatMakesNoRoom(t *testing.T) {
	ctx := context.Background()
	limits := map[string]func(*sandbox.Config){
		"running":   func(c *sandbox.Config) { c.Person.Running = 1 },
		"memory":    func(c *sandbox.Config) { c.Person.MemoryMB = 4096 },
		"workspace": func(c *sandbox.Config) { c.MaxRunning = 1 },
	}
	for name, limit := range limits {
		for _, services := range [][]string{{"a"}, {"a", "b"}} {
			t.Run(fmt.Sprintf("%s, %d", name, len(services)), func(t *testing.T) {
				e := &placeEnv{env: newEnv(t, func(c *sandbox.Config) {
					c.IdleAfter, c.PausedRetention, c.MaxRunning, c.MaxKeptService = time.Hour, time.Hour, 0, 1
					c.Sizes, c.DefaultSize = []sandbox.Size{{ID: "small", VCPU: 2, MemoryMB: 4096, DiskMB: 8192}}, "small"
					limit(c)
				}, services...)}
				e.svc.SetWorkSaver(proven)
				old, end := e.used("usr-a", "old")
				end()
				req := e.req("usr-a", "new")
				_, err := e.svc.Ensure(ctx, req)
				p := sandbox.FullPlace(err)
				if len(services) == 1 {
					if code, text := codeAndText(err); code != protocol.CloudErrKeptLimitReached || p != nil || !strings.Contains(text, "End one of yours") {
						t.Errorf("%s %q, to wait for %+v", code, text, p)
					}
					if got := e.get(old.ID); got.State != protocol.CloudSandboxRunning {
						t.Errorf("the idle one is %s", got.State)
					}
					return
				}
				if p == nil || p.Scope == "service" {
					t.Fatalf("to wait for %+v (%v)", p, err)
				}
				w := e.svc.WaitForPlace(req, *p)
				defer w.Leave()
				if !w.MakeRoom(ctx) || e.get(old.ID).State != protocol.CloudSandboxPaused {
					t.Errorf("the idle one is %s", e.get(old.ID).State)
				}
				if st, err := e.svc.Ensure(ctx, req); err != nil || st.Row.ServiceID == old.ServiceID {
					t.Errorf("with room: %+v, %v", st, err)
				}
			})
		}
	}
}

// A sandbox that never fits doesn't wait until a service may keep another one.
func TestTooLargeWhileNoServiceKeepsAnother(t *testing.T) {
	ctx := context.Background()
	e := newPlaceEnv(t, func(c *sandbox.Config) { c.Person.MemoryMB, c.MaxKeptService = 8192, 1 })
	if _, err := e.svc.Ensure(ctx, e.req("usr-a", "one")); err != nil {
		t.Fatal(err)
	}
	req := e.req("usr-b", "big")
	if _, err := e.svc.Ensure(ctx, req); sandbox.FullPlace(err) == nil || len(sandbox.FullPlace(err).Kept) != 1 {
		t.Errorf("one that fits: %v", err)
	}
	req.Size = "big"
	_, err := e.svc.Ensure(ctx, req)
	if code, text := codeAndText(err); code != protocol.CloudErrLimitReached || sandbox.FullPlace(err) != nil || !strings.Contains(text, "Pick a smaller size") {
		t.Errorf("one that never fits: %s %q", code, text)
	}
}

// Two services: "a" keeps as many sandboxes as it may, "b" has room, but the large size never fits there. Whoever wants the large
// one waits only when "a" can run it one day, and leaves "b" to everybody else (TH-2784).
func TestAWaitForAKeptPlaceLeavesTheOtherServices(t *testing.T) {
	ctx := context.Background()
	for name, account := range map[string]int{"it fits at a": 16384, "it fits nowhere": 4096} {
		t.Run(name, func(t *testing.T) {
			e := &placeEnv{env: newEnv(t, func(c *sandbox.Config) {
				c.IdleAfter, c.PausedRetention, c.MaxRunning, c.MaxKeptService, c.Person.MemoryMB = time.Hour, time.Hour, 0, 1, 8192
				c.Sizes, c.DefaultSize = []sandbox.Size{{ID: "small", VCPU: 2, MemoryMB: 4096, DiskMB: 8192}, {ID: "big", VCPU: 4, MemoryMB: 8192, DiskMB: 8192}}, "small"
			}, "a", "b")}
			rows, err := e.store.ListCloudServices(ctx)
			if err != nil {
				t.Fatal(err)
			}
			var a, b string
			for _, r := range rows {
				switch {
				case e.drivers[r.ID] == nil:
				case r.Priority == 0:
					a = r.ID
				default:
					b, r.Sizes = r.ID, []protocol.CloudSize{{ID: "big", Label: "Big", VCPU: 4, MemoryMB: 16384, DiskMB: 8192}}
					if _, err := e.store.UpsertCloudService(ctx, r, false); err != nil {
						t.Fatal(err)
					}
				}
			}
			e.svc = sandbox.New(sandbox.Options{Store: e.store, Config: e.cfg, Scope: e.svc.Scope(), Tokens: tokens{}, Nodes: &nodes{up: map[string]bool{"*": true}}, ServerWSURL: "ws://test/ws/nodes",
				Factories: map[sandbox.ProviderID]sandbox.DriverFactory{sandbox.ProviderFake: func(r db.CloudServiceRow) (sandbox.Driver, error) {
					if e.drivers[r.ID] == nil {
						return nil, errors.New("not this test's service")
					}
					return &accountDriver{Driver: e.drivers[r.ID], usd: 100, memoryMB: map[string]int{a: account, b: 16384}[r.ID], inside: map[string]string{}}, nil
				}}})
			if err := e.svc.LoadServices(ctx); err != nil {
				t.Fatal(err)
			}
			e.svc.SetWorkSaver(proven)
			old, end := e.used("usr-a", "old")
			end()
			if old.ServiceID != a {
				t.Fatalf("the first one is at %s", old.ServiceID)
			}

			large := e.req("usr-b", "large")
			large.Size = "big"
			_, err = e.svc.Ensure(ctx, large)
			p := sandbox.FullPlace(err)
			if account < 8192 {
				if code, text := codeAndText(err); p != nil || code != protocol.CloudErrLimitReached || !strings.Contains(text, "Pick a smaller size") {
					t.Fatalf("%s %q, to wait for %+v", code, text, p)
				}
				return
			}
			if p == nil || !reflect.DeepEqual(p.Kept, []string{a}) {
				t.Fatalf("to wait for %+v (%v)", p, err)
			}
			w := e.svc.WaitForPlace(large, *p)
			defer w.Leave()
			if st, err := e.svc.Ensure(ctx, e.req("usr-c", "small")); err != nil || st.Row.ServiceID != b {
				t.Fatalf("a small one: %+v, %v", st, err)
			}
			if _, err := e.svc.Kill(ctx, old.ID, seenNow(t, e.store, old.ID), sandbox.Actor{Kind: protocol.CloudActorUser, ID: "usr-a"}, protocol.CloudEndRequest); err != nil {
				t.Fatal(err)
			}
			if _, err := e.svc.Ensure(ctx, e.req("usr-d", "late")); sandbox.FullPlace(err) == nil {
				t.Errorf("a later one took the place at a: %v", err)
			}
			if st, err := e.svc.Ensure(ctx, large); !w.First() || err != nil || st.Row.ServiceID != a {
				t.Errorf("first %v: %+v, %v", w.First(), st, err)
			}
		})
	}
}
