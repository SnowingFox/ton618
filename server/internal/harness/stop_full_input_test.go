package harness

import (
	"context"
	"errors"
	"io"
	"sync"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/target"
)

// stuckInput never takes a byte until its process is stopped.
type stuckInput struct {
	stopped chan struct{}
	once    sync.Once
}

func (s *stuckInput) Write([]byte) (int, error) { <-s.stopped; return 0, errors.New("broken pipe") }
func (s *stuckInput) Close() error              { return nil }

func stuckProcess() (*target.StreamProcess, *stuckInput) {
	in := &stuckInput{stopped: make(chan struct{})}
	out, outW := io.Pipe()
	errOut, errW := io.Pipe()
	stop := func() error {
		in.once.Do(func() { close(in.stopped); _ = outW.Close(); _ = errW.Close() })
		return nil
	}
	return target.NewStreamProcess(out, errOut, in, func() error { <-in.stopped; return nil }, stop), in
}

// Stop reaches the process although it takes no input and a write is stuck.
func TestStopReachesAProcessThatTakesNoInput(t *testing.T) {
	stopped := func(t *testing.T, in *stuckInput, cancel func()) {
		t.Helper()
		go cancel()
		select {
		case <-in.stopped:
		case <-time.After(12 * time.Second):
			t.Fatal("Stop never reached the process")
		}
	}
	t.Run("codex", func(t *testing.T) {
		proc, in := stuckProcess()
		defer func() { _ = proc.Cancel() }()
		conn := newJSONRPCConn(proc)
		ctx, cancel := context.WithCancel(context.Background())
		turn := &codexAppServerTurn{conn: conn, sessionID: "s", codexTurnID: "t", turnCtx: ctx, cancelTurn: cancel, turnCompleteCh: make(chan struct{})}
		go func() { _ = conn.Notify("steer", nil) }()
		time.Sleep(50 * time.Millisecond)
		stopped(t, in, func() { _ = turn.Cancel(context.Background()) })
	})
	t.Run("opencode", func(t *testing.T) {
		proc, in := stuckProcess()
		defer func() { _ = proc.Cancel() }()
		conn := newJSONRPCConn(proc)
		ctx, cancel := context.WithCancel(context.Background())
		turn := &openCodeACPTurn{conn: conn, sessionID: "s", turnCtx: ctx, cancelTurn: cancel, doneCh: make(chan struct{})}
		stopped(t, in, func() { _ = turn.Cancel(context.Background()) })
	})
	t.Run("claude with background work", func(t *testing.T) {
		proc, in := stuckProcess()
		defer func() { _ = proc.Cancel() }()
		ctx, cancel := context.WithCancel(context.Background())
		go func() { <-ctx.Done(); _ = proc.Cancel() }() // what ExecStream does with its context
		turn := &claudeActiveTurn{
			proc: proc, turnCtx: ctx, cancelCtx: cancel, doneCh: make(chan struct{}),
			pendingCtrl: map[string]chan claudeCtrlReply{},
			activeTasks: map[string]*protocol.BackgroundTask{"b": {ID: "b", Status: protocol.BackgroundTaskRunning}},
			bgTasks:     map[string]bool{"b": true},
		}
		go func() { _ = turn.writeRawLine([]byte("steer\n")) }()
		time.Sleep(50 * time.Millisecond)
		// What Coordinator.CancelTurn does.
		stopped(t, in, func() {
			if kept, err := turn.InterruptMain(context.Background()); err == nil && kept {
				return
			}
			_ = turn.Cancel(context.Background())
		})
	})
}
