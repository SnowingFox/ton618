package turn

import (
	"context"
	"errors"
	"fmt"
	"log"
	"strings"
	"time"

	"github.com/SnowingFox/ton618/server/internal/harness"
	"github.com/SnowingFox/ton618/server/internal/machines"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/target"
)

// Mid-turn sandbox recovery: when a turn on a cloud machine fails because the sandbox died
// (its daemon disconnected, the container exited or was OOM-killed), the coordinator waits for
// the machine to be recovered (Gate.EnsureReady joins the lifecycle's recover flight) and runs
// the turn once more on the fresh sandbox. With no visible output yet the same request is
// re-run; otherwise a continuation request asks the agent to pick up where it stopped. The
// turn id and normalizer are kept, so the transcript shows one turn.

const (
	// MachineContinuePrompt is the prompt of the continuation run after a sandbox restart.
	MachineContinuePrompt = "Continue the previous task from where it stopped."
	// MachineRecoveringMessage is the machine_status message while the sandbox is recovered.
	MachineRecoveringMessage = "Sandbox restarted, recovering…"
	// MachineContinuingMessage is the machine_status message once the sandbox is back.
	MachineContinuingMessage = "Sandbox restarted, continuing…"

	// sandboxRestartedNote is appended to the continuation run's system instructions.
	sandboxRestartedNote = "## Sandbox restarted\n\n" +
		"The sandbox this task runs in restarted in the middle of your previous response. " +
		"Results of tool calls that were still running, and processes you started (dev servers, " +
		"watchers, background shells), may be lost. Before continuing, inspect the workspace " +
		"(`git status`, the files you were changing) to see what was saved. Do not redo work " +
		"that is already complete; continue from where it stopped."

	// interruptedToolError marks tool calls the sandbox restart cut off.
	interruptedToolError = "Interrupted: the sandbox restarted before this finished"
)

// machineProgress reports gate progress as machine_status events on the turn.
func machineProgress(norm *Normalizer, turnID string) machines.ProgressFunc {
	return func(stage, message string) {
		_, _ = norm.Emit(context.Background(), protocol.StreamEvent{
			Type: "machine_status", TurnID: turnID, Status: stage, Message: message,
		})
	}
}

// machineGateErrorCode maps a Gate.EnsureReady failure to the turn's error code.
func machineGateErrorCode(err error) string {
	switch {
	case errors.Is(err, machines.ErrOutOfCredits):
		return "out_of_credits"
	case errors.Is(err, machines.ErrCapacity):
		return "machine_capacity"
	case errors.Is(err, machines.ErrCrashLoop):
		return ErrorCodeMachineCrashLoop
	}
	return "machine_unavailable"
}

// swapLease makes lease the turn's run lease and releases the previous one (after, so the
// machine is never left without a lease in between).
func (r *turnResources) swapLease(ctx context.Context, lease machines.TurnLease) {
	if r == nil || lease == nil {
		return
	}
	old := r.lease
	r.lease = lease
	if old != nil && old != lease {
		old.Release(context.WithoutCancel(ctx))
	}
}

// machineExecTarget reloads the machine's target (waking may have moved it to a new
// generation), resolves its node and builds the execution target. A node that is not
// connected right after the machine became ready (its daemon dropped again) gets one more
// EnsureReady, which recovers the machine or joins the recovery already running, before the
// turn fails. It returns the error code to fail the turn with.
func (c *Coordinator) machineExecTarget(ctx context.Context, res *turnResources, tgtCfg protocol.ExecutionTarget,
	threadID, turnID string, progress machines.ProgressFunc) (protocol.ExecutionTarget, target.ExecutionTarget, string, error) {
	if fresh, err := c.store.GetTarget(ctx, tgtCfg.ID); err == nil {
		tgtCfg = fresh
	}
	rt, ok := c.resolveNode(tgtCfg.NodeID)
	if !ok && res != nil && res.lease != nil {
		lease, err := c.gate().EnsureReady(ctx, tgtCfg.ID, threadID, turnID, progress)
		if err != nil {
			return tgtCfg, nil, machineGateErrorCode(err), err
		}
		res.swapLease(ctx, lease)
		if fresh, err := c.store.GetTarget(ctx, tgtCfg.ID); err == nil {
			tgtCfg = fresh
		}
		rt, ok = c.resolveNode(tgtCfg.NodeID)
	}
	if !ok {
		return tgtCfg, nil, "machine_unavailable", fmt.Errorf("machine node %s is not connected", tgtCfg.NodeID)
	}
	built, err := rt.Target(tgtCfg)
	if err != nil {
		buildErr := fmt.Errorf("build execution target %s: %w", tgtCfg.ID, err)
		return tgtCfg, nil, classifyLaunchFailure(true, ErrorCodeMachineError, buildErr), buildErr
	}
	return tgtCfg, built, "", nil
}

// isMachineFailureOutcome reports whether a failed harness run on a cloud machine died with
// its sandbox (and is worth one retry on the recovered sandbox): a machine_disconnected /
// machine_unavailable / machine_error failure, a transport failure that classifies as one, or
// any failure while the machine's node is gone. Billing, gateway, permission, context-length
// and missing-session failures never are.
func isMachineFailureOutcome(code, msg string, nodeGone bool) bool {
	code, msg = strings.TrimSpace(code), strings.TrimSpace(msg)
	if msg == "" {
		return false
	}
	lc := strings.ToLower(code)
	if strings.HasPrefix(lc, "machine_") {
		return lc == "machine_disconnected" || lc == "machine_unavailable" || lc == ErrorCodeMachineError
	}
	if lc == harness.BypassPermissionsErrorCode || harness.IsBypassPermissionsFailure(msg) ||
		isBillingErrorCode(code) || isOfficialBillingErrorText(msg) || isMissingProviderSessionError(msg) ||
		isContextLengthFailure(code, msg) || isPreservedNonGatewayCode(code) || isLLMOrGatewayFailure(code, msg) {
		return false
	}
	return isMachineRuntimeFailure(code, msg) || nodeGone
}

// machineNodeGone reports whether the turn's machine node is currently not connected.
func (c *Coordinator) machineNodeGone(nodeID string) bool {
	if strings.TrimSpace(nodeID) == "" {
		return false
	}
	_, ok := c.resolveNode(nodeID)
	return !ok
}

// machineRetryEligible reports whether a finished harness run gets the one mid-turn retry on
// a recovered sandbox.
func (c *Coordinator) machineRetryEligible(turnCtx context.Context, m *managedTurn, runner harness.Runner,
	makeCallbacks func(bool) harness.Callbacks, outcome *harness.TurnOutcome) bool {
	if runner == nil || makeCallbacks == nil || outcome == nil || outcome.Cancelled || turnCtx.Err() != nil ||
		m.shutdown.Load() || m.machineRetries > 0 {
		return false
	}
	c.mu.RLock()
	cloud, nodeID := m.isCloudMachine, m.machineNodeID
	c.mu.RUnlock()
	if !cloud {
		return false
	}
	m.gwErrMu.Lock()
	gw := m.gwErrCode
	m.gwErrMu.Unlock()
	if gw != "" {
		return false
	}
	return isMachineFailureOutcome(outcome.ErrorCode, outcome.ErrorMessage, c.machineNodeGone(nodeID))
}

// retryOnRecoveredMachine waits for the turn's sandbox to be recovered and runs the turn once
// more on it: the same request when nothing visible was produced yet, else a continuation
// request. It returns the run's outcome, the execution target and request it used, and
// whether it was a continuation. When recovery fails the turn fails with the gate's code
// (machine_crash_loop when the breaker stopped the sandbox).
func (c *Coordinator) retryOnRecoveredMachine(
	turnCtx context.Context,
	m *managedTurn,
	runner harness.Runner,
	makeCallbacks func(suppressMissingSessionErr bool) harness.Callbacks,
	thread protocol.Thread,
	turnRecord protocol.TurnRecord,
	execTarget target.ExecutionTarget,
	turnReq harness.TurnRequest,
	outcome *harness.TurnOutcome,
) (*harness.TurnOutcome, target.ExecutionTarget, harness.TurnRequest, bool) {
	m.machineRetries++
	ctx := context.Background()
	norm := m.normalizer
	log.Printf("turn %s (thread %s): cloud machine failed mid-turn (%s: %s); recovering the sandbox and retrying once",
		turnRecord.ID, thread.ID, outcome.ErrorCode, firstLine(outcome.ErrorMessage))

	hadOutput := norm.HasVisibleOutput()
	norm.settleForMachineRestart(ctx)
	_, _ = norm.Emit(ctx, protocol.StreamEvent{
		Type: "machine_status", TurnID: turnRecord.ID, Status: "recovering", Message: MachineRecoveringMessage,
	})

	recoverStart := time.Now()
	fresh, err := c.recoverMachineTarget(turnCtx, m, thread, turnRecord.ID)
	m.res.addSpan("machine.recover", recoverStart, err, map[string]any{"targetId": thread.TargetID, "hadOutput": hadOutput})
	if err != nil {
		if turnCtx.Err() != nil {
			return &harness.TurnOutcome{Cancelled: true, SessionID: outcome.SessionID}, execTarget, turnReq, false
		}
		log.Printf("turn %s (thread %s): sandbox recovery failed: %v", turnRecord.ID, thread.ID, err)
		failed := *outcome
		failed.ErrorCode, failed.ErrorMessage = machineGateErrorCode(err), err.Error()
		return &failed, execTarget, turnReq, false
	}

	req, continued := turnReq, false
	if hadOutput {
		req, continued = continuationRequest(turnReq, c.latestSessionID(ctx, thread.ID, outcome, turnReq.ProviderSessionID)), true
	}
	_, _ = norm.Emit(ctx, protocol.StreamEvent{
		Type: "machine_status", TurnID: turnRecord.ID, Status: "ready", Message: MachineContinuingMessage,
	})
	startedAt := time.Now()
	active, err := runner.StartTurn(turnCtx, fresh, req, makeCallbacks(strings.TrimSpace(req.ProviderSessionID) != ""))
	m.res.addSpan("harness.restart", startedAt, err, map[string]any{"continuation": continued})
	if err != nil {
		if turnCtx.Err() != nil {
			return &harness.TurnOutcome{Cancelled: true, SessionID: outcome.SessionID}, fresh, req, continued
		}
		startErr := fmt.Errorf("restart harness turn: %w", err)
		return &harness.TurnOutcome{
			ErrorCode: classifyLaunchFailure(true, "start_turn_failed", startErr), ErrorMessage: startErr.Error(), SessionID: outcome.SessionID,
		}, fresh, req, continued
	}
	c.mu.Lock()
	m.active = active
	c.mu.Unlock()
	if turnCtx.Err() != nil {
		_ = active.Cancel(ctx)
	}
	next, waitErr := active.Wait()
	if next == nil {
		next = &harness.TurnOutcome{}
		if waitErr != nil {
			next.ErrorCode = "wait_error"
			next.ErrorMessage = waitErr.Error()
		}
	}
	// A second sandbox failure ends the turn as machine_disconnected (there is no second retry).
	c.mu.RLock()
	nodeID := m.machineNodeID
	c.mu.RUnlock()
	if !next.Cancelled && next.ErrorMessage != "" && !strings.HasPrefix(strings.ToLower(next.ErrorCode), "machine_") &&
		isMachineFailureOutcome(next.ErrorCode, next.ErrorMessage, c.machineNodeGone(nodeID)) {
		next.ErrorCode = "machine_disconnected"
	}
	return next, fresh, req, continued
}

// recoverMachineTarget waits for the turn's machine to be ready again (EnsureReady with the
// same turn id joins the recover flight and takes a fresh run lease, which replaces the turn's
// old one) and builds a fresh execution target on it, like launchTurn.
func (c *Coordinator) recoverMachineTarget(ctx context.Context, m *managedTurn, thread protocol.Thread, turnID string) (target.ExecutionTarget, error) {
	// The status line keeps its "Sandbox restarted, recovering…" headline while the wake
	// stages show as its detail; a failure still reads as a failure.
	emit := machineProgress(m.normalizer, turnID)
	progress := func(stage, message string) {
		switch stage {
		case "failed":
			emit(stage, message)
		case "ready":
		default:
			emit("recovering", message)
		}
	}
	lease, err := c.gate().EnsureReady(ctx, thread.TargetID, thread.ID, turnID, progress)
	if err != nil && !errors.Is(err, machines.ErrNotMachine) {
		return nil, err
	}
	m.res.swapLease(ctx, lease)
	tgtCfg, err := c.store.GetTarget(ctx, thread.TargetID)
	if err != nil {
		return nil, fmt.Errorf("load execution target %s: %w", thread.TargetID, err)
	}
	tgtCfg, built, _, err := c.machineExecTarget(ctx, m.res, tgtCfg, thread.ID, turnID, progress)
	if err != nil {
		return nil, err
	}
	c.mu.Lock()
	m.machineNodeID = tgtCfg.NodeID
	c.mu.Unlock()
	_, _ = refreshMachineGitIdentity(ctx, built, thread)
	c.syncSkillsToMachine(ctx, built, thread)
	return built, nil
}

// latestSessionID is the native session the failed run left behind (it may have started or
// forked one), so the continuation resumes it.
func (c *Coordinator) latestSessionID(ctx context.Context, threadID string, outcome *harness.TurnOutcome, fallback string) string {
	if outcome != nil {
		if s := strings.TrimSpace(outcome.SessionID); s != "" {
			return s
		}
	}
	if t, err := c.store.GetThread(ctx, threadID); err == nil {
		if s := strings.TrimSpace(t.HarnessSessionID); s != "" {
			return s
		}
	}
	return fallback
}

// continuationRequest is req turned into "continue where you stopped" after a sandbox restart:
// it resumes the latest session (whole, not forked), sends no attachments again and tells the
// agent what the restart may have lost.
func continuationRequest(req harness.TurnRequest, sessionID string) harness.TurnRequest {
	out := req
	out.Prompt = MachineContinuePrompt
	out.Attachments = nil
	out.ProviderSessionID = sessionID
	out.ResumeSessionAt = ""
	out.ForkSession = false
	out.SystemInstructions = strings.TrimSpace(strings.TrimSpace(req.SystemInstructions) + "\n\n" + sandboxRestartedNote)
	return out
}

// settleForMachineRestart closes what the dead harness run left open before the turn
// continues on the recovered sandbox: streaming text and thinking blocks end, running tool
// calls fail (their results are lost) and running tasks are interrupted.
func (n *Normalizer) settleForMachineRestart(ctx context.Context) {
	n.FlushDirty(ctx)
	type openTool struct{ blockID, callID string }
	var open []openTool
	n.mu.Lock()
	for _, blk := range n.blocks {
		if blk.Kind == protocol.BlockKindToolCall && blk.Status == string(protocol.ToolCallRunning) {
			open = append(open, openTool{blockID: blk.ID, callID: blk.CallID})
		}
	}
	n.mu.Unlock()
	now := time.Now().UTC().Format(time.RFC3339Nano)
	for _, t := range open {
		_, _ = n.Emit(ctx, protocol.StreamEvent{
			Type: "tool_call_completed", TurnID: n.turnID, BlockID: t.blockID, CallID: t.callID,
			Status: string(protocol.ToolCallError), Error: interruptedToolError, CompletedAt: now,
		})
	}
	n.InterruptOpenTasks(ctx)
}
