package turn

import (
	"context"
	"errors"
	"fmt"
	"log"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/errkind"
	"github.com/SnowingFox/ton618/server/internal/harness"
	"github.com/SnowingFox/ton618/server/internal/hiddentoken"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/target"
	"github.com/SnowingFox/ton618/server/internal/textcut"
)

// StartTurn validates and launches a new turn on threadID, returning the created TurnRecord immediately
// while streaming harness events asynchronously.
//
// Only fail-fast work runs on the request path: input validation, loading the thread and target,
// reserving the per-thread slot, persisting the TurnRecord and emitting turn_started. Slow work
// (worktree setup, route resolution, MCP config, the `ton` CLI probe, the captain fleet snapshot,
// the harness process start and title generation) runs in launchTurn; its failures end the turn
// with turn_failed and release the slot.
func (c *Coordinator) StartTurn(ctx context.Context, threadID string, input StartTurnInput) (protocol.TurnRecord, error) {
	return c.startTurn(ctx, threadID, input, nil, nil)
}

// startTurn is StartTurn. The queue passes the slot it reserved and the ids of the messages the turn
// is made of. While turns are held, or paused (PausedError), it returns db.ErrTurnsHeld, and ErrNeedsPerson when the route refuses its cause
// (StartOrHold stores the message for both).
func (c *Coordinator) startTurn(ctx context.Context, threadID string, input StartTurnInput, reserved *managedTurn, queued []string) (protocol.TurnRecord, error) {
	input = input.withoutTokens()
	if strings.TrimSpace(input.Message) == "" && len(input.Attachments) == 0 {
		return protocol.TurnRecord{}, ErrMessageRequired
	}
	if err := harness.ValidateAttachments(input.Attachments); err != nil {
		return protocol.TurnRecord{}, fmt.Errorf("%w: %w", ErrInvalidInput, err)
	}

	thread, err := c.store.GetThread(ctx, threadID)
	if err != nil {
		return protocol.TurnRecord{}, err
	}
	if err := c.checkSenderDevice(ctx, thread, input); err != nil {
		return protocol.TurnRecord{}, err
	}
	if !input.AutoWake && (thread.IsCaptain || thread.IntegrationBotID != "") && c.crewWaker != nil {
		c.crewWaker.ResetBot(thread.ID)
	}

	if p := c.peerProxy(); p != nil && p.ActiveTurnID(threadID) != "" {
		return protocol.TurnRecord{}, ErrTurnAlreadyActive
	}

	// Integration threads act as their sender (TON-134); wakes reuse last sender.
	if strings.TrimSpace(input.UserID) == "" && thread.IntegrationBotID != "" && !thread.IsCaptain {
		input.UserID = c.lastIntegrationSender(ctx, thread.ID)
	}
	if protocol.IsWorkstream(thread) {
		// Only members run turns here.
		if uid := strings.TrimSpace(input.UserID); uid != "" && !protocol.IsWorkstreamMember(thread, uid) {
			return protocol.TurnRecord{}, ErrWorkstreamNotMember
		}
		// Nobody is behind it (the clock, a budget): it is the room's own, so its creator's. Not that of whoever wrote
		// last, who has nothing to do with it (TON-499).
		if strings.TrimSpace(input.UserID) == "" {
			if input.UserID = strings.TrimSpace(thread.CreatedByUserID); input.UserID == "" {
				return protocol.TurnRecord{}, ErrWorkstreamNoSender
			}
			if err := c.checkSenderDevice(ctx, thread, input); err != nil {
				return protocol.TurnRecord{}, err
			}
		}
	}
	needsPerson := c.routeNeedsPerson(ctx, thread, input)
	if by := strings.TrimSpace(input.CausedBy); needsPerson && (by == "" || by != TurnActingUser(thread, input.UserID)) {
		return protocol.TurnRecord{}, ErrNeedsPerson
	}
	// `@captain:ton618` typed by hand gets the same "Mentioned:" line as a picked one (TON-186),
	// resolved as the user the turn acts for.
	input.Attachments = c.withTypedMentions(ctx, thread, input.UserID, input.Message, input.Attachments)

	if len(queued) == 0 {
		if wait, err := c.mustWait(ctx, threadID); err != nil {
			return protocol.TurnRecord{}, err
		} else if wait {
			return protocol.TurnRecord{}, db.ErrTurnsHeld
		}
	}

	// Reserve the single active-turn slot atomically before touching external processes.
	turnCtx, cancelTurn := context.WithCancel(context.Background())
	placeholder := &managedTurn{
		threadID:       threadID,
		parentThreadID: strings.TrimSpace(thread.ParentThreadID),
		cancelCtx:      cancelTurn,
		startedAt:      time.Now(),
		actingUser:     TurnActingUser(thread, input.UserID),
		causedBy:       strings.TrimSpace(input.CausedBy),
		cause:          input.Cause().Checked(),
		needsPerson:    needsPerson,
		done:           make(chan struct{}),
		launched:       make(chan struct{}),
		opened:         make(chan struct{}),
	}
	c.mu.Lock()
	if c.isRetiringLocked(threadID, placeholder.parentThreadID) {
		c.mu.Unlock()
		cancelTurn()
		return protocol.TurnRecord{}, ErrThreadRetiring
	}
	if reserved != nil {
		if c.active[threadID] != reserved {
			c.mu.Unlock()
			cancelTurn()
			return protocol.TurnRecord{}, ErrTurnAlreadyActive
		}
		c.active[threadID] = placeholder
	} else {
		if _, exists := c.active[threadID]; exists {
			c.mu.Unlock()
			cancelTurn()
			return protocol.TurnRecord{}, ErrTurnAlreadyActive
		}
		c.active[threadID] = placeholder
	}
	c.mu.Unlock()

	releaseOnErr := true
	defer func() {
		if releaseOnErr {
			cancelTurn()
			if reserved != nil {
				c.mu.Lock()
				if c.active[threadID] == placeholder {
					c.active[threadID] = reserved
				}
				c.mu.Unlock()
				placeholder.markLaunched()
				close(placeholder.done)
				return
			}
			c.releaseSlot(placeholder)
		}
	}()

	// A side thread (TON-163) keeps its parent's harness and never enters plan mode: it is
	// read-only already (launchTurn forces the harness's read-only mode).
	isSide := strings.TrimSpace(thread.ParentThreadID) != ""
	threadDirty := false
	if isSide {
		if input.Harness != "" && input.Harness != thread.Harness {
			return protocol.TurnRecord{}, ErrSideThreadHarnessLocked
		}
		input.Harness = ""
		input.PlanMode = nil
		thread.PlanMode = false
		// It runs where its parent runs now (the parent may have moved to a worktree, Cloud, or
		// another machine since): same target, project, working directory, branch and worktree.
		// On a device, a branch the parent has no worktree for yet is not created here; in the
		// cloud, the branch is kept so a cold-start uses the parent's branch.
		parent, _, pErr := c.cloudSandboxOwner(ctx, thread)
		if pErr != nil {
			return protocol.TurnRecord{}, pErr
		}
		branch := parent.Branch
		if !isCloudThreadTarget(parent) && strings.TrimSpace(parent.WorktreePath) == "" {
			branch = ""
		}
		targetChanged := thread.TargetID != parent.TargetID
		if targetChanged || thread.ProjectID != parent.ProjectID || thread.Cwd != parent.Cwd ||
			thread.WorktreePath != parent.WorktreePath || thread.Branch != branch || thread.Harness != parent.Harness {
			thread.TargetID, thread.ProjectID, thread.Cwd = parent.TargetID, parent.ProjectID, parent.Cwd
			thread.WorktreePath, thread.Branch = parent.WorktreePath, branch
			if targetChanged || thread.Harness != parent.Harness {
				thread.Harness = parent.Harness
				thread.HarnessSessionID = ""
				thread.ResumeSessionAt = ""
			}
			threadDirty = true
			// The parent moved: its new device must be usable by the sender too (TON-120).
			if err := c.checkSenderDevice(ctx, thread, input); err != nil {
				return protocol.TurnRecord{}, err
			}
		}
	}

	// Apply per-turn overrides onto the thread configuration if provided.
	if input.Harness != "" && input.Harness != thread.Harness {
		thread.Harness = input.Harness
		// Switching harness invalidates the previous provider-specific session ID.
		thread.HarnessSessionID = ""
		threadDirty = true
	}
	if input.ModelKey != "" && input.ModelKey != thread.ModelKey {
		thread.ModelKey = input.ModelKey
		threadDirty = true
	}
	if input.RouteID != "" && input.RouteID != thread.RouteID {
		thread.RouteID = input.RouteID
		threadDirty = true
	}
	if input.Effort != "" && input.Effort != thread.Effort {
		thread.Effort = input.Effort
		threadDirty = true
	}
	if input.FastMode != nil && *input.FastMode != thread.FastMode {
		thread.FastMode = *input.FastMode
		threadDirty = true
	}
	if input.PlanMode != nil && *input.PlanMode != thread.PlanMode {
		thread.PlanMode = *input.PlanMode
		threadDirty = true
	}
	if input.replaces != nil && input.replaces.TurnIndex <= 1 && thread.HarnessSessionID != "" {
		thread.HarnessSessionID = "" // nothing is left to go on with, as after an edit of the first message
		threadDirty = true
	}
	// Ton618 strictly uses bypassPermissions for all execution turns.
	if thread.PermissionMode != "bypassPermissions" {
		thread.PermissionMode = "bypassPermissions"
		threadDirty = true
	}
	shouldAutoTitle := !thread.IsCaptain && (thread.TitleSource == "" || thread.TitleSource == "default") && (thread.Title == "" || thread.Title == "New Thread")

	// Resolve ExecutionTarget + NodeRuntime (in-memory / one DB read; fails fast when offline).
	// Managed cloud machines may be asleep (their node is offline until woken), so for them the
	// node is resolved in launchTurn after the machine gate has woken the machine.
	tgtCfg, err := c.store.GetTarget(ctx, thread.TargetID)
	if err != nil {
		return protocol.TurnRecord{}, fmt.Errorf("load execution target %s: %w", thread.TargetID, err)
	}
	var execTarget target.ExecutionTarget
	if isCloudTarget(tgtCfg) {
		// Cloud (TON-203): the sandbox (and its node) is started or resumed in launchTurn.
		if svc, _ := c.cloudService(); cloudOff(svc, thread.CreatedByUserID, TurnActingUser(thread, input.UserID)) {
			return protocol.TurnRecord{}, fmt.Errorf("Cloud is not enabled on this server")
		}
	} else if tgtCfg.MachineID == "" {
		rt, nerr := c.resolveThreadNode(ctx, thread, tgtCfg.NodeID)
		if errors.Is(nerr, ErrNodeNotAllowed) {
			return protocol.TurnRecord{}, nerr
		}
		if nerr != nil && !c.expectsDevice(ctx, thread, tgtCfg.NodeID) {
			return protocol.TurnRecord{}, fmt.Errorf("node %s %w", tgtCfg.NodeID, ErrComputerOffline)
		}
		if nerr == nil { // else launchTurn waits for it
			if execTarget, err = rt.Target(tgtCfg); err != nil {
				return protocol.TurnRecord{}, fmt.Errorf("build execution target %s: %w", tgtCfg.ID, err)
			}
		}
	}
	runner := c.registry.GetOrDefault(thread.Harness)
	if runner == nil {
		return protocol.TurnRecord{}, fmt.Errorf("no runner registered for harness %q", thread.Harness)
	}

	pause, onCredits, err := c.workPause(ctx, thread, isCloudTarget(tgtCfg), placeholder.actingUser)
	if err != nil {
		return protocol.TurnRecord{}, fmt.Errorf("read the credits of the workspace: %w", err)
	}
	if pause != nil {
		return protocol.TurnRecord{}, &PausedError{Pause: *pause}
	}

	// The turn, the messages it is made of and the thread's settings are stored together, or none is.
	thread.Status = protocol.ThreadStatusRunning
	var settings *protocol.Thread
	if threadDirty {
		settings = &thread
	}
	next := protocol.TurnRecord{
		ID:             uuid.NewString(),
		ThreadID:       thread.ID,
		UserID:         input.UserID,
		CausedBy:       placeholder.cause.By,
		CausedVia:      placeholder.cause.Via,
		CausedDirectly: placeholder.cause.Directly,
		UserMessage:    input.Message,
		Attachments:    input.Attachments,
		Source:         input.Source,
		Intent:         input.Intent,
		ReplyTo:        cloneTurnReplyRef(input.ReplyTo),
		Harness:        thread.Harness,
		ModelKey:       thread.ModelKey,
		RouteID:        thread.RouteID,
		Effort:         thread.Effort,
		FastMode:       thread.FastMode,
		PlanMode:       thread.PlanMode,
		Status:         protocol.TurnStatusRunning,
		OnCredits:      onCredits,
	}
	if input.replaces != nil {
		next.Replaces, next.ReplacesWork = input.replaces.ID, input.dropWork
	}
	turnRecord, err := c.store.StartThreadTurn(ctx, next, queued, settings)
	ctx = context.WithoutCancel(ctx) // from here on the turn may be stored, and then it runs, whoever leaves
	if errors.Is(err, db.ErrCommitUnknown) {
		turnRecord, err = c.startedTurn(ctx, placeholder, next, err)
	}
	if err != nil {
		return protocol.TurnRecord{}, fmt.Errorf("create turn record: %w", err)
	}

	// The provider name is refined from the resolved route before the harness emits usage.
	norm := NewNormalizer(c.store, c.broadcaster, thread, turnRecord.ID, tgtCfg.NodeID, string(thread.Harness))
	norm.actingUser = placeholder.actingUser
	c.mu.Lock()
	placeholder.turnID, placeholder.turnIndex = turnRecord.ID, turnRecord.TurnIndex
	planKind, _, _ := protocol.ParseComputerRoute(thread.RouteID)
	placeholder.chatGPTPlan = planKind == "chatgpt"
	placeholder.planMode = turnRecord.PlanMode
	placeholder.normalizer = norm
	placeholder.runNode = tgtCfg.NodeID
	placeholder.storesMessages.Store(isCloudTarget(tgtCfg) || c.asksDevice(tgtCfg))
	c.mu.Unlock()
	c.cfgMu.RLock()
	onStart := c.onTurnStarted
	c.cfgMu.RUnlock()
	if onStart != nil {
		onStart(thread.ID, turnRecord.ID)
	}

	fastMode := thread.FastMode
	planMode := thread.PlanMode
	_, _ = norm.Emit(ctx, protocol.StreamEvent{
		Type:         "turn_started",
		TurnID:       turnRecord.ID,
		Harness:      thread.Harness,
		ModelKey:     thread.ModelKey,
		RouteID:      thread.RouteID,
		Effort:       thread.Effort,
		FastMode:     &fastMode,
		PlanMode:     &planMode,
		UserMessage:  input.Message,
		StartedAt:    turnRecord.StartedAt,
		Source:       input.Source,
		Intent:       turnRecord.Intent,
		ReplyTo:      cloneTurnReplyRef(turnRecord.ReplyTo),
		SenderUserID: workstreamSender(thread, input.UserID),
	})
	c.broadcastThreadSnapshot(ctx, thread.ID)

	releaseOnErr = false
	go c.launchTurn(turnCtx, turnLaunch{
		m:               placeholder,
		thread:          thread,
		turnRecord:      turnRecord,
		input:           input,
		tgtCfg:          tgtCfg,
		execTarget:      execTarget,
		runner:          runner,
		norm:            norm,
		shouldAutoTitle: shouldAutoTitle,
	})

	return turnRecord, nil
}

// startedTurnStore is the optional Store extension (satisfied by *db.DB) that knows whether a turn was stored.
type startedTurnStore interface {
	StartedTurn(ctx context.Context, threadID, turnID string) (protocol.TurnRecord, error)
}

// startedTurn finds out whether a turn was stored although the answer to its commit was lost. A stored turn
// counts as running and its messages have left the queue, so without this nobody would run it (TON-414). It
// waits until the database answers. If this server stops first, the next one ends the turn as interrupted.
func (c *Coordinator) startedTurn(ctx context.Context, m *managedTurn, next protocol.TurnRecord, lost error) (protocol.TurnRecord, error) {
	s, ok := c.store.(startedTurnStore)
	if !ok {
		return protocol.TurnRecord{}, lost
	}
	log.Printf("turn %s (thread %s): the connection broke while it was stored: %s", next.ID, next.ThreadID, errkind.Of(lost))
	for {
		tryCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
		stored, err := s.StartedTurn(tryCtx, next.ThreadID, next.ID)
		cancel()
		if err == nil && stored.Status == protocol.TurnStatusRunning {
			return stored, nil
		}
		if err == nil || errors.Is(err, db.ErrNotFound) || m.shutdown.Load() { // ended by another server, or undone
			return protocol.TurnRecord{}, lost
		}
		time.Sleep(heldGap / 4)
	}
}

// dropMainCheckoutWorktree clears a worktreePath that points at the repository's main
// checkout. Older builds stored the main checkout as a "worktree" when a thread's branch was
// already checked out there; the sidebar then offered to remove it and git refused. The main
// checkout is the thread's plain cwd, so it moves there and the row is repaired once.
func (c *Coordinator) dropMainCheckoutWorktree(ctx context.Context, thread protocol.Thread, execTarget target.ExecutionTarget) protocol.Thread {
	wp := strings.TrimSpace(thread.WorktreePath)
	if wp == "" || execTarget == nil {
		return thread
	}
	headCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	head, err := target.Git(execTarget).GitHead(headCtx, wp)
	cancel()
	if err != nil || !head.IsRepo || head.IsWorktree {
		return thread
	}
	thread.Cwd = head.WorktreeRoot
	thread.WorktreePath = ""
	if latest, err := c.store.GetThread(ctx, thread.ID); err == nil && strings.TrimSpace(latest.WorktreePath) == wp {
		latest.Cwd = head.WorktreeRoot
		latest.WorktreePath = ""
		if updated, err := c.store.UpdateThread(ctx, latest); err == nil {
			thread.Cwd, thread.WorktreePath = updated.Cwd, updated.WorktreePath
			c.broadcastThreadSnapshot(ctx, thread.ID)
		}
	}
	return thread
}

func deriveThreadTitle(msg string) string {
	line := strings.TrimSpace(strings.Split(strings.ReplaceAll(hiddentoken.Hide(msg), "\r\n", "\n"), "\n")[0])
	if len(line) > 72 {
		return strings.TrimSpace(textcut.Start(line, 72)) + "..."
	}
	if line == "" {
		return "New Thread"
	}
	return line
}

func buildPromptWithAttachments(message string, attachments []protocol.TurnAttachment) string {
	if len(attachments) == 0 {
		return message
	}
	var sb strings.Builder
	sb.WriteString(message)
	sb.WriteString("\n\nAttached references:")
	for _, att := range attachments {
		if att.Path != "" {
			sb.WriteString(fmt.Sprintf("\n- [%s] %s (%s)", att.Kind, att.Name, att.Path))
		} else {
			sb.WriteString(fmt.Sprintf("\n- [%s] %s", att.Kind, att.Name))
		}
	}
	return sb.String()
}
