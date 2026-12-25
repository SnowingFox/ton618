package sandbox_test

import (
	"context"
	"errors"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/config"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/sandbox"
	"github.com/SnowingFox/ton618/server/internal/sandbox/providers/fake"
)

// TON-429, found in the review of #404. This provider records starts only. No process or stop script is executed.
// Its first stop takes as long as it takes the next server to reach the same stop.
type slowStopProvider struct {
	*fake.Driver
	stopping chan struct{}
	proceed  chan struct{}
	starts   atomic.Int32
}

func (d *slowStopProvider) Capabilities() sandbox.Capabilities {
	c := d.Driver.Capabilities()
	c.Isolation = sandbox.IsolationContainer
	return c
}
func (d *slowStopProvider) Exec(ctx context.Context, _ sandbox.CallMeta, _ sandbox.Conn, spec sandbox.ExecSpec) (sandbox.ExecResult, error) {
	if spec.Background {
		d.starts.Add(1)
	}
	if strings.Contains(strings.Join(spec.Cmd, " "), "/proc/[0-9]") {
		d.stopping <- struct{}{}
		select {
		case <-ctx.Done():
			return sandbox.ExecResult{}, ctx.Err()
		case <-d.proceed:
		}
	}
	return sandbox.ExecResult{}, nil
}

type startedNodes struct{ p *slowStopProvider }

func (n startedNodes) Connected(string) bool { return n.p.starts.Load() > 0 }
func (n startedNodes) Disconnect(string)     {}
func (n startedNodes) Drop(string, string)   {}

func TestTwoServersStartOneAgent(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 35*time.Second)
	defer cancel()
	e := newEnv(t, func(c *sandbox.Config) {
		c.IdleAfter = time.Minute
		c.TurnLeaseTTL = 2 * time.Minute
		c.PausedRetention = time.Hour
	}, "shared")
	st, err := e.ensure()
	if err != nil {
		t.Fatal(err)
	}
	if _, err = e.svc.Pause(ctx, st.Row.ID, sandbox.Actor{Kind: protocol.CloudActorUser}, "request"); err != nil {
		t.Fatal(err)
	}
	p := &slowStopProvider{Driver: e.drivers[st.Row.ServiceID], stopping: make(chan struct{}, 2), proceed: make(chan struct{})}
	tokens := auth.NewService(e.store, nil, config.Config{}, auth.Options{})
	newGeneration := func() *sandbox.Service {
		s := sandbox.New(sandbox.Options{Store: e.store, Config: e.cfg, Scope: e.svc.Scope(), Tokens: tokens, Nodes: startedNodes{p}, ServerWSURL: "ws://test/ws/nodes",
			Factories: map[sandbox.ProviderID]sandbox.DriverFactory{sandbox.ProviderFake: func(r db.CloudServiceRow) (sandbox.Driver, error) {
				if r.ID != st.Row.ServiceID {
					return nil, errors.New("another test")
				}
				return p, nil
			}}})
		if err := s.LoadServices(ctx); err != nil {
			t.Fatal(err)
		}
		return s
	}
	old, next := newGeneration(), newGeneration()
	errs := make(chan error, 2)
	attach := func(s *sandbox.Service, id string) {
		started, err := s.Ensure(ctx, sandbox.StartRequest{ThreadID: e.thread.ID, WorkspaceID: e.ws, TurnID: id})
		if err == nil && started.Row.ID != st.Row.ID {
			err = errors.New("different sandbox")
		}
		errs <- err
	}
	go attach(old, "main")
	select {
	case <-p.stopping:
	case err := <-errs:
		t.Fatalf("first attach ended too early: %v", err)
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	go attach(next, "side")
	select {
	case <-p.stopping:
		t.Log("both servers reached the provider stop")
	case <-time.After(3 * time.Second):
		t.Log("second server did not call stop concurrently")
	}
	close(p.proceed)
	for range 2 {
		select {
		case err := <-errs:
			t.Logf("Ensure result: %v", err)
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
	}
	n, err := tokens.LiveNodeTokens(ctx, st.NodeID)
	t.Logf("provider starts %d, live token count %d, error %v", p.starts.Load(), n, err)
	if err != nil || n != 1 || p.starts.Load() != 1 {
		t.Error("expected a single active agent after wake")
	}
}

// agentTokens counts the live tokens of a node, like auth.Service.
type agentTokens struct {
	mu   sync.Mutex
	live int
}

func (k *agentTokens) IssueSandboxNodeToken(context.Context, string, string, string, int64, time.Duration) (string, error) {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.live++
	return "ton_nt_test", nil
}
func (k *agentTokens) AcceptSandboxNodeToken(ctx context.Context, ws, node, box string, n int64, ttl time.Duration, _ string) error {
	_, err := k.IssueSandboxNodeToken(ctx, ws, node, box, n, ttl)
	return err
}
func (k *agentTokens) RevokeNodeTokens(context.Context, string) error {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.live = 0
	return nil
}
func (k *agentTokens) LiveNodeTokens(context.Context, string) (int, error) {
	k.mu.Lock()
	defer k.mu.Unlock()
	return k.live, nil
}

type startCounter struct {
	*fake.Driver
	nodes  *nodes
	starts atomic.Int32
}

func (d *startCounter) Exec(_ context.Context, _ sandbox.CallMeta, _ sandbox.Conn, spec sandbox.ExecSpec) (sandbox.ExecResult, error) {
	if spec.Background {
		d.starts.Add(1)
		d.nodes.set(spec.Env["TON618_NODE_ID"], true)
	}
	return sandbox.ExecResult{}, nil
}

func (n *nodes) set(id string, up bool) {
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.up == nil {
		n.up = map[string]bool{}
	}
	n.up[id] = up
}

// Nobody replaces the agent under a running turn, whichever server runs that turn (TON-429).
func TestAgentIsReplacedOnlyWhenNoTurnHoldsTheSandbox(t *testing.T) {
	type fixture struct {
		*env
		driver *startCounter
		tokens *agentTokens
		nodes  *nodes
		id     string // the sandbox
		node   string
		turn   string // it holds the sandbox on the server before
		end    func() // gives that hold back
	}
	server := func(f *fixture) *sandbox.Service {
		s := sandbox.New(sandbox.Options{Store: f.store, Config: f.cfg, Scope: f.svc.Scope(), Tokens: f.tokens, Nodes: f.nodes, ServerWSURL: "ws://test/ws/nodes",
			Factories: map[sandbox.ProviderID]sandbox.DriverFactory{sandbox.ProviderFake: func(r db.CloudServiceRow) (sandbox.Driver, error) {
				if f.drivers[r.ID] == nil {
					return nil, errors.New("another test")
				}
				return f.driver, nil
			}}})
		if err := s.LoadServices(t.Context()); err != nil {
			t.Fatal(err)
		}
		return s
	}
	setup := func(t *testing.T) *fixture {
		f := &fixture{env: newEnv(t, func(c *sandbox.Config) {
			c.IdleAfter, c.TurnLeaseTTL, c.PausedRetention, c.AgentWait = time.Minute, 2*time.Minute, time.Hour, 700*time.Millisecond
		}, "one"), tokens: &agentTokens{}, nodes: &nodes{}}
		for _, d := range f.drivers {
			f.driver = &startCounter{Driver: d, nodes: f.nodes}
		}
		old := server(f)
		st, err := old.Ensure(t.Context(), sandbox.StartRequest{WorkspaceID: f.ws, ThreadID: f.thread.ID})
		if err != nil {
			t.Fatal(err)
		}
		turn, err := f.store.CreateTurn(t.Context(), protocol.TurnRecord{ThreadID: f.thread.ID, UserMessage: "work", Status: protocol.TurnStatusRunning})
		if err != nil {
			t.Fatal(err)
		}
		release, err := old.HoldChecked(t.Context(), st, turn.ID, turn.ID)
		if err != nil {
			t.Fatal(err)
		}
		f.id, f.node, f.turn, f.end = st.Row.ID, st.NodeID, turn.ID, func() { release(context.Background()) }
		t.Cleanup(f.end)
		return f
	}
	ensure := func(f *fixture, s *sandbox.Service) error {
		_, err := s.Ensure(t.Context(), sandbox.StartRequest{WorkspaceID: f.ws, ThreadID: f.thread.ID, TurnID: "newcomer"})
		return err
	}
	// A server that is gone never gives its hold back. Its last sign of life was so many seconds ago.
	gone := func(f *fixture, seconds int) {
		t.Helper()
		f.sql(`DELETE FROM cloud_sandbox_holds WHERE sandbox_id = $1 AND server = 'gone'`, f.id)
		if _, err := f.store.TakeCloudHold(t.Context(), db.CloudHold{SandboxID: f.id, Server: "gone", Number: 1, Holder: f.turn}, true); err != nil {
			t.Fatal(err)
		}
		f.sql(`UPDATE cloud_sandbox_holds SET seen_at = clock_timestamp() - make_interval(secs => $2) WHERE sandbox_id = $1 AND server = 'gone'`, f.id, seconds)
	}

	t.Run("the server before runs a turn and the agent is away", func(t *testing.T) {
		f := setup(t)
		f.nodes.set(f.node, false)
		err := ensure(f, server(f))
		if err == nil || !strings.Contains(err.Error(), "another turn is using this sandbox") {
			t.Fatalf("the newcomer got %v", err)
		}
		if n, _ := f.tokens.LiveNodeTokens(t.Context(), ""); n != 1 || f.driver.starts.Load() != 1 {
			t.Fatalf("the running agent was replaced: %d tokens, %d starts", n, f.driver.starts.Load())
		}
		if r := f.get(f.id); r.State != protocol.CloudSandboxRunning || r.BusyHolder != f.turn {
			t.Fatalf("the running turn lost its sandbox: %s, held by %q", r.State, r.BusyHolder)
		}
	})
	t.Run("the agent comes back while the newcomer waits", func(t *testing.T) {
		f := setup(t)
		f.nodes.set(f.node, false)
		time.AfterFunc(300*time.Millisecond, func() { f.nodes.set(f.node, true) })
		if err := ensure(f, server(f)); err != nil || f.driver.starts.Load() != 1 {
			t.Fatalf("error %v, %d starts", err, f.driver.starts.Load())
		}
	})
	t.Run("two agents are put right after the running turn", func(t *testing.T) {
		f := setup(t)
		f.tokens.live = 2
		next := server(f)
		if err := ensure(f, next); err != nil || f.driver.starts.Load() != 1 {
			t.Fatalf("during the turn: error %v, %d starts", err, f.driver.starts.Load())
		}
		f.end()
		if err := ensure(f, next); err != nil || f.driver.starts.Load() != 2 || f.tokens.live != 1 {
			t.Fatalf("after the turn: error %v, %d starts, %d tokens", err, f.driver.starts.Load(), f.tokens.live)
		}
	})
	t.Run("the server that ran the turn is gone", func(t *testing.T) {
		f := setup(t)
		f.end()
		f.tokens.live = 2
		next := server(f)
		gone(f, 25)
		if err := ensure(f, next); err != nil || f.driver.starts.Load() != 1 {
			t.Fatalf("while it may still be alive: error %v, %d starts", err, f.driver.starts.Load())
		}
		gone(f, 31)
		if err := ensure(f, next); err != nil || f.driver.starts.Load() != 2 || f.tokens.live != 1 {
			t.Fatalf("once it is dead: error %v, %d starts, %d tokens", err, f.driver.starts.Load(), f.tokens.live)
		}
	})
	t.Run("a turn cannot take the sandbox during a replacement", func(t *testing.T) {
		f := setup(t)
		if _, err := f.store.ClaimCloudAgent(t.Context(), f.id, time.Minute); !errors.Is(err, db.ErrConflict) {
			t.Fatalf("a claim under a running turn: %v", err)
		}
		f.end()
		claim, err := f.store.ClaimCloudAgent(t.Context(), f.id, time.Minute)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := f.store.ClaimCloudAgent(t.Context(), f.id, time.Minute); !errors.Is(err, db.ErrConflict) {
			t.Fatalf("a second claim: %v", err)
		}
		if _, err := server(f).HoldChecked(t.Context(), &sandbox.Started{Row: claim, NodeID: f.node}, "newcomer", "newcomer"); !errors.Is(err, db.ErrConflict) {
			t.Fatalf("a hold during the replacement: %v", err)
		}
	})
	t.Run("two callers at the same moment", func(t *testing.T) {
		f := setup(t)
		f.end()
		f.nodes.set(f.node, false)
		errs := make(chan error, 2)
		for _, s := range []*sandbox.Service{server(f), server(f)} {
			go func() { errs <- ensure(f, s) }()
		}
		for range 2 {
			if err := <-errs; err != nil {
				t.Error(err)
			}
		}
		if f.driver.starts.Load() != 2 || f.tokens.live != 1 {
			t.Fatalf("%d starts (want one more than before), %d tokens", f.driver.starts.Load(), f.tokens.live)
		}
	})
}
