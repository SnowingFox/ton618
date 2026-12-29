package sandbox_test

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/sandbox"
	"github.com/SnowingFox/ton618/server/internal/sandbox/providers/fake"
)

// frontDriver answers what runs in front of the sandbox's terminals.
type frontDriver struct {
	*fake.Driver
	stats *atomic.Value // "" = the question fails
	asked *atomic.Int32
	after *atomic.Bool // set: the database is away right after the next answer
	away  *atomic.Int32
}

func (d frontDriver) Capabilities() sandbox.Capabilities {
	c := d.Driver.Capabilities()
	c.Isolation = sandbox.IsolationContainer
	return c
}

// StartPTY makes the provider one that runs the shells itself.
func (frontDriver) StartPTY(context.Context, sandbox.CallMeta, sandbox.Conn, sandbox.PTYSpec) (sandbox.PTYSession, error) {
	return nil, sandbox.ErrNoPTY
}

func (frontDriver) ConnectPTY(context.Context, sandbox.CallMeta, sandbox.Conn, uint32, string) (sandbox.PTYSession, error) {
	return nil, sandbox.ErrNoPTY
}

func (d frontDriver) Exec(ctx context.Context, m sandbox.CallMeta, c sandbox.Conn, spec sandbox.ExecSpec) (sandbox.ExecResult, error) {
	if spec.User != "root" {
		return d.Driver.Exec(ctx, m, c, spec)
	}
	d.asked.Add(1)
	if d.after != nil && d.after.CompareAndSwap(true, false) {
		d.away.Store(1)
	}
	if out := d.stats.Load().(string); out != "" {
		return sandbox.ExecResult{Stdout: out}, nil
	}
	return sandbox.ExecResult{}, errors.New("no answer")
}

const (
	shellWaits = "40 (zsh) S 1 40 40 34816 40 0\nend\n"
	buildRuns  = "40 (zsh) S 1 40 40 34816 77 0\n77 (make) S 40 77 40 34816 77 0\nend\n"
)

// screens is one running sandbox with a clock that the test moves.
type screens struct {
	*env
	row   db.CloudSandboxRow
	start time.Time
	off   atomic.Int64
	stats atomic.Value
	asked atomic.Int32
	make  func() *sandbox.Service
	news  chan sandbox.ScreenNews
	// away: the next that many times that somebody stores what a screen saw, the database is away.
	away          atomic.Int32
	awayAfterLook atomic.Bool
}

// awayStore is a database that is away for a moment.
type awayStore struct {
	sandbox.Store
	away *atomic.Int32
}

func (s awayStore) SeeCloudScreens(ctx context.Context, id string, input, active time.Time) (time.Time, time.Time, error) {
	if s.away.Add(-1) >= 0 {
		return time.Time{}, time.Time{}, errors.New("the database is away")
	}
	return s.Store.SeeCloudScreens(ctx, id, input, active)
}

func newScreens(t *testing.T, memory bool) *screens {
	t.Helper()
	b := &screens{env: newEnv(t, func(c *sandbox.Config) {
		*c = func() sandbox.Config { d, _ := sandbox.LoadConfig(func(string) string { return "" }); return d }()
		c.Provider, c.IdleAction, c.ScreenEvery, c.SaveRetryGap = "e2b", sandbox.IdlePause, 20*time.Millisecond, 10*time.Millisecond
	}, "a"), start: time.Now().UTC().Truncate(time.Second), news: make(chan sandbox.ScreenNews, 100)}
	b.stats.Store(shellWaits)
	clock := func() time.Time { return b.start.Add(time.Duration(b.off.Load())) }
	d := fake.New(fake.Options{Record: true, Clock: clock, TickEvery: time.Hour, MemoryPause: memory, PTY: true})
	t.Cleanup(d.Close)
	b.make = func() *sandbox.Service {
		svc := sandbox.New(sandbox.Options{Store: awayStore{b.store, &b.away}, Config: b.cfg, Clock: clock, Scope: b.svc.Scope(), Billing: b.bill, Tokens: tokens{},
			Nodes: &nodes{up: map[string]bool{"*": true}}, ServerWSURL: "ws://test/ws/nodes",
			Factories: map[sandbox.ProviderID]sandbox.DriverFactory{sandbox.ProviderFake: func(row db.CloudServiceRow) (sandbox.Driver, error) {
				if _, ours := b.drivers[row.ID]; !ours {
					return nil, errors.New("not a test service")
				}
				return frontDriver{d, &b.stats, &b.asked, &b.awayAfterLook, &b.away}, nil
			}}})
		if err := svc.LoadServices(context.Background()); err != nil {
			t.Fatal(err)
		}
		svc.SetWorkSaver(proven)
		return svc
	}
	b.svc = b.make()
	st, err := b.ensure()
	if err != nil {
		t.Fatal(err)
	}
	b.svc.Hold(context.Background(), st, "trn_1", "trn_1")(context.Background())
	b.row = b.get(st.Row.ID)
	// The events have the time of the computer. This turn is over before the test begins.
	b.sql(`UPDATE cloud_sandbox_events SET at = at - interval '1 day' WHERE sandbox_id = $1`, b.row.ID)
	return b
}

func (b *screens) at(d time.Duration) { b.off.Store(int64(d)) }

func (b *screens) open(svc *sandbox.Service, o sandbox.ScreenOptions) (*sandbox.Screen, context.CancelFunc) {
	ctx, cancel := context.WithCancel(context.Background())
	b.t.Cleanup(cancel)
	if o.Tell == nil {
		o.Tell = func(n sandbox.ScreenNews) { b.news <- n }
	}
	return svc.OpenScreen(ctx, b.row.ID, o), cancel
}

func (b *screens) hears(when string, want sandbox.ScreenNews) {
	b.t.Helper()
	select {
	case got := <-b.news:
		if got != want {
			b.t.Fatalf("%s: people hear %+v, want %+v", when, got, want)
		}
	case <-time.After(5 * time.Second):
		b.t.Fatalf("%s: people hear nothing, want %+v", when, want)
	}
}

// ends waits until the sandbox has this end, and checks that it still runs just before it.
func (b *screens) ends(when string, want time.Duration) {
	b.t.Helper()
	var got time.Duration
	for end := time.Now().Add(5 * time.Second); time.Now().Before(end); time.Sleep(10 * time.Millisecond) {
		if r := b.get(b.row.ID); r.ExpiresAt != nil {
			if got = r.ExpiresAt.Sub(b.start); got == want {
				return
			}
		}
	}
	b.t.Fatalf("%s: it runs until %s, want %s", when, got, want)
}

func (b *screens) sleeps(when string, yes bool) {
	b.t.Helper()
	b.svc.Reconcile(context.Background())
	if r := b.get(b.row.ID); (r.State == protocol.CloudSandboxPaused) != yes {
		b.t.Fatalf("%s: it is %s", when, r.State)
	}
}

// walk moves the clock in steps, as time does: the sandbox has to stay awake at each.
func (b *screens) walk(from, to time.Duration, each func(at time.Duration)) {
	b.t.Helper()
	for at := from; at <= to; at += 2 * time.Minute {
		b.at(at)
		if each != nil {
			each(at)
		}
		end := time.Now().Add(5 * time.Second)
		for !b.get(b.row.ID).ExpiresAt.After(b.start.Add(at + 2*time.Minute - time.Second)) {
			if time.Now().After(end) {
				b.t.Fatalf("after %s it runs only until %s", at, b.get(b.row.ID).ExpiresAt.Sub(b.start))
			}
			time.Sleep(5 * time.Millisecond)
		}
	}
	b.sleeps("in use", false)
}

func TestAnOpenTerminalLetsGoAfterHalfAnHour(t *testing.T) {
	b := newScreens(t, false)
	s, _ := b.open(b.svc, sandbox.ScreenOptions{Asked: true})
	b.walk(0, 26*time.Minute, nil)
	b.at(28 * time.Minute)
	b.hears("two minutes before", sandbox.ScreenNews{SleepsIn: 2 * time.Minute, Ends: true})
	b.ends("two minutes before", 30*time.Minute)

	b.at(29 * time.Minute)
	s.Input()
	b.hears("a key", sandbox.ScreenNews{})
	b.ends("a key", 34*time.Minute)
	b.walk(30*time.Minute, 56*time.Minute, nil)
	b.at(57 * time.Minute)
	b.hears("two minutes before the next end", sandbox.ScreenNews{SleepsIn: 2 * time.Minute, Ends: true})
	b.at(59*time.Minute + time.Second)
	b.sleeps("after half an hour", true)
	b.hears("asleep", sandbox.ScreenNews{Asleep: true})
	if r := b.get(b.row.ID); r.SaveOutcome != db.CloudSaveSaved || r.EndReason != "" {
		t.Errorf("save %q, end %q: it has to sleep with its work saved", r.SaveOutcome, r.EndReason)
	}
}

// A page that connects by itself, after a reload or a break, keeps nothing awake.
func TestAConnectionThatNobodyAskedForIsNoUse(t *testing.T) {
	b := newScreens(t, true)
	before := *b.get(b.row.ID).ExpiresAt
	b.open(b.svc, sandbox.ScreenOptions{})
	b.at(3 * time.Minute)
	b.hears("shortly before the normal end", sandbox.ScreenNews{SleepsIn: before.Sub(b.start.Add(3 * time.Minute))})
	b.at(5*time.Minute + 2*time.Second)
	b.sleeps("after five minutes", true)
	b.hears("asleep", sandbox.ScreenNews{Asleep: true})
}

func TestOutputAndProgramsKeepATerminalForFourHours(t *testing.T) {
	for name, tc := range map[string]struct {
		stats  string
		output bool
	}{
		"output":               {shellWaits, true},
		"a program in front":   {buildRuns, false},
		"nobody knows":         {"", false},
		"no terminal in /proc": {"1 (init) S 0 1 1 0 -1 0\nend\n", false},
	} {
		t.Run(name, func(t *testing.T) {
			b := newScreens(t, false)
			b.stats.Store(tc.stats)
			s, _ := b.open(b.svc, sandbox.ScreenOptions{Asked: true, Tell: func(n sandbox.ScreenNews) {
				if n.SleepsIn > 0 || n.Asleep {
					b.news <- n
				}
			}})
			b.walk(0, 3*time.Hour+56*time.Minute, func(at time.Duration) {
				if tc.output && at >= 2*time.Minute {
					s.Output(10)
				}
			})
			b.at(3*time.Hour + 58*time.Minute)
			if tc.output {
				s.Output(10)
			}
			b.hears("two minutes before", sandbox.ScreenNews{SleepsIn: 2 * time.Minute, Ends: true})
			b.at(4*time.Hour + time.Second)
			s.Output(10)
			b.sleeps("four hours after the last input", true)
			if n := b.asked.Load(); n > 12 {
				t.Errorf("the sandbox was asked %d times what runs", n)
			}
		})
	}
}

// A program runs, and the database is away in the moment when that is to be stored. The next look asks again: the terminal must not
// let go while the program works (TON-626).
func TestAProgramKeepsATerminalWhenTheDatabaseWasAway(t *testing.T) {
	b := newScreens(t, false)
	b.stats.Store(buildRuns)
	b.open(b.svc, sandbox.ScreenOptions{Asked: true, Tell: func(sandbox.ScreenNews) {}})
	b.walk(0, 26*time.Minute, nil)
	b.awayAfterLook.Store(true)
	b.walk(28*time.Minute, 40*time.Minute, nil)
}

// Nobody looked in the last two minutes before the end, for example because the computer stood still. The program is asked about then too,
// and a terminal in which nothing runs lets go.
func TestAMissedLookDoesNotEndAProgram(t *testing.T) {
	for name, tc := range map[string]struct {
		stats string
		want  time.Duration
	}{"a program": {buildRuns, 36 * time.Minute}, "only the shell": {shellWaits, 30 * time.Minute}} {
		t.Run(name, func(t *testing.T) {
			b := newScreens(t, false)
			b.stats.Store(tc.stats)
			b.open(b.svc, sandbox.ScreenOptions{Asked: true, Tell: func(sandbox.ScreenNews) {}})
			b.walk(0, 26*time.Minute, nil)
			b.at(27 * time.Minute)
			b.ends("before the last two minutes", 30*time.Minute)
			b.at(31 * time.Minute)
			for end := time.Now().Add(5 * time.Second); b.asked.Load() == 0; time.Sleep(5 * time.Millisecond) {
				if time.Now().After(end) {
					t.Fatal("nobody asked what runs")
				}
			}
			b.ends("after a missed look", tc.want)
			if tc.want < 31*time.Minute {
				b.sleeps("only the shell", true)
			}
		})
	}
}

func TestTwelveHoursAreTheEndOfATerminalAlone(t *testing.T) {
	b := newScreens(t, false)
	s, _ := b.open(b.svc, sandbox.ScreenOptions{Asked: true})
	b.walk(0, 11*time.Hour+56*time.Minute, func(time.Duration) { s.Input() })
	b.at(11*time.Hour + 58*time.Minute)
	s.Input()
	b.hears("two minutes before", sandbox.ScreenNews{SleepsIn: 2 * time.Minute, Final: true, Ends: true})
	b.at(11*time.Hour + 59*time.Minute)
	s.Input()
	b.ends("a key changes nothing", 12*time.Hour)
	b.at(12*time.Hour + time.Second)
	b.sleeps("after 12 hours", true)
}

func TestATurnStartsTheTwelveHoursAnew(t *testing.T) {
	b := newScreens(t, false)
	s, _ := b.open(b.svc, sandbox.ScreenOptions{Asked: true})
	b.walk(0, 5*time.Hour, func(time.Duration) { s.Input() })
	b.sql(`INSERT INTO cloud_sandbox_events (sandbox_id, workspace_id, type, at) VALUES ($1, $2, 'turn_ended', $3)`, b.row.ID, b.ws, b.start.Add(5*time.Hour))
	b.walk(5*time.Hour, 16*time.Hour+56*time.Minute, func(time.Duration) { s.Input() })
	b.at(16*time.Hour + 58*time.Minute)
	s.Input()
	b.hears("12 hours after the turn", sandbox.ScreenNews{SleepsIn: 2 * time.Minute, Final: true, Ends: true})
}

// Whoever types in one tab keeps the sandbox for all, also over another server.
func TestTheInputOfOneScreenCountsForAll(t *testing.T) {
	b := newScreens(t, false)
	other := b.make()
	mine, _ := b.open(b.svc, sandbox.ScreenOptions{Asked: true, Tell: func(sandbox.ScreenNews) {}})
	b.shared(0) // before the clock moves
	b.open(other, sandbox.ScreenOptions{Desktop: true})
	b.walk(0, 50*time.Minute, func(at time.Duration) {
		if at == 24*time.Minute {
			mine.Input()
			b.shared(at) // the other server can know it only from here on
		}
	})
	b.at(52 * time.Minute)
	b.hears("the one that nobody touched", sandbox.ScreenNews{SleepsIn: 2 * time.Minute, Ends: true})
	b.ends("28 minutes after the key", 54*time.Minute)
}

// shared waits until the last input is in the database.
func (b *screens) shared(want time.Duration) {
	b.t.Helper()
	for end := time.Now().Add(5 * time.Second); time.Now().Before(end); time.Sleep(5 * time.Millisecond) {
		if at, _, err := b.store.SeeCloudScreens(context.Background(), b.row.ID, time.Time{}, time.Time{}); err == nil && at.Equal(b.start.Add(want)) {
			return
		}
	}
	b.t.Fatal("the input is not shared")
}

// What is typed after the time is over is new work: a save that runs doesn't end it. The terminal may not have looked since.
func TestAKeyDuringTheSaveKeepsTheSandbox(t *testing.T) {
	for name, every := range map[string]time.Duration{"it has let go": 20 * time.Millisecond, "it has not looked yet": time.Hour} {
		t.Run(name, func(t *testing.T) { keyDuringTheSave(t, every) })
	}
}

func keyDuringTheSave(t *testing.T, every time.Duration) {
	b := newScreens(t, false)
	b.at(28 * time.Minute)
	b.sql(`INSERT INTO cloud_screens (sandbox_id, input_at) VALUES ($1, $2)`, b.row.ID, b.start)
	b.cfg.ScreenEvery = every // an hour: only its other limit, 30 real seconds, makes it look again
	b.svc = b.make()
	s, _ := b.open(b.svc, sandbox.ScreenOptions{})
	b.hears("two minutes before", sandbox.ScreenNews{SleepsIn: 2 * time.Minute, Ends: true})
	b.at(31 * time.Minute)
	time.Sleep(200 * time.Millisecond) // some looks
	// Another server writes its own input just now, so a look has to wait. The key must count without one.
	ctx := context.Background()
	other, err := b.store.Pool().Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = other.Rollback(ctx) }()
	if _, err := other.Exec(ctx, `SELECT 1 FROM cloud_screens WHERE sandbox_id = $1 FOR UPDATE`, b.row.ID); err != nil {
		t.Fatal(err)
	}
	var once sync.Once
	b.svc.SetWorkSaver(saverFunc(func() (sandbox.SavedWork, error) {
		once.Do(func() {
			uses := b.get(b.row.ID).UseCount
			if !s.Input() {
				t.Error("the key must not go to the sandbox, although it runs on")
			}
			if b.get(b.row.ID).UseCount <= uses {
				t.Error("the key goes to the sandbox and is no use of it yet")
			}
		})
		return proven.saved, nil
	}))
	b.sleeps("somebody types during the save", false)
	_ = other.Rollback(ctx)
	b.hears("a key", sandbox.ScreenNews{})
	b.ends("a key", 36*time.Minute)
}

// Where the pause was first, or the time is over for good, a key goes nowhere, and whoever typed it is told.
func TestAKeyThatIsTooLateGoesNowhere(t *testing.T) {
	b := newScreens(t, false)
	s, _ := b.open(b.svc, sandbox.ScreenOptions{Asked: true})
	b.walk(0, 26*time.Minute, nil)
	if !s.Input() {
		t.Fatal("a key in use is refused")
	}
	b.at(60 * time.Minute)
	b.sleeps("nobody used it", true)
	if s.Input() {
		t.Error("a key goes to a sandbox that sleeps")
	}

	b = newScreens(t, false)
	s, _ = b.open(b.svc, sandbox.ScreenOptions{Asked: true})
	b.walk(0, 11*time.Hour+58*time.Minute, func(time.Duration) { s.Input() })
	b.at(12*time.Hour + time.Second)
	time.Sleep(100 * time.Millisecond)
	if s.Input() {
		t.Error("a key goes to a sandbox whose 12 hours are over")
	}
}

// A connection that nobody clicked for wakes nothing, also when only the provider knows that the sandbox sleeps.
func TestAttachWakesNothing(t *testing.T) {
	ctx := sandbox.AttachOnly(context.Background())
	for name, call := range map[string]func(svc *sandbox.Service, r db.CloudSandboxRow) error{
		"a terminal": func(svc *sandbox.Service, r db.CloudSandboxRow) error {
			_, err := svc.StartPTY(ctx, r, sandbox.PTYSpec{})
			return err
		},
		"a terminal again": func(svc *sandbox.Service, r db.CloudSandboxRow) error {
			_, err := svc.ConnectPTY(ctx, r, 7, "")
			return err
		},
		"a desktop": func(svc *sandbox.Service, r db.CloudSandboxRow) error {
			_, err := svc.EnsureDesktop(ctx, r.ID, 0, 0)
			return err
		},
		"what a desktop shows": func(svc *sandbox.Service, r db.CloudSandboxRow) error {
			_, err := svc.DesktopPortTarget(ctx, r.ID, "", 0)
			return err
		},
		"a desktop's new size": func(svc *sandbox.Service, r db.CloudSandboxRow) error {
			_, err := svc.ResizeDesktop(context.Background(), r.ID, 800, 600)
			return err
		},
	} {
		for _, asleep := range []bool{true, false} {
			t.Run(fmt.Sprintf("%s, asleep %v", name, asleep), func(t *testing.T) {
				e := newEnv(t, longLived, "a")
				st, err := e.ensure()
				if err != nil {
					t.Fatal(err)
				}
				r := e.use(st)
				e.sql(`UPDATE cloud_sandboxes SET access_token = '', expires_at = NOW() + INTERVAL '4 minutes', run_seconds = 0, metered_at = NOW() WHERE id = $1`, r.ID)
				d := fake.New(fake.Options{Record: true, PTY: true, Desktop: true, Ports: true})
				svc := e.with(d, r)
				want := sandbox.ProviderRunning
				if asleep {
					d.Expire(r.ProviderRef)
					time.Sleep(300 * time.Millisecond)
					want = sandbox.ProviderPaused
				}
				before := e.get(r.ID)
				err = call(svc, before)
				if after := e.get(r.ID); d.State(r.ProviderRef) != want || !after.ExpiresAt.Equal(*before.ExpiresAt) || after.RunSeconds != before.RunSeconds {
					t.Errorf("the provider says %s, it runs until %s (before %s), paid %d s", d.State(r.ProviderRef), after.ExpiresAt, before.ExpiresAt, after.RunSeconds)
				}
				if errors.Is(err, sandbox.ErrAsleep) != asleep {
					t.Errorf("the answer is %v", err)
				}
			})
		}
	}
}

func TestATurnKeepsItWhateverTheTerminalDoes(t *testing.T) {
	b := newScreens(t, false)
	st, err := b.ensure()
	if err != nil {
		t.Fatal(err)
	}
	release := b.svc.Hold(context.Background(), st, "trn_2", "trn_2")
	b.open(b.svc, sandbox.ScreenOptions{Asked: true})
	b.at(13 * time.Hour)
	time.Sleep(100 * time.Millisecond)
	b.sleeps("during a turn", false)
	select {
	case n := <-b.news:
		t.Fatalf("during a turn people hear %+v", n)
	default:
	}
	release(context.Background())
	b.ends("the normal rule after the turn", 13*time.Hour+5*time.Minute)
}

// A desktop always draws something: its clock and a cursor that blinks are no output.
func TestADesktopThatOnlyBlinksIsIdle(t *testing.T) {
	for name, tc := range map[string]struct {
		perMinute int
		sleeps    bool
	}{"it blinks": {20 << 10, true}, "something moves": {200 << 10, false}} {
		t.Run(name, func(t *testing.T) {
			b := newScreens(t, false)
			s, _ := b.open(b.svc, sandbox.ScreenOptions{Desktop: true, Asked: true})
			draw := func(at time.Duration) {
				if at > 0 {
					s.Output(tc.perMinute)
				}
			}
			b.walk(0, 26*time.Minute, draw)
			b.at(28 * time.Minute)
			draw(28 * time.Minute)
			if tc.sleeps {
				b.hears("two minutes before", sandbox.ScreenNews{SleepsIn: 2 * time.Minute, Ends: true})
			} else {
				b.walk(28*time.Minute, 40*time.Minute, draw)
			}
		})
	}
}
