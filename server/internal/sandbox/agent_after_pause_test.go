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

// sleepingAgent is the agent of one sandbox as the server sees it. During a pause its connection stays, and nothing says that
// it is dead. After a wake the agent opens a new one.
type sleepingAgent struct {
	*fake.Driver
	mu         sync.Mutex
	connection int  // the number of the newest one
	up         bool // the server has it
	alive      bool // the agent has it too
}

func (a *sleepingAgent) Connected(string) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.up
}

func (a *sleepingAgent) Disconnect(id string) { a.Drop(id, "") }

func (a *sleepingAgent) Drop(string, string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.up, a.alive = false, false
}

func (a *sleepingAgent) connect() {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.connection, a.up, a.alive = a.connection+1, true, true
}

func (a *sleepingAgent) now() (connection int, alive bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.connection, a.alive
}

func (a *sleepingAgent) Pause(ctx context.Context, meta sandbox.CallMeta, ref string) (sandbox.PauseResult, sandbox.CallResult, error) {
	a.mu.Lock()
	a.alive = false
	a.mu.Unlock()
	return a.Driver.Pause(ctx, meta, ref)
}

func (a *sleepingAgent) Connect(ctx context.Context, meta sandbox.CallMeta, ref string, d time.Duration) (sandbox.Conn, sandbox.Info, sandbox.CallResult, error) {
	conn, info, res, err := a.Driver.Connect(ctx, meta, ref, d)
	if _, alive := a.now(); err == nil && !alive {
		time.AfterFunc(300*time.Millisecond, a.connect)
	}
	return conn, info, res, err
}

// A turn that wakes a sandbox shortly after its pause has to wait for the agent's new connection. The one from before the
// pause is still there, and every command on it would wait until the heartbeats give it up (TON-488).
func TestAWakeWaitsForTheAgentsNewConnection(t *testing.T) {
	for name, pause := range map[string]func(e *env, r db.CloudSandboxRow, a *sleepingAgent) error{
		"paused by the server": func(e *env, r db.CloudSandboxRow, _ *sleepingAgent) error {
			_, err := e.svc.Pause(context.Background(), r.ID, person, "user")
			return err
		},
		"paused by the provider": func(e *env, r db.CloudSandboxRow, a *sleepingAgent) error {
			_, _, err := a.Pause(context.Background(), sandbox.CallMeta{}, r.ProviderRef)
			e.svc.Reconcile(context.Background())
			return err
		},
	} {
		t.Run(name, func(t *testing.T) {
			e := newEnv(t, sevenDays, "a")
			var a *sleepingAgent
			for _, d := range e.drivers {
				a = &sleepingAgent{Driver: d}
			}
			a.connect()
			e.svc = sandbox.New(sandbox.Options{Store: e.store, Config: e.cfg, Scope: e.svc.Scope(), Billing: e.bill, Tokens: tokens{}, Nodes: a, ServerWSURL: "ws://test/ws/nodes",
				Factories: map[sandbox.ProviderID]sandbox.DriverFactory{sandbox.ProviderFake: func(r db.CloudServiceRow) (sandbox.Driver, error) {
					if e.drivers[r.ID] == nil {
						return nil, errors.New("another test")
					}
					return a, nil
				}}})
			if err := e.svc.LoadServices(t.Context()); err != nil {
				t.Fatal(err)
			}
			st, err := e.ensure()
			if err != nil {
				t.Fatal(err)
			}
			r := e.use(st)
			if err := pause(e, r, a); err != nil {
				t.Fatal(err)
			}
			if got := e.get(r.ID); got.State != protocol.CloudSandboxPaused {
				t.Fatalf("the sandbox is %s", got.State)
			}
			before, _ := a.now()
			if st, err = e.ensure(); err != nil || !st.Resumed {
				t.Fatalf("the next turn: %+v, %v", st, err)
			}
			if n, alive := a.now(); !alive || n != before+1 {
				t.Errorf("the turn starts on connection %d, which is alive: %v. Before the pause it was %d", n, alive, before)
			}
			if st.RestartedAgent {
				t.Error("the agent was started again although it came back")
			}
		})
	}
}
