package turn_test

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/harness"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/target"
	"github.com/SnowingFox/ton618/server/internal/turn"
)

// inputGatedTurn is a steerable fake whose input stream can be closed (like Claude Code's
// stdin after its final `result`).
type inputGatedTurn struct {
	*steerableFakeTurn
	closed atomic.Bool
}

func (a *inputGatedTurn) AcceptsInput() bool { return !a.closed.Load() }

// A message sent while a turn is live (e.g. Claude waiting on background subagents after an
// intermediate `result`, thread looking idle/awaiting_plan) is routed into that turn as a steer
// instead of failing with turn_already_active, and does not touch plan mode or start a turn.
func TestSendOrSteerRoutesToLiveTurn(t *testing.T) {
	store := newMemStore()
	store.threads["thr-ss"] = protocol.Thread{
		ID:          "thr-ss",
		WorkspaceID: "default",
		TargetID:    "local-target",
		Title:       "T",
		TitleSource: "user",
		Harness:     protocol.HarnessClaudeCode,
		PlanMode:    true,
		Status:      protocol.ThreadStatusIdle,
	}
	release := make(chan struct{})
	started := make(chan struct{})
	var fake *inputGatedTurn
	var starts atomic.Int32
	reg := harness.NewRegistry(nil)
	reg.Register(&steerableFakeRunner{
		id: protocol.HarnessClaudeCode,
		onTurn: func(_ context.Context, req harness.TurnRequest, cb harness.Callbacks) *steerableFakeTurn {
			ft := &steerableFakeTurn{steers: map[string]string{}, consumed: map[string]bool{}, cb: cb, turnID: req.TurnID, done: make(chan struct{})}
			fake = &inputGatedTurn{steerableFakeTurn: ft}
			if starts.Add(1) == 1 {
				close(started)
			}
			go func() {
				<-release
				ft.out = &harness.TurnOutcome{}
				close(ft.done)
			}()
			return ft
		},
	})
	// The runner returns the embedded fake; wrap it so the coordinator sees AcceptsInput.
	wrapped := &wrapRunner{inner: reg, wrap: func(a harness.ActiveTurn) harness.ActiveTurn { return fake }}
	reg2 := harness.NewRegistry(nil)
	reg2.Register(wrapped)

	coord := turn.NewCoordinator(store, stubNodeResolver{rt: &stubNodeRuntime{tgt: &stubTarget{}}}, reg2, nil, nil)
	first, err := coord.SendOrSteer(context.Background(), "thr-ss", turn.StartTurnInput{Message: "Plan it"})
	if err != nil || first.Turn == nil || first.Steer != nil {
		t.Fatalf("first send should start a turn: %+v err=%v", first, err)
	}
	waitStarted(t, started)
	// The thread looks idle/awaiting_plan to the UI while the turn waits on subagents.
	_ = store.UpdateThreadStatus(context.Background(), "thr-ss", protocol.ThreadStatusAwaitingPlan)

	planFalse := false
	second, err := coord.SendOrSteer(context.Background(), "thr-ss", turn.StartTurnInput{Message: "Also check tests", PlanMode: &planFalse})
	if err != nil {
		t.Fatalf("send while active must not fail: %v", err)
	}
	if second.Steer == nil || second.Turn != nil || second.Steer.TurnID != first.Turn.ID || second.Steer.SteerID == "" {
		t.Fatalf("send while active should steer the live turn: %+v", second)
	}
	if got := fake.steers[second.Steer.SteerID]; got != "Also check tests" {
		t.Fatalf("steer text not delivered to harness: %q", got)
	}
	if starts.Load() != 1 {
		t.Fatalf("steering must not start a new turn, starts=%d", starts.Load())
	}
	if thr, _ := store.GetThread(context.Background(), "thr-ss"); !thr.PlanMode {
		t.Fatalf("steering must not flip the thread out of plan mode")
	}

	// Input closed (turn finishing): no steer; StartTurn still conflicts while the slot is held.
	fake.closed.Store(true)
	if _, err := coord.SendOrSteer(context.Background(), "thr-ss", turn.StartTurnInput{Message: "late"}); !errors.Is(err, turn.ErrTurnAlreadyActive) {
		t.Fatalf("expected ErrTurnAlreadyActive when the live turn cannot take input, got %v", err)
	}

	close(release)
	_ = coord.WaitThreadIdle(context.Background(), "thr-ss")
	third, err := coord.SendOrSteer(context.Background(), "thr-ss", turn.StartTurnInput{Message: "next"})
	if err != nil || third.Turn == nil {
		t.Fatalf("after the turn ends a send starts a new turn: %+v err=%v", third, err)
	}
	_ = coord.CancelTurn(context.Background(), "thr-ss")
}

type wrapRunner struct {
	inner *harness.Registry
	wrap  func(harness.ActiveTurn) harness.ActiveTurn
}

func (w *wrapRunner) ID() protocol.HarnessID { return protocol.HarnessClaudeCode }
func (w *wrapRunner) StartTurn(ctx context.Context, tgt target.ExecutionTarget, req harness.TurnRequest, cb harness.Callbacks) (harness.ActiveTurn, error) {
	act, err := w.inner.GetOrDefault(protocol.HarnessClaudeCode).StartTurn(ctx, tgt, req, cb)
	if err != nil {
		return nil, err
	}
	return w.wrap(act), nil
}

// Two concurrent POST /turns on an idle thread must never conflict: one starts the turn
// and the second waits for the launch and steers into it.
func TestConcurrentSendOrSteerNeverReturnsConflict(t *testing.T) {
	store := newMemStore()
	store.threads["thr-race"] = protocol.Thread{
		ID: "thr-race", WorkspaceID: "default", Title: "race", TargetID: "local-target", Cwd: "/repo",
		Harness: protocol.HarnessClaudeCode, ModelKey: "claude-opus-5-5", Status: protocol.ThreadStatusIdle,
	}
	release := make(chan struct{})
	var starts atomic.Int32
	reg := harness.NewRegistry(nil)
	reg.Register(&steerableFakeRunner{
		id: protocol.HarnessClaudeCode,
		onTurn: func(_ context.Context, req harness.TurnRequest, cb harness.Callbacks) *steerableFakeTurn {
			starts.Add(1)
			ft := &steerableFakeTurn{steers: map[string]string{}, consumed: map[string]bool{}, cb: cb, turnID: req.TurnID, done: make(chan struct{})}
			go func() {
				<-release
				ft.out = &harness.TurnOutcome{}
				close(ft.done)
			}()
			return ft
		},
	})
	coord := turn.NewCoordinator(store, stubNodeResolver{rt: &stubNodeRuntime{tgt: &stubTarget{}}}, reg, nil, nil)

	var wg sync.WaitGroup
	results := make([]turn.SendResult, 2)
	errs := make([]error, 2)
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			results[idx], errs[idx] = coord.SendOrSteer(context.Background(), "thr-race", turn.StartTurnInput{Message: "msg"})
		}(i)
	}
	wg.Wait()
	close(release)
	_ = coord.WaitThreadIdle(context.Background(), "thr-race")

	var started, steered int
	for i := 0; i < 2; i++ {
		if errs[i] != nil {
			t.Fatalf("SendOrSteer[%d] failed: %v", i, errs[i])
		}
		if results[i].Turn != nil {
			started++
		}
		if results[i].Steer != nil {
			steered++
		}
	}
	if started != 1 || steered != 1 || starts.Load() != 1 {
		t.Fatalf("expected 1 start + 1 steer, got started=%d steered=%d starts=%d", started, steered, starts.Load())
	}
}

type streamExecTarget struct {
	stubTarget
	handler func(ctx context.Context, req target.ExecRequest, stdin io.Reader, stdout io.Writer) error
}

func (s *streamExecTarget) ExecStream(ctx context.Context, req target.ExecRequest) (*target.StreamProcess, error) {
	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	errR, errW := io.Pipe()
	runCtx, cancel := context.WithCancel(ctx)
	done := make(chan error, 1)
	go func() {
		err := s.handler(runCtx, req, inR, outW)
		_ = outW.Close()
		_ = errW.Close()
		_ = inR.Close()
		done <- err
	}()
	return target.NewStreamProcess(
		outR,
		errR,
		inW,
		func() error { return <-done },
		func() error { cancel(); _ = inW.Close(); return nil },
	), nil
}

// End-to-end Coordinator + real ClaudeRunner test for TON-248: a resumed Claude turn whose
// previous session had an unfinished Monitor replays `unfinished_at_resume` + a 0-turn synthetic
// `result`, then launches a new Monitor and enters `Waiting for 1 shell`. Steering through
// Coordinator.SteerTurnWithAttachments must succeed (never ErrNoActiveTurn) and emit turn_steered.
func TestCoordinatorSteerSucceedsDuringWaitingAfterResumeReplay(t *testing.T) {
	store := newMemStore()
	store.threads["thr-ton248"] = protocol.Thread{
		ID:                "thr-ton248",
		WorkspaceID:       "default",
		TargetID:          "local-target",
		Cwd:               "/repo",
		Title:             "TH-74",
		TitleSource:       "user",
		Harness:          protocol.HarnessClaudeCode,
		HarnessSessionID: "sess-prev",
		Status:           protocol.ThreadStatusIdle,
	}

	writeFrame := func(w io.Writer, v any) {
		b, _ := json.Marshal(v)
		_, _ = w.Write(append(b, '\n'))
	}
	waitingReady := make(chan struct{})
	cliTarget := &streamExecTarget{
		handler: func(_ context.Context, _ target.ExecRequest, stdin io.Reader, stdout io.Writer) error {
			sc := bufio.NewScanner(stdin)
			sc.Buffer(make([]byte, 0, 64*1024), 1024*1024)
			var initUUID string
			for i := 0; i < 2 && sc.Scan(); i++ {
				var f map[string]any
				if json.Unmarshal(sc.Bytes(), &f) == nil && f["type"] == "user" {
					initUUID, _ = f["uuid"].(string)
				}
			}
			writeFrame(stdout, map[string]any{
				"type": "system", "subtype": "task_notification",
				"task_id": "bold", "tool_use_id": "toolu_old", "status": "stopped",
				"reason": "unfinished_at_resume", "summary": "Background shell command didn't finish before the previous session ended",
			})
			writeFrame(stdout, map[string]any{"type": "command_lifecycle", "command_uuid": initUUID, "state": "queued"})
			writeFrame(stdout, map[string]any{
				"type": "result", "subtype": "success", "is_error": false,
				"num_turns": 0, "origin": map[string]any{"kind": "task-notification"}, "queued_turn_count": 0,
			})
			writeFrame(stdout, map[string]any{"type": "command_lifecycle", "command_uuid": initUUID, "state": "started"})
			writeFrame(stdout, map[string]any{"type": "assistant", "message": map[string]any{"content": []any{
				map[string]any{"type": "tool_use", "id": "toolu_mon", "name": "Monitor",
					"input": map[string]any{"command": "sleep 60", "description": "watch"}},
			}}})
			writeFrame(stdout, map[string]any{"type": "system", "subtype": "task_started", "task_id": "bmon", "tool_use_id": "toolu_mon", "is_backgrounded": true, "task_type": "local_bash"})
			writeFrame(stdout, map[string]any{"type": "user", "message": map[string]any{"content": []any{
				map[string]any{"type": "tool_result", "tool_use_id": "toolu_mon", "content": "Monitor started (task bmon)."},
			}}})
			writeFrame(stdout, map[string]any{"type": "result", "subtype": "success", "is_error": false, "num_turns": 2, "stop_reason": "end_turn", "user_message_uuids": []string{initUUID}})
			close(waitingReady)

			for sc.Scan() {
				var f map[string]any
				if json.Unmarshal(sc.Bytes(), &f) == nil && f["type"] == "user" {
					uid, _ := f["uuid"].(string)
					writeFrame(stdout, map[string]any{"type": "command_lifecycle", "command_uuid": uid, "state": "started"})
					writeFrame(stdout, map[string]any{"type": "assistant", "message": map[string]any{"content": []any{
						map[string]any{"type": "text", "text": "Handled steer."},
					}}})
					writeFrame(stdout, map[string]any{"type": "system", "subtype": "task_notification", "task_id": "bmon", "tool_use_id": "toolu_mon", "status": "completed"})
					writeFrame(stdout, map[string]any{"type": "result", "subtype": "success", "is_error": false, "num_turns": 1, "stop_reason": "end_turn", "user_message_uuids": []string{uid}})
					return nil
				}
			}
			return nil
		},
	}

	reg := harness.NewRegistry(nil)
	reg.Register(harness.NewClaudeRunner(nil))
	coord := turn.NewCoordinator(store, stubNodeResolver{rt: &stubNodeRuntime{tgt: cliTarget}}, reg, nil, nil)

	rec, err := coord.StartTurn(context.Background(), "thr-ton248", turn.StartTurnInput{Message: "[crew update]"})
	if err != nil {
		t.Fatalf("StartTurn: %v", err)
	}
	select {
	case <-waitingReady:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for resumed turn to enter waiting state")
	}
	// Wait until coordinator observes waitingOn > 0 from turn_waiting.
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) && coord.ActiveTurnWaitingOn("thr-ton248") == 0 {
		time.Sleep(10 * time.Millisecond)
	}
	if got := coord.ActiveTurnWaitingOn("thr-ton248"); got != 1 {
		t.Fatalf("expected ActiveTurnWaitingOn=1, got %d", got)
	}

	receipt, err := coord.SteerTurnWithAttachments(context.Background(), "thr-ton248", "这里滚动有 bug", nil)
	if err != nil {
		t.Fatalf("SteerTurnWithAttachments while Waiting for 1 shell failed: %v", err)
	}
	if receipt.TurnID != rec.ID || receipt.SteerID == "" {
		t.Fatalf("unexpected steer receipt: %+v", receipt)
	}

	if err := coord.WaitThreadIdle(context.Background(), "thr-ton248"); err != nil {
		t.Fatalf("WaitThreadIdle: %v", err)
	}

	store.mu.Lock()
	var sawSteered bool
	for _, ev := range store.events["thr-ton248"] {
		if ev.Type == "turn_steered" {
			sawSteered = true
		}
	}
	store.mu.Unlock()
	if !sawSteered {
		t.Fatal("expected turn_steered event to be emitted and persisted")
	}
}

// TON-305(4b): launchTurn must NOT call drainPending() before slow prepareCarryover (90-150s),
// otherwise messages sent during carryover miss queueWhilePreparing, wait in liveTurn's launchWait,
// and fail with spurious 409 ErrTurnAlreadyActive.
func TestSendOrSteerQueuesWhilePrepareCarryoverRuns(t *testing.T) {
	store := newMemStore()
	threadID := "thr-carry-queue"
	store.threads[threadID] = protocol.Thread{
		ID:          threadID,
		WorkspaceID: "default",
		TargetID:    "local-target",
		Cwd:         "/repo",
		Title:       "Carryover",
		TitleSource: "user",
		Harness:     protocol.HarnessClaudeCode,
		ModelKey:    "claude-haiku-5-5",
		RouteID:     "default",
		Status:      protocol.ThreadStatusIdle,
	}
	// Seed enough prior turns to exceed the verbatim carryover budget so ContextSummarizer runs.
	seedChineseHistory(store, threadID, 150, protocol.HarnessClaudeCode)

	carryStarted := make(chan struct{})
	carryRelease := make(chan struct{})
	var gotReq harness.TurnRequest
	var reqMu sync.Mutex

	reg := harness.NewRegistry(nil)
	reg.Register(&fakeRunner{
		id: protocol.HarnessClaudeCode,
		run: func(_ context.Context, req harness.TurnRequest, _ harness.Callbacks) (*harness.TurnOutcome, error) {
			reqMu.Lock()
			gotReq = req
			reqMu.Unlock()
			return &harness.TurnOutcome{FinalText: "ok"}, nil
		},
	})

	coord := turn.NewCoordinator(store, stubNodeResolver{rt: &stubNodeRuntime{tgt: &stubTarget{}}}, reg, nil, nil)
	coord.SetContextSummarizer(func(_ context.Context, _ protocol.Thread, _ string) (string, error) {
		close(carryStarted)
		<-carryRelease
		return "Summary of earlier turns.", nil
	})

	rec, err := coord.StartTurn(context.Background(), threadID, turn.StartTurnInput{Message: "initial message"})
	if err != nil {
		t.Fatalf("StartTurn: %v", err)
	}

	// Wait until launchTurn is actively inside prepareCarryover (after assembleLaunchPromptAndEnv).
	select {
	case <-carryStarted:
	case <-time.After(3 * time.Second):
		close(carryRelease)
		t.Fatal("timed out waiting for prepareCarryover to start")
	}

	// Send a follow-up with a short context (simulating launchWait=30s expiring during 90-150s
	// carryover). Because pendOpen must still be true, SendOrSteer queues immediately without waiting.
	sendCtx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	start := time.Now()
	res, err := coord.SendOrSteer(sendCtx, threadID, turn.StartTurnInput{
		Message: "follow-up during carryover",
		Intent:  protocol.TurnIntentOutcomeNew,
	})
	elapsed := time.Since(start)
	close(carryRelease)
	if err != nil {
		t.Fatalf("SendOrSteer during prepareCarryover failed after %s: %v", elapsed, err)
	}
	if res.Steer == nil || res.Steer.TurnID != rec.ID || res.Steer.Status != "queued" {
		t.Fatalf("expected queued steer receipt during prepareCarryover, got %+v", res)
	}
	if elapsed > 150*time.Millisecond {
		t.Fatalf("SendOrSteer blocked for %s instead of queueing immediately", elapsed)
	}

	if err := coord.WaitThreadIdle(context.Background(), threadID); err != nil {
		t.Fatalf("WaitThreadIdle: %v", err)
	}

	reqMu.Lock()
	prompt := gotReq.Prompt
	reqMu.Unlock()
	if !strings.Contains(prompt, "Summary of earlier turns.") {
		t.Fatalf("carryover summary missing from prompt:\n%.300s", prompt)
	}
	if !strings.Contains(prompt, "initial message\n\nfollow-up during carryover") {
		t.Fatalf("folded follow-up missing from prompt:\n%s", prompt)
	}
	store.mu.Lock()
	var sawSteered bool
	for _, ev := range store.events[threadID] {
		if ev.Type == "turn_steered" && ev.Event.Text == "follow-up during carryover" && ev.Event.Intent == protocol.TurnIntentOutcomeNew {
			sawSteered = true
		}
	}
	store.mu.Unlock()
	if !sawSteered {
		t.Fatal("expected turn_steered event for follow-up queued during prepareCarryover")
	}
}
