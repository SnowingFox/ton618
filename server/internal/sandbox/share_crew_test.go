package sandbox_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/sandbox"
	"github.com/SnowingFox/ton618/server/internal/sandbox/providers/fake"
)

// meteredDriver says how much memory each sandbox uses, and since when.
type meteredDriver struct {
	*fake.Driver
	pct map[string]float64 // by provider ref; nothing = no number yet
	age time.Duration
}

func (d *meteredDriver) Capabilities() sandbox.Capabilities {
	c := d.Driver.Capabilities()
	c.Metrics = true
	return c
}

func (d *meteredDriver) Metrics(_ context.Context, _ sandbox.CallMeta, ref string, _, to time.Time) ([]sandbox.Metric, error) {
	pct, ok := d.pct[ref]
	if !ok {
		return nil, nil
	}
	return []sandbox.Metric{{At: to.Add(-d.age - time.Minute), MemUsed: 1, MemTotal: 100}, {At: to.Add(-d.age), MemUsed: int64(pct), MemTotal: 100}}, nil
}

// shareEnv is a captain with crew threads, each with its own running sandbox, on a service that measures memory.
type shareEnv struct {
	*env
	t      *testing.T
	drv    *meteredDriver
	crew   []protocol.Thread
	boxes  []db.CloudSandboxRow
	person string
	cap    protocol.Thread
}

func newShareEnv(t *testing.T, n int, pct ...float64) *shareEnv {
	t.Helper()
	f := &shareEnv{env: newEnv(t, func(c *sandbox.Config) { longLived(c); c.ShareCrew = true }, "a"), t: t}
	ctx := context.Background()
	for _, d := range f.drivers {
		f.drv = &meteredDriver{Driver: d, pct: map[string]float64{}}
	}
	f.svc = sandbox.New(sandbox.Options{Store: f.store, Config: f.cfg, Scope: f.svc.Scope(), Tokens: &agentTokens{}, Nodes: allConnected{}, ServerWSURL: "ws://test/ws/nodes",
		Factories: map[sandbox.ProviderID]sandbox.DriverFactory{sandbox.ProviderFake: func(r db.CloudServiceRow) (sandbox.Driver, error) {
			if f.drivers[r.ID] == nil {
				return nil, errors.New("another test")
			}
			return f.drv, nil
		}}})
	if err := f.svc.LoadServices(ctx); err != nil {
		t.Fatal(err)
	}
	f.person = f.addPerson()
	f.cap = f.addThread(protocol.Thread{Title: "captain", IsCaptain: true})
	for i := range n {
		th := f.newCrew()
		st, err := f.svc.Ensure(ctx, sandbox.StartRequest{WorkspaceID: f.ws, ThreadID: th.ID, OwnerUserID: f.person})
		if err != nil {
			t.Fatal(err)
		}
		f.sql(`UPDATE cloud_sandboxes SET settings_version = 1 WHERE id = $1`, st.Row.ID)
		if i < len(pct) {
			f.drv.pct[st.Row.ProviderRef] = pct[i]
		}
		f.crew, f.boxes = append(f.crew, th), append(f.boxes, st.Row)
	}
	return f
}

type allConnected struct{}

func (allConnected) Connected(string) bool { return true }
func (allConnected) Disconnect(string)     {}
func (allConnected) Drop(string, string)   {}

func (f *shareEnv) addThread(in protocol.Thread) protocol.Thread {
	f.t.Helper()
	in.WorkspaceID, in.Harness, in.CreatedByUserID = f.ws, protocol.HarnessClaudeCode, f.person
	th, err := f.store.CreateThread(context.Background(), in)
	if err != nil {
		f.t.Fatal(err)
	}
	return th
}

func (f *shareEnv) newCrew() protocol.Thread {
	f.t.Helper()
	return f.addThread(protocol.Thread{Title: "crew", CaptainID: f.cap.ID})
}

// why shares and returns the sandbox, or why not.
func (f *shareEnv) why(crew protocol.Thread, with string) (string, string) {
	f.t.Helper()
	r, err := f.svc.ShareWithCrew(context.Background(), crew, with)
	var not *sandbox.NotSharedError
	if err != nil && !errors.As(err, &not) {
		f.t.Fatal(err)
	}
	if not != nil {
		return "", not.Why
	}
	return r.ID, ""
}

func TestACrewSharesTheSandboxWithTheMostFreeMemory(t *testing.T) {
	f := newShareEnv(t, 3, 50, 20, 40)
	if id, why := f.why(f.newCrew(), ""); id != f.boxes[1].ID {
		t.Fatalf("shares %q (%s), want the one at 20%%", id, why)
	}
	if id, why := f.why(f.newCrew(), f.crew[0].ID); id != f.boxes[0].ID {
		t.Fatalf("shares %q (%s), want that of the named crew", id, why)
	}
}

func TestWhyACrewGetsItsOwnSandbox(t *testing.T) {
	ctx := context.Background()
	for name, tc := range map[string]struct {
		pct  []float64
		set  func(f *shareEnv)
		want string
	}{
		"nobody has one":       {nil, func(f *shareEnv) { f.sql(`UPDATE cloud_sandboxes SET state = 'paused' WHERE id = $1`, f.boxes[0].ID) }, "no other crew"},
		"never share":          {[]float64{10}, func(f *shareEnv) { f.limit(1) }, "of its own"},
		"no number yet":        {nil, func(*shareEnv) {}, "nothing says yet"},
		"an old number":        {[]float64{10}, func(f *shareEnv) { f.drv.age = 6 * time.Minute }, "nothing says yet"},
		"more than 60 percent": {[]float64{61}, func(*shareEnv) {}, "61% of its memory"},
		"created before": {[]float64{10}, func(f *shareEnv) {
			f.sql(`UPDATE cloud_sandboxes SET settings_version = 0 WHERE id = $1`, f.boxes[0].ID)
		}, "created before"},
		"open to other people":         {[]float64{10}, func(f *shareEnv) { f.sql(`UPDATE threads SET editor_user_ids = '{x}' WHERE id = $1`, f.crew[0].ID) }, "other people"},
		"the captain's own is no crew": {[]float64{10}, func(f *shareEnv) { f.sql(`UPDATE threads SET captain_id = NULL WHERE id = $1`, f.crew[0].ID) }, "no other crew"},
	} {
		t.Run(name, func(t *testing.T) {
			f := newShareEnv(t, 1, tc.pct...)
			tc.set(f)
			crew := f.newCrew()
			if id, why := f.why(crew, ""); id != "" || !strings.Contains(why, tc.want) {
				t.Fatalf("shares %q, because %q, want %q", id, why, tc.want)
			}
			if _, err := f.store.GetLiveThreadSandbox(ctx, crew.ID); !errors.Is(err, db.ErrNotFound) {
				t.Fatalf("it has a sandbox: %v", err)
			}
		})
	}
	f := newShareEnv(t, 1, 60)
	if id, why := f.why(f.newCrew(), ""); id == "" {
		t.Fatalf("at exactly 60%%: %s", why)
	}
}

// Joining is off until the server's operator switches it on, whatever a workspace has set.
func TestNobodySharesASandboxUntilTheOperatorSwitchesItOn(t *testing.T) {
	ctx := context.Background()
	f := newShareEnv(t, 1, 10)
	f.limit(5)
	t.Cleanup(func() { _ = f.store.SetWorkspaceCrewPerSandbox(ctx, f.ws, 0) })
	off := f.cfg
	off.ShareCrew = false
	svc := sandbox.New(sandbox.Options{Store: f.store, Config: off, Scope: f.svc.Scope(), Tokens: &agentTokens{}, Nodes: allConnected{}, ServerWSURL: "ws://test/ws/nodes",
		Factories: map[sandbox.ProviderID]sandbox.DriverFactory{sandbox.ProviderFake: func(db.CloudServiceRow) (sandbox.Driver, error) { return f.drv, nil }}})
	if err := svc.LoadServices(ctx); err != nil {
		t.Fatal(err)
	}
	crew := f.newCrew()
	var not *sandbox.NotSharedError
	if r, err := svc.ShareWithCrew(ctx, crew, f.crew[0].ID); !errors.As(err, &not) || !strings.Contains(not.Why, "not switched on") {
		t.Errorf("shares %q, %v", r.ID, err)
	}
	if works, err := f.store.ThreadWorksInSandbox(ctx, f.boxes[0].ID, crew.ID); err != nil || works {
		t.Errorf("it joined: %v, %v", works, err)
	}
	if err := svc.SetCrewPerSandbox(ctx, f.ws, 2); !errors.Is(err, sandbox.ErrSharingOff) {
		t.Errorf("the setting: %v", err)
	}
	if c := svc.ConfigView(ctx, f.ws); c.MaxCrewPerSandbox != 0 || c.CrewPerSandbox != 0 {
		t.Errorf("the page still shows the setting: %+v", c)
	}
	if c := f.svc.ConfigView(ctx, f.ws); c.MaxCrewPerSandbox != sandbox.MaxCrewPerSandbox || c.CrewPerSandbox != 5 {
		t.Errorf("switched on, the page shows %+v", c)
	}
	for raw, want := range map[string]bool{"": false, "off": false, "on": true, "ON": true} {
		if c, err := sandbox.LoadConfig(func(k string) string { return map[string]string{"TON618_CLOUD_SHARE_CREW": raw}[k] }); err != nil || c.ShareCrew != want {
			t.Errorf("TON618_CLOUD_SHARE_CREW=%q: %v, %v", raw, c.ShareCrew, err)
		}
	}
	if _, err := sandbox.LoadConfig(func(k string) string { return map[string]string{"TON618_CLOUD_SHARE_CREW": "yes"}[k] }); err == nil {
		t.Error("a word that means nothing is accepted")
	}
}

func (f *shareEnv) limit(n int) {
	f.t.Helper()
	if err := f.svc.SetCrewPerSandbox(context.Background(), f.ws, n); err != nil {
		f.t.Fatal(err)
	}
}

func TestHowManyCrewShareASandbox(t *testing.T) {
	ctx := context.Background()
	f := newShareEnv(t, 1, 10)
	t.Cleanup(func() { _ = f.svc.SetCrewPerSandbox(ctx, f.ws, 0) })
	share := func(want bool) {
		t.Helper()
		if id, why := f.why(f.newCrew(), ""); (id != "") != want {
			t.Fatalf("shares %q (%s), want %v", id, why, want)
		}
	}
	if n, set, err := f.svc.CrewPerSandbox(ctx, f.ws); n != 3 || set || err != nil {
		t.Fatalf("nobody has set it: %d %v %v", n, set, err)
	}
	share(true)
	share(true)
	share(false) // three work there
	f.limit(5)
	share(true)
	share(true)
	share(false)
	f.limit(1) // those who share go on
	if ok, err := f.store.CloudDiskFits(ctx, f.boxes[0].ID, f.crew[0].ID); err != nil || !ok {
		t.Fatalf("a lower limit throws somebody out: %v, %v", ok, err)
	}
	for _, n := range []int{-1, 6} {
		if err := f.svc.SetCrewPerSandbox(ctx, f.ws, n); !errors.Is(err, sandbox.ErrCrewPerSandbox) {
			t.Fatalf("%d: %v", n, err)
		}
	}
}
