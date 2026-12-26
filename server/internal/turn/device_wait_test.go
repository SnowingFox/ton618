package turn_test

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/harness"
	"github.com/SnowingFox/ton618/server/internal/hotreload"
	"github.com/SnowingFox/ton618/server/internal/node"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/target"
	"github.com/SnowingFox/ton618/server/internal/turn"
)

// Turns that start while the connection to their computer is silent or just lost (TON-518).

// silentNodes is a computer whose connection the test controls.
type silentNodes struct {
	mu                       sync.Mutex
	online, silent, expected bool
	asked                    int
	stubNodeResolver
}

func (n *silentNodes) set(online, silent, expected bool) {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.online, n.silent, n.expected = online, silent, expected
}

func (n *silentNodes) GetNode(string) (node.NodeRuntime, bool) {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.rt, n.online
}

func (n *silentNodes) Answers(context.Context, string) bool {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.asked++
	if n.silent {
		n.online = false
	}
	return n.online
}

func (n *silentNodes) Expects(string) bool {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.online || n.expected
}

// lossyRunner fails its first starts with these errors.
type lossyRunner struct {
	harness.Runner
	mu     sync.Mutex
	fails  []error
	starts int
	before func() // runs when the agent is about to start
}

func (r *lossyRunner) StartTurn(ctx context.Context, on target.ExecutionTarget, req harness.TurnRequest, cb harness.Callbacks) (harness.ActiveTurn, error) {
	r.mu.Lock()
	r.starts++
	var err error
	if len(r.fails) > 0 {
		err, r.fails = r.fails[0], r.fails[1:]
	}
	r.mu.Unlock()
	if r.before != nil {
		r.before()
	}
	if err != nil {
		return nil, err
	}
	return r.Runner.StartTurn(ctx, on, req, cb)
}

func (r *lossyRunner) started() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.starts
}

type deviceWait struct {
	t     *testing.T
	store *memStore
	nodes *silentNodes
	run   *lossyRunner
	coord *turn.Coordinator
}

func newDeviceWait(t *testing.T, most time.Duration, fails ...error) *deviceWait {
	t.Helper()
	t.Cleanup(turn.SetDeviceWaitForTest(10*time.Millisecond, most))
	w := &deviceWait{t: t, store: newMemStore(), nodes: &silentNodes{online: true, stubNodeResolver: stubNodeResolver{rt: &stubNodeRuntime{tgt: &stubTarget{}}}}}
	w.run = &lossyRunner{fails: fails, Runner: &steerableFakeRunner{id: protocol.HarnessClaudeCode, onTurn: func(_ context.Context, req harness.TurnRequest, cb harness.Callbacks) *steerableFakeTurn {
		ft := &steerableFakeTurn{steers: map[string]string{}, consumed: map[string]bool{}, cb: cb, turnID: req.TurnID, done: make(chan struct{}), out: &harness.TurnOutcome{FinalText: "ok"}}
		close(ft.done)
		return ft
	}}}
	w.store.targets["dev"] = protocol.ExecutionTarget{ID: "dev", NodeID: "device-t", Name: "laptop", Kind: protocol.TargetKindLocal}
	w.store.threads["th"] = protocol.Thread{ID: "th", WorkspaceID: "default", TargetID: "dev", Cwd: "/tmp", Title: "t", TitleSource: "user", Harness: protocol.HarnessClaudeCode, Status: protocol.ThreadStatusIdle}
	reg := harness.NewRegistry(nil)
	reg.Register(w.run)
	w.coord = turn.NewCoordinator(w.store, w.nodes, reg, nil, nil)
	w.coord.SetReconnectNoticeDelay(0)
	return w
}

func (w *deviceWait) start() error {
	_, err := w.coord.StartTurn(context.Background(), "th", turn.StartTurnInput{Message: "work"})
	return err
}

func (w *deviceWait) ends() protocol.TurnRecord {
	w.t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := w.coord.WaitThreadIdle(ctx, "th"); err != nil {
		w.t.Fatalf("the turn never ended: %v", err)
	}
	turns, _ := w.store.ListTurns(ctx, "th")
	return turns[len(turns)-1]
}

func (w *deviceWait) reconnecting() (got []bool) {
	w.store.mu.Lock()
	defer w.store.mu.Unlock()
	for _, rec := range w.store.events["th"] {
		if ev := rec.Event; ev.Type == "turn_waiting" && ev.Reconnecting != nil {
			got = append(got, *ev.Reconnecting)
		}
	}
	return got
}

func (w *deviceWait) untilShown() {
	w.t.Helper()
	for deadline := time.Now().Add(5 * time.Second); len(w.reconnecting()) == 0; time.Sleep(5 * time.Millisecond) {
		if time.Now().After(deadline) {
			w.t.Fatal("the chat never says that the turn waits")
		}
	}
}

// The computer is silent, or lost its connection a moment ago. The turn waits, says so, and runs once when it is back.
func TestATurnWaitsForItsComputer(t *testing.T) {
	for name, away := range map[string]func(*silentNodes){
		"silent":    func(n *silentNodes) { n.set(true, true, true) },
		"just lost": func(n *silentNodes) { n.set(false, false, true) },
	} {
		t.Run(name, func(t *testing.T) {
			w := newDeviceWait(t, time.Minute)
			var told []bool
			w.run.before = func() { told = w.reconnecting() }
			away(w.nodes)
			if err := w.start(); err != nil {
				t.Fatal(err)
			}
			w.untilShown()
			if w.run.started() != 0 {
				t.Fatal("the agent started while its computer was away")
			}
			w.nodes.set(true, false, true)
			if tr := w.ends(); tr.Status != protocol.TurnStatusCompleted || w.run.started() != 1 {
				t.Fatalf("turn %s %q, %d starts", tr.Status, tr.ErrorMessage, w.run.started())
			}
			// Said before the agent starts: a short turn could be over before anything said beside it.
			if want := []bool{true, false}; !slices.Equal(told, want) || !slices.Equal(w.reconnecting(), want) {
				t.Fatalf("reconnecting events = %v when the agent started, %v at the end", told, w.reconnecting())
			}
		})
	}
}

// The connection is lost at the start itself. It is sent again only when the agent can't have its prompt.
func TestALostStartIsRepeatedOnlyWithoutAPrompt(t *testing.T) {
	lost := fmt.Errorf("start claude stream: %w", target.ErrConnectionLost)
	w := newDeviceWait(t, time.Minute, lost, lost)
	if err := w.start(); err != nil {
		t.Fatal(err)
	}
	if tr := w.ends(); tr.Status != protocol.TurnStatusCompleted || w.run.started() != 3 {
		t.Fatalf("turn %s %q, %d starts", tr.Status, tr.ErrorMessage, w.run.started())
	}

	w = newDeviceWait(t, time.Minute, fmt.Errorf("%w: %w", harness.ErrMayHaveBegun, lost))
	if err := w.start(); err != nil {
		t.Fatal(err)
	}
	if tr := w.ends(); tr.Status != protocol.TurnStatusFailed || tr.ErrorCode != turn.ErrorCodeDeviceOffline || !strings.Contains(tr.ErrorMessage, "may or may not have begun") || w.run.started() != 1 {
		t.Fatalf("turn %s %s %q, %d starts", tr.Status, tr.ErrorCode, tr.ErrorMessage, w.run.started())
	}

	// Another error is no reason to wait.
	w = newDeviceWait(t, time.Minute, errors.New("claude: command not found"))
	if err := w.start(); err != nil {
		t.Fatal(err)
	}
	if tr := w.ends(); tr.ErrorCode != "start_turn_failed" || w.run.started() != 1 {
		t.Fatalf("turn %s %s, %d starts", tr.Status, tr.ErrorCode, w.run.started())
	}
}

// The computer doesn't come back in time, its access is taken away, or somebody presses Stop.
func TestAWaitForAComputerEnds(t *testing.T) {
	w := newDeviceWait(t, 100*time.Millisecond)
	w.nodes.set(true, true, true)
	if err := w.start(); err != nil {
		t.Fatal(err)
	}
	if tr := w.ends(); tr.Status != protocol.TurnStatusFailed || tr.ErrorCode != turn.ErrorCodeDeviceOffline || !strings.Contains(tr.ErrorMessage, "laptop went offline before the agent started") {
		t.Fatalf("turn %s %s %q", tr.Status, tr.ErrorCode, tr.ErrorMessage)
	}
	if w.nodes.set(false, false, false); w.start() == nil {
		t.Fatal("a turn starts on a computer that nobody expects")
	}

	w = newDeviceWait(t, time.Minute)
	w.nodes.set(true, true, true)
	if err := w.start(); err != nil {
		t.Fatal(err)
	}
	w.untilShown()
	w.nodes.set(false, false, false)
	if tr := w.ends(); tr.ErrorCode != turn.ErrorCodeDeviceOffline {
		t.Fatalf("turn %s %s", tr.Status, tr.ErrorCode)
	}

	w = newDeviceWait(t, time.Minute)
	w.nodes.set(true, true, true)
	if err := w.start(); err != nil {
		t.Fatal(err)
	}
	w.untilShown()
	if err := w.coord.CancelTurn(context.Background(), "th"); err != nil {
		t.Fatal(err)
	}
	if tr := w.ends(); tr.Status != protocol.TurnStatusCancelled || w.run.started() != 0 {
		t.Fatalf("turn %s, %d starts", tr.Status, w.run.started())
	}
}

// What is sent during the wait is stored at once and becomes the next turn.
func TestMessagesDuringAWaitForAComputerAreStored(t *testing.T) {
	e := newHoldEnv(t)
	t.Cleanup(turn.SetDeviceWaitForTest(10*time.Millisecond, time.Minute))
	nodes := &silentNodes{online: true, silent: true, expected: true, stubNodeResolver: stubNodeResolver{rt: &stubNodeRuntime{tgt: &stubTarget{}}}}
	c := e.serverOnNodes(nodes)
	th := e.thread(false)
	ctx := context.Background()
	if _, err := c.SendOrSteer(ctx, th.ID, turn.StartTurnInput{Message: "first", UserID: db.DefaultUserID}); err != nil {
		t.Fatal(err)
	}
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		nodes.mu.Lock()
		asked := nodes.asked
		nodes.mu.Unlock()
		if asked > 2 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the turn doesn't wait")
		}
	}
	began := time.Now()
	res, err := c.SendOrSteer(ctx, th.ID, turn.StartTurnInput{Message: "second", UserID: db.DefaultUserID})
	if err != nil || res.Queued == nil || time.Since(began) > 5*time.Second {
		t.Fatalf("send = %+v, %v after %s, want it stored", res, err, time.Since(began))
	}
	nodes.set(true, false, true)
	for range 2 { // the end of the first turn starts the second
		e.waitStarted()
		e.finish <- struct{}{}
	}
	idle, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if err := c.WaitThreadIdle(idle, th.ID); err != nil {
		t.Fatal(err)
	}
	if got := e.messages(th.ID); !slices.Equal(got, []string{"first", "second"}) {
		t.Fatalf("turns = %q", got)
	}
}

// slowAnswer is a silent computer whose answer to question at takes until release.
type slowAnswer struct {
	*silentNodes
	at             int
	asked, release chan struct{}
}

func (n *slowAnswer) Answers(ctx context.Context, id string) bool {
	yes := n.silentNodes.Answers(ctx, id)
	n.mu.Lock()
	now := n.silentNodes.asked == n.at
	n.mu.Unlock()
	if now {
		close(n.asked)
		<-n.release
	}
	return yes
}

// A message that was taken is still there when the turn ends without its agent, also one from the first question, before
// anybody knows that the computer is silent, and one that the next server passes on.
func TestNoMessageIsLostWhileAComputerIsAsked(t *testing.T) {
	const second = "also this"
	for _, tc := range []struct {
		name     string
		at       int
		peer     bool // sent through the next server
		handOver bool // the turn ends because its server hands over, else because the computer stays away
	}{
		{"first question, away", 1, false, false},
		{"first question, hand-over", 1, false, true},
		{"first question, hand-over, next server", 1, true, true},
		{"waiting, away", 2, false, false},
		{"waiting, hand-over", 2, false, true},
		{"waiting, hand-over, next server", 2, true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			most := time.Minute
			if !tc.handOver {
				most = 50 * time.Millisecond
			}
			t.Cleanup(turn.SetDeviceWaitForTest(10*time.Millisecond, most))
			e := newHoldEnv(t)
			n := &slowAnswer{&silentNodes{online: true, silent: true, expected: true, stubNodeResolver: stubNodeResolver{rt: &stubNodeRuntime{tgt: &stubTarget{}}}}, tc.at, make(chan struct{}), make(chan struct{})}
			old := e.serverOnNodes(n)
			th := e.thread(false)
			if _, err := old.SendOrSteer(ctx, th.ID, turn.StartTurnInput{Message: "first", UserID: db.DefaultUserID}); err != nil {
				t.Fatal(err)
			}
			<-n.asked
			sender := old
			if tc.peer {
				dir, err := os.MkdirTemp("/tmp", "peer") // a socket's path has to be short
				if err != nil {
					t.Fatal(err)
				}
				defer os.RemoveAll(dir)
				drain, err := hotreload.StartDrainServer(filepath.Join(dir, "p-4242.sock"), old)
				if err != nil {
					t.Fatal(err)
				}
				defer drain.Close()
				peers := hotreload.NewPeerHub(hotreload.PeerHubConfig{Dir: dir})
				defer peers.Close()
				peers.DiscoverAndAttach(ctx)
				sender = e.serverOnNodes(n)
				sender.SetPeerProxy(peers)
			}
			res, err := sender.SendOrSteer(ctx, th.ID, turn.StartTurnInput{Message: second, UserID: db.DefaultUserID})
			if err != nil || res.Queued == nil {
				t.Errorf("send = %+v, %v, want it stored", res, err)
			}
			if tc.handOver {
				old.SetCrewWakeForwarder(func(string, string, *protocol.MessageSource) {})
			} else {
				n.set(false, false, false)
			}
			close(n.release)
			idle, cancel := context.WithTimeout(ctx, 10*time.Second)
			defer cancel()
			if err := old.WaitThreadIdle(idle, th.ID); err != nil {
				t.Fatal(err)
			}
			e.noneStarted()
			turns, err := e.store.ListTurns(ctx, th.ID)
			want := turn.ErrorCodeDeviceOffline
			if tc.handOver {
				want = turn.ServerRestartedCode
			}
			if err != nil || len(turns) != 1 || turns[0].ErrorCode != want {
				t.Fatalf("turns = %+v, %v, want one that ended as %s", turns, err, want)
			}
			if q, err := e.store.ListThreadQueuedMessages(ctx, th.ID); err != nil || len(q) != 1 || q[0].Message != second {
				t.Errorf("stored: %+v, %v", q, err)
			}
		})
	}
}

// The computer answers the first question and is silent at the one right before the agent starts. A message sent then is
// not confirmed as long as nobody knows where it goes: its sender gets an error, or it is stored.
func TestAMessageAtTheLastQuestionIsNotLost(t *testing.T) {
	ctx := context.Background()
	t.Cleanup(turn.SetDeviceWaitForTest(10*time.Millisecond, time.Minute))
	e := newHoldEnv(t)
	n := &slowAnswer{&silentNodes{online: true, expected: true, stubNodeResolver: stubNodeResolver{rt: &stubNodeRuntime{tgt: &stubTarget{}}}}, 2, make(chan struct{}), make(chan struct{})}
	c := e.serverOnNodes(n)
	th := e.thread(false)
	if _, err := c.SendOrSteer(ctx, th.ID, turn.StartTurnInput{Message: "first", UserID: db.DefaultUserID}); err != nil {
		t.Fatal(err)
	}
	<-n.asked
	type sent struct {
		res turn.SendResult
		err error
	}
	got := make(chan sent, 1)
	go func() {
		res, err := c.SendOrSteer(ctx, th.ID, turn.StartTurnInput{Message: "second", UserID: db.DefaultUserID})
		got <- sent{res, err}
	}()
	select {
	case s := <-got:
		if s.err == nil && s.res.Queued == nil {
			t.Fatalf("send = %+v, confirmed but not stored", s.res)
		}
		got <- s
	case <-time.After(200 * time.Millisecond):
	}
	close(n.release) // that answer was yes, so the agent starts and takes the message, or its own turn does
	e.waitStarted()
	s := <-got
	e.finish <- struct{}{}
	if s.err != nil || (s.res.Steer == nil && s.res.Queued == nil) {
		t.Fatalf("send = %+v, %v", s.res, s.err)
	}
}

// With a real daemon that continues its streams: the connection is cut in the moment of the start.
func TestATurnStartedDuringADropRunsOnce(t *testing.T) {
	d := startDeviceTurn(t, time.Minute, turn.StartTurnInput{Message: "TOOL"})
	d.wantCompleted(wordRange(0, 5))
	d.srv.cut()
	d.until("the drop", func() bool { _, ok := d.hub.GetNode("device-t"); return !ok })
	if _, err := d.coord.StartTurn(context.Background(), "th", turn.StartTurnInput{Message: "TOOL"}); err != nil {
		t.Fatal(err)
	}
	if tr := d.finish(); tr.Status != protocol.TurnStatusCompleted {
		t.Fatalf("turn %s %s %q", tr.Status, tr.ErrorCode, tr.ErrorMessage)
	}
	if raw, _ := os.ReadFile(filepath.Join(d.home, "tool.runs")); string(raw) != "run\nrun\n" {
		t.Fatalf("tool runs = %q, want one per turn", raw)
	}
}
