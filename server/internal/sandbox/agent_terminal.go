package sandbox

import (
	"context"
	"errors"
	"slices"
	"sync"

	"github.com/SnowingFox/ton618/server/internal/db"
)

// A provider with RootApart and without a terminal of its own gets that of our agent (TON-431): a shell as the sandbox's user, over the
// connection that the agent has anyway. It lives as long as that connection. The server shares it, so a page that is loaded
// again finds its shell, and people who may only read can watch.

// AgentTerminals is implemented by Nodes whose agents can run a terminal.
type AgentTerminals interface {
	HasTerminal(nodeID string) bool
	StartTerminal(ctx context.Context, nodeID string, spec PTYSpec) (PTYSession, error)
}

// ErrOldAgent: the sandbox runs an agent that has no terminal yet. It gets a newer one when it wakes (outdatedAgent).
var ErrOldAgent = errors.New("This sandbox was started before the terminal existed. It is there after the sandbox starts again.")

// ErrAgentAway: the agent is not connected right now, after a start of the server for example.
var ErrAgentAway = errors.New("the sandbox's agent is not connected. Try again in a moment")

// ErrNoTerminalHere: the sandbox was created with earlier settings than that (TON-454). Neither a wake nor a newer
// agent gives them to it.
var ErrNoTerminalHere = errors.New("This sandbox is older than the terminal and can't get one, so a new sandbox is needed. A message starts it once this one has paused with all its work saved.")

// TerminalProblem says why r can never have a terminal, before anybody wakes it for one. nil = it can.
func (s *Service) TerminalProblem(r db.CloudSandboxRow) error {
	e := s.entry(r.ServiceID)
	if e == nil || e.driver == nil {
		return nil // CanPTY says that
	}
	if !olderSettings(e, r) {
		return nil
	}
	return ErrNoTerminalHere
}

const (
	terminalTail   = 64 << 10 // what somebody sees who comes later
	terminalBehind = 1024     // chunks. Whoever is further behind is cut off and connects again
)

// agentTerminals is nil when this server's agents have none, and for a provider without RootApart: a shell there could become
// root, or be one on the server's own computer.
func (s *Service) agentTerminals(e *svcEntry) AgentTerminals {
	if e == nil || e.driver == nil || !e.driver.Capabilities().RootApart {
		return nil
	}
	t, _ := s.nodes.(AgentTerminals)
	return t
}

func (s *Service) hasAgentTerminals() bool { _, ok := s.nodes.(AgentTerminals); return ok }

// hasTerminal reports whether sandboxes of a service have a terminal, of the provider or of our agent.
func (s *Service) hasTerminal(e *svcEntry) bool {
	if e == nil || e.driver == nil {
		return false
	}
	_, own := e.driver.(PTYRunner)
	return own && e.driver.Capabilities().PTY || s.agentTerminals(e) != nil
}

// ptyOf says who runs r's terminal: the provider, or else the agent in it (t). It asks nobody. The agent's needs no
// connection to the provider, and asking Agent37 for one would wake the sandbox.
func (s *Service) ptyOf(r db.CloudSandboxRow) (pr PTYRunner, t AgentTerminals, err error) {
	e := s.entry(r.ServiceID)
	if e == nil || e.driver == nil {
		return nil, nil, errors.New(s.serviceProblem(e))
	}
	if pr, ok := e.driver.(PTYRunner); ok && e.driver.Capabilities().PTY {
		return pr, nil, nil
	}
	if t = s.agentTerminals(e); t != nil {
		return nil, t, nil
	}
	return nil, nil, ErrNoPTY
}

type terminals struct {
	mu   sync.Mutex
	open map[terminalKey]*sharedTerminal
}

type terminalKey struct {
	sandboxID string
	pid       uint32
}

func (s *Service) startAgentTerminal(ctx context.Context, t AgentTerminals, r db.CloudSandboxRow, spec PTYSpec) (PTYSession, error) {
	if err := s.TerminalProblem(r); err != nil {
		return nil, err
	}
	nodeID := NodeIDFor(r.ID)
	if !s.nodes.Connected(nodeID) {
		return nil, ErrAgentAway
	}
	if !t.HasTerminal(nodeID) {
		return nil, ErrOldAgent
	}
	sess, err := t.StartTerminal(ctx, nodeID, spec)
	if err != nil {
		return nil, err
	}
	sh := &sharedTerminal{sess: sess, tag: spec.Tag}
	view := sh.view()
	k := terminalKey{r.ID, sess.PID()}
	s.terminals.mu.Lock()
	if s.terminals.open == nil {
		s.terminals.open = map[terminalKey]*sharedTerminal{}
	}
	s.terminals.open[k] = sh
	s.terminals.mu.Unlock()
	go func() {
		sh.run()
		s.terminals.mu.Lock()
		if s.terminals.open[k] == sh {
			delete(s.terminals.open, k)
		}
		s.terminals.mu.Unlock()
	}()
	return view, nil
}

// connectAgentTerminal finds an open one of this sandbox, by its pid or else by its tag.
func (s *Service) connectAgentTerminal(r db.CloudSandboxRow, pid uint32, tag string) (PTYSession, error) {
	s.terminals.mu.Lock()
	defer s.terminals.mu.Unlock()
	for k, sh := range s.terminals.open {
		if k.sandboxID == r.ID && (pid != 0 && k.pid == pid || pid == 0 && tag != "" && sh.tag == tag) {
			if v := sh.view(); v != nil {
				return v, nil
			}
		}
	}
	return nil, ErrNotFound
}

// sharedTerminal is one shell and everybody who looks at it.
type sharedTerminal struct {
	sess PTYSession
	tag  string

	mu    sync.Mutex
	views []*terminalView
	tail  []byte
	over  bool
}

// view is nil when the shell has ended.
func (t *sharedTerminal) view() *terminalView {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.over {
		return nil
	}
	v := &terminalView{t: t, events: make(chan PTYEvent, terminalBehind)}
	if tail := t.tail[max(0, len(t.tail)-terminalTail):]; len(tail) > 0 {
		v.events <- PTYEvent{PID: t.sess.PID(), Data: slices.Clone(tail)}
	}
	t.views = append(t.views, v)
	return v
}

// run hands out what the shell writes, until it ends.
func (t *sharedTerminal) run() {
	for ev := range t.sess.Events() {
		t.mu.Lock()
		if t.tail = append(t.tail, ev.Data...); len(t.tail) > 2*terminalTail {
			t.tail = slices.Clone(t.tail[len(t.tail)-terminalTail:])
		}
		t.over = t.over || ev.Exited
		for _, v := range slices.Clone(t.views) {
			select {
			case v.events <- ev:
			default:
				t.dropLocked(v, errors.New("the terminal was too far behind"))
			}
		}
		t.mu.Unlock()
	}
	t.mu.Lock()
	t.over = true
	for _, v := range slices.Clone(t.views) {
		t.dropLocked(v, t.sess.Err())
	}
	t.mu.Unlock()
	_ = t.sess.Close()
}

func (t *sharedTerminal) dropLocked(v *terminalView, err error) {
	if i := slices.Index(t.views, v); i >= 0 {
		t.views = slices.Delete(t.views, i, i+1)
		v.err = err
		close(v.events)
	}
}

// terminalView implements PTYSession for one connection.
type terminalView struct {
	t      *sharedTerminal
	events chan PTYEvent
	err    error
}

func (v *terminalView) PID() uint32             { return v.t.sess.PID() }
func (v *terminalView) Events() <-chan PTYEvent { return v.events }

// Replays marks a session that begins with what the shell wrote before (terminalTail).
func (v *terminalView) Replays() {}

func (v *terminalView) Err() error {
	v.t.mu.Lock()
	defer v.t.mu.Unlock()
	return v.err
}

func (v *terminalView) Write(ctx context.Context, data []byte) error {
	return v.t.sess.Write(ctx, data)
}

func (v *terminalView) Resize(ctx context.Context, cols, rows uint32) error {
	return v.t.sess.Resize(ctx, cols, rows)
}

// Signal also closes the shell for a kill: what it started in the background goes with its connection.
func (v *terminalView) Signal(ctx context.Context, sig string) error {
	err := v.t.sess.Signal(ctx, sig)
	if sig == "SIGKILL" {
		return errors.Join(err, v.t.sess.Close())
	}
	return err
}

// Close stops looking. The shell goes on.
func (v *terminalView) Close() error {
	v.t.mu.Lock()
	defer v.t.mu.Unlock()
	v.t.dropLocked(v, nil)
	return nil
}
