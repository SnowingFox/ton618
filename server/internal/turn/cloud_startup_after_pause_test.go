package turn_test

import (
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/machines"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/sandbox"
	"github.com/SnowingFox/ton618/server/internal/sandbox/providers/fake"
	"github.com/SnowingFox/ton618/server/internal/target"
	"github.com/SnowingFox/ton618/server/internal/turn"
)

// deafAgent doesn't hear that a wake closed its connection, so it isn't back in time and is started again. It is there then.
type deafAgent struct {
	mu    sync.Mutex
	away  time.Time // since when; zero = connected
	drops int
}

func (a *deafAgent) Connected(string) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.away.IsZero()
}

func (a *deafAgent) Drop(string, string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.away, a.drops = time.Now(), a.drops+1
}

// Disconnect is what a start of the agent calls first. The new one connects a moment later.
func (a *deafAgent) Disconnect(string) {
	time.AfterFunc(200*time.Millisecond, func() {
		a.mu.Lock()
		defer a.mu.Unlock()
		a.away = time.Time{}
	})
}

// The project's startup entries run again after a wake only when the pause ended them. The agent is started again both times,
// which says nothing about them (TON-488, found by TH-2846).
func TestStartupEntriesRunAgainOnlyWhenThePauseEndedThem(t *testing.T) {
	for name, tc := range map[string]struct {
		memory bool
		starts int
		step   string
	}{
		"a pause with memory":    {memory: true, starts: 1, step: protocol.CheckoutStepSkipped},
		"a pause without memory": {memory: false, starts: 2},
	} {
		t.Run(name, func(t *testing.T) {
			agent := &deafAgent{}
			e := newCloudTurnEnvOn(t, bareRemote(t), nil, &cloudBYOK, fake.Options{MemoryPause: tc.memory}, agent)
			e.cs.env = &machines.EnvironmentSpec{Startup: []machines.StartupTask{{Name: "web", Command: ": the web server"}}}
			started := func() int {
				return e.f.mach.count(func(r target.ExecRequest) bool {
					return r.Shell && strings.Contains(r.Command, "setsid nohup bash -c ': the web server'")
				})
			}
			say := func() {
				t.Helper()
				if _, err := e.coord.StartTurn(t.Context(), "th-cloud", turn.StartTurnInput{Message: "go"}); err != nil {
					t.Fatal(err)
				}
				if err := e.coord.WaitThreadIdle(t.Context(), "th-cloud"); err != nil {
					t.Fatal(err)
				}
			}
			say()
			if n := started(); n != 1 {
				t.Fatalf("the first turn started it %d times", n)
			}
			live, err := e.pg.GetLiveThreadSandbox(t.Context(), "th-cloud")
			if err != nil {
				t.Fatal(err)
			}
			if _, err := e.svc.Pause(t.Context(), live.ID, sandbox.Actor{Kind: protocol.CloudActorUser}, "user"); err != nil {
				t.Fatal(err)
			}
			say()
			restarted, step := false, ""
			for _, s := range e.lastCheckout().Steps {
				restarted = restarted || s.ID == protocol.CheckoutStepAgentRestart
				if s.ID == protocol.CheckoutStepStartup {
					step = string(s.Status)
				}
			}
			if agent.drops != 1 || !restarted || len(*e.reqs) != 2 {
				t.Fatalf("%d drops, the agent started again: %v, %d turns", agent.drops, restarted, len(*e.reqs))
			}
			if n := started(); n != tc.starts || step != tc.step {
				t.Errorf("the program was started %d times, want %d; the step says %q, want %q", n, tc.starts, step, tc.step)
			}
		})
	}
}
