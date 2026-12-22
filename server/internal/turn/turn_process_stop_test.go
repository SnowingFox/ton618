package turn_test

import (
	"context"
	"encoding/json"
	"io"
	"sync"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/target"
	"github.com/SnowingFox/ton618/server/internal/turn"
)

// Review of #341 (TH-2784, M1): the turn waits for its agent process to stop, and a message sent in
// that time was accepted by the finished turn and lost.

// heldStopTarget holds the first stop of an agent process until release.
type heldStopTarget struct {
	target.ExecutionTarget
	stop, release chan struct{}
	once          sync.Once
}

func (rt *heldStopTarget) ExecStream(ctx context.Context, req target.ExecRequest) (*target.StreamProcess, error) {
	p, err := rt.ExecutionTarget.ExecStream(ctx, req)
	if err != nil {
		return p, err
	}
	return target.NewStreamProcess(p.Stdout, p.Stderr, p.Stdin, p.Wait, func() error {
		rt.once.Do(func() { close(rt.stop); <-rt.release })
		return p.Cancel()
	}), nil
}

func TestSendWhileTheAgentIsStoppingStartsANewTurn(t *testing.T) {
	for _, h := range processHarnesses {
		t.Run(string(h), func(t *testing.T) {
			f := newAgentProcessFixture(t, h, "th")
			rt := &heldStopTarget{ExecutionTarget: f.target, stop: make(chan struct{}), release: make(chan struct{})}
			f.target = rt
			var unblock sync.Once
			release := func() { unblock.Do(func() { close(rt.release) }) }
			defer release()
			c := f.server()
			first := f.say(c, "th", "one")
			select {
			case <-rt.stop:
			case <-time.After(10 * time.Second):
				t.Fatal("did not reach process shutdown")
			}
			if n := len(f.tokens.seen()); n != 1 {
				t.Fatalf("expected first prompt before shutdown, got %d", n)
			}
			ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
			defer cancel()
			timer := time.AfterFunc(250*time.Millisecond, release)
			defer timer.Stop()
			res, err := c.SendOrSteer(ctx, "th", turn.StartTurnInput{Message: "MSG-three"})
			release()
			f.idle(c, "th")
			if err != nil {
				t.Fatal(err)
			}
			var status string
			if res.Steer != nil {
				status = res.Steer.Status
			}
			calls := f.tokens.seen()
			t.Logf("steer=%q newTurn=%t agentCalls=%d", status, res.Turn != nil, len(calls))
			if len(calls) != 2 || calls[1].text != "three" {
				t.Fatal("send succeeded but the follow-up never reached the agent")
			}
			if res.Turn == nil || res.Turn.ID == first || calls[1].turnID != res.Turn.ID {
				t.Fatal("follow-up routed to already completed turn during process shutdown")
			}
		})
	}
}

func TestStopThenSendStartsAFreshProcess(t *testing.T) {
	for _, h := range processHarnesses {
		t.Run(string(h), func(t *testing.T) {
			f := newAgentProcessFixture(t, h, "th")
			c := f.server()
			two := f.say(c, "th", "two")
			f.waitCalls(1)
			ctx, cancel := context.WithTimeout(context.Background(), 9*time.Second)
			defer cancel()
			if err := c.CancelTurn(ctx, "th"); err != nil {
				t.Fatal(err)
			}
			f.idle(c, "th")
			three := f.say(c, "th", "three")
			f.idle(c, "th")
			f.check(map[string]string{"two": two, "three": three})
		})
	}
}

// setupRecorder notes how each process started or resumed its session.
type setupRecorder struct {
	target.ExecutionTarget
	mu     sync.Mutex
	setups []string
}
type setupSink struct {
	io.WriteCloser
	rec *setupRecorder
}

func (s setupSink) Write(b []byte) (int, error) {
	var frame struct {
		Method string
		Params struct{ SessionId, ThreadId string }
	}
	if json.Unmarshal(b, &frame) == nil {
		switch frame.Method {
		case "thread/start", "thread/resume", "session/load", "session/new":
			s.rec.mu.Lock()
			s.rec.setups = append(s.rec.setups, frame.Method+" "+frame.Params.ThreadId+frame.Params.SessionId)
			s.rec.mu.Unlock()
		}
	}
	return s.WriteCloser.Write(b)
}
func (r *setupRecorder) ExecStream(ctx context.Context, req target.ExecRequest) (*target.StreamProcess, error) {
	p, err := r.ExecutionTarget.ExecStream(ctx, req)
	if err != nil {
		return p, err
	}
	return target.NewStreamProcess(p.Stdout, p.Stderr, setupSink{p.Stdin, r}, p.Wait, p.Cancel), nil
}

func TestSlowStopDoesNotHoldTheThread(t *testing.T) {
	for _, h := range processHarnesses {
		t.Run(string(h), func(t *testing.T) {
			f := newAgentProcessFixture(t, h, "th")
			rt := &heldStopTarget{ExecutionTarget: f.target, stop: make(chan struct{}), release: make(chan struct{})}
			r := &setupRecorder{ExecutionTarget: rt}
			f.target = r
			var unblock sync.Once
			release := func() { unblock.Do(func() { close(rt.release) }) }
			defer release()
			c := f.server()
			one := f.say(c, "th", "one")
			select {
			case <-rt.stop:
			case <-time.After(10 * time.Second):
				t.Fatal("missing close")
			}
			a := time.Now()
			ctx, cancel := context.WithTimeout(context.Background(), 3500*time.Millisecond)
			defer cancel()
			if err := c.WaitThreadIdle(ctx, "th"); err != nil {
				t.Fatal("shutdown held turn", err)
			}
			t.Logf("elapsed since blocked close %s", time.Since(a))
			three := f.say(c, "th", "three")
			f.waitCalls(2)
			release()
			f.idle(c, "th")
			f.check(map[string]string{"one": one, "three": three})
			calls := f.tokens.seen()
			if calls[0].pid == calls[1].pid {
				t.Fatal("reused process")
			}
			r.mu.Lock()
			defer r.mu.Unlock()
			t.Logf("session setup methods %v", r.setups)
			if len(r.setups) != 2 || (r.setups[1] != "thread/resume s-th" && r.setups[1] != "session/load s-th") {
				t.Error("session did not resume")
			}
		})
	}
}
