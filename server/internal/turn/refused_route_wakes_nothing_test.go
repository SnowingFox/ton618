package turn_test

import (
	"context"
	"sync/atomic"
	"testing"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/harness"
	"github.com/SnowingFox/ton618/server/internal/machines"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/turn"
)

// routeAnswers is a route check with these answers in order, true = the model can be used. The last one stays.
type routeAnswers struct {
	t      *testing.T
	thread string
	usable []bool
	asked  atomic.Int32
}

func (a *routeAnswers) check(_ context.Context, in turn.RoutePreflightInput) *turn.RouteError {
	if in.ThreadID != a.thread || in.CausedBy != "u-alice" { // a check may refuse for the cause, so it hears it each time
		a.t.Errorf("asked about thread %q, caused by %q", in.ThreadID, in.CausedBy)
	}
	n := int(a.asked.Add(1))
	if a.usable[min(n, len(a.usable))-1] {
		return nil
	}
	return turn.OfficialUnavailable("")
}

// wakeCounter is a machine that counts how often a turn wakes it.
type wakeCounter struct{ woken atomic.Int32 }

func (g *wakeCounter) EnsureReady(context.Context, string, string, string, machines.ProgressFunc) (machines.TurnLease, error) {
	g.woken.Add(1)
	return nil, machines.ErrNotMachine
}
func (g *wakeCounter) IsAsleep(context.Context, string) bool { return true }

// keyless is a route with neither an address nor a key: the coordinator refuses it without asking anybody.
var keyless = turn.RouteInfo{RouteKind: protocol.RouteKindBYOK, Meta: harness.RouteMeta{RouteID: "byok-test", RouteLabel: "Test"}}

var refusedRoutes = map[string]struct {
	route  turn.RouteInfo
	usable []bool
	code   string // "" = the turn runs
	asked  int32
	wakes  int
}{
	"refused before":                {cloudBYOK, []bool{false}, turn.ErrorCodeOfficialUnavailable, 1, 0},
	"no key":                        {keyless, []bool{true}, turn.ErrorCodeMissingAPIKey, 1, 0},
	"refused while it was starting": {cloudBYOK, []bool{true, false}, turn.ErrorCodeOfficialUnavailable, 2, 1},
	"usable":                        {cloudBYOK, []bool{true}, "", 2, 1},
}

// A turn whose model can't be used ends before it starts a sandbox, which costs time and money (TON-513). It is asked
// again afterwards: the answer can change while the sandbox starts.
func TestARefusedRouteStartsNoSandbox(t *testing.T) {
	ctx := context.Background()
	for name, tc := range refusedRoutes {
		t.Run(name, func(t *testing.T) {
			e := newCloudTurnEnvRoute(t, "", func(p *protocol.Project) { p.Name, p.Cwd = "scratch", "" }, &tc.route)
			answers := &routeAnswers{t: t, thread: "th-cloud", usable: tc.usable}
			e.coord.SetRouteAvailability(answers.check)
			rec, err := e.coord.StartTurn(ctx, "th-cloud", turn.StartTurnInput{Message: "go", CausedBy: "u-alice"})
			if err != nil {
				t.Fatal(err)
			}
			if err := e.coord.WaitThreadIdle(ctx, "th-cloud"); err != nil {
				t.Fatal(err)
			}
			if got := e.f.store.turns[rec.ID]; got.ErrorCode != tc.code || (len(*e.reqs) == 1) != (tc.code == "") {
				t.Errorf("turn = %s %q %q, the harness ran %d times, want %q", got.Status, got.ErrorCode, got.ErrorMessage, len(*e.reqs), tc.code)
			}
			if rows, _, err := e.pg.ListCloudSandboxes(ctx, db.CloudSandboxFilter{ThreadID: "th-cloud", Limit: 5}); err != nil || len(rows) != tc.wakes {
				t.Errorf("%d sandboxes, %v, want %d", len(rows), err, tc.wakes)
			}
			if n := answers.asked.Load(); n != tc.asked {
				t.Errorf("asked %d times, want %d", n, tc.asked)
			}
		})
	}
}

// The same for a cloud machine that sleeps.
func TestARefusedRouteWakesNoMachine(t *testing.T) {
	ctx := context.Background()
	for name, tc := range refusedRoutes {
		t.Run(name, func(t *testing.T) {
			f := newMachineTurnFixture(t, "", protocol.Thread{ID: "th", Title: "x"})
			f.coord.SetUserRouteResolver(func(context.Context, string, string, string, string) turn.RouteInfo { return tc.route })
			answers, machine := &routeAnswers{t: t, thread: "th", usable: tc.usable}, &wakeCounter{}
			f.coord.SetRouteAvailability(answers.check)
			f.coord.SetMachineGate(machine)
			f.coord.SetTurnTokenIssuer(&senderIssuer{})
			rec, err := f.coord.StartTurn(ctx, "th", turn.StartTurnInput{Message: "go", CausedBy: "u-alice"})
			if err != nil {
				t.Fatal(err)
			}
			if err := f.coord.WaitThreadIdle(ctx, "th"); err != nil {
				t.Fatal(err)
			}
			if got := f.store.turns[rec.ID]; got.ErrorCode != tc.code || (len(f.reqs) == 1) != (tc.code == "") {
				t.Errorf("turn = %s %q %q, the harness ran %d times, want %q", got.Status, got.ErrorCode, got.ErrorMessage, len(f.reqs), tc.code)
			}
			if n := int(machine.woken.Load()); n != tc.wakes {
				t.Errorf("woken %d times, want %d", n, tc.wakes)
			}
			if n := answers.asked.Load(); n != tc.asked {
				t.Errorf("asked %d times, want %d", n, tc.asked)
			}
		})
	}
}
