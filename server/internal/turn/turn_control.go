package turn

import (
	"context"
	"errors"
	"io"
	"log"
	"os"
	"strings"
	"syscall"
	"time"

	"github.com/google/uuid"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/errkind"
	"github.com/SnowingFox/ton618/server/internal/harness"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

const turnSettleWait = 3 * time.Second

type SendResult struct {
	Turn  *protocol.TurnRecord
	Steer *protocol.SteerReceipt
	// Queued: the message waits in the thread's queue and becomes a turn later (see SendOrSteer).
	Queued *protocol.QueuedMessage
}

// steerOrStart starts a turn, or, when a live turn on the thread can still accept input (e.g. a
// Claude Code session waiting on background subagents after an intermediate `result`), delivers
// the message to it as a steer. Steering never changes the thread's plan mode or other settings. A
// turn that is still launching (worktree, process start) is waited for briefly so the message
// steers it once it is live. The error is a threadBusy one when the active turn does not take the
// message and does not end in time.
func (c *Coordinator) steerOrStart(ctx context.Context, threadID string, input StartTurnInput) (SendResult, error) {
	// A steer reaches the live harness on the device just like a new turn (TON-120).
	if strings.TrimSpace(input.UserID) != "" && c.senderDeviceCheckFn() != nil {
		thread, err := c.store.GetThread(ctx, threadID)
		if err != nil {
			return SendResult{}, err
		}
		if err := c.checkSenderDevice(ctx, thread, input); err != nil {
			return SendResult{}, err
		}
	}
	// A live turn that acts as another user takes no input from this sender (TON-107).
	if err := c.checkTurnJoin(threadID, input.UserID, input.CausedBy); err != nil {
		return SendResult{}, err
	}
	input.Source = sendSource(ctx, input)
	input = input.withoutTokens()
	if isPlanInput(input) {
		input.Attachments = c.withTypedMentionsFor(ctx, threadID, input.UserID, input.Message, input.Attachments)
		return c.startPlanTurn(ctx, threadID, input)
	}
	steerCtx := withSteerSender(WithSteerReplyTo(WithSteerIntent(auth.WithCause(WithSender(ctx, input.UserID), input.CausedBy), input.Intent), input.ReplyTo), input)
	// Resolved here so a message queued while the turn prepares carries them too (TON-186).
	input.Attachments = c.withTypedMentionsFor(ctx, threadID, input.UserID, input.Message, input.Attachments)
	if receipt, ok, err := c.queueWhilePreparing(steerCtx, threadID, input.UserID, input.Message, input.Attachments, input.Source, input.Intent, input.ReplyTo); err != nil {
		return SendResult{}, err
	} else if ok {
		return SendResult{Steer: &receipt}, nil
	}
	for attempt := 0; attempt < 2; attempt++ {
		if runs, takesInput := c.lookForTurn(ctx, threadID); takesInput {
			receipt, err := c.SteerTurnFrom(steerCtx, threadID, input.Message, input.Attachments, input.Source)
			if err == nil {
				if !input.AutoWake && c.crewWaker != nil {
					c.crewWaker.ResetBot(threadID)
				}
				return SendResult{Steer: &receipt}, nil
			}
			if !errors.Is(err, ErrNoActiveTurn) {
				return SendResult{}, err
			}
			// The turn finished or closed its input meanwhile: fall through to a normal start.
			if waitErr := c.waitTurnSettled(ctx, threadID, turnSettleWait); waitErr != nil {
				if ctx.Err() != nil {
					return SendResult{}, ctx.Err()
				}
				return SendResult{}, ErrTurnAlreadyActive
			}
		} else if runs {
			if c.canQueue() && c.neverTakesInput(threadID) {
				return SendResult{}, ErrTurnAlreadyActive // nothing to wait for: its end starts the queue
			}
			// The active turn cannot accept steering input (its input stream has closed while
			// finishing): wait briefly for it to release the thread slot before starting a new
			// turn so follow-ups right at turn completion never hit spurious 409 (TON-283).
			if waitErr := c.waitTurnSettled(ctx, threadID, turnSettleWait); waitErr != nil {
				if ctx.Err() != nil {
					return SendResult{}, ctx.Err()
				}
				return SendResult{}, ErrTurnAlreadyActive
			}
		}
		res, err := c.StartOrHold(ctx, threadID, input)
		if err == nil {
			return res, nil
		}
		if errors.Is(err, ErrThreadRetiring) || !errors.Is(err, ErrTurnAlreadyActive) {
			return SendResult{}, err
		}
		// A concurrent POST /turns won the active slot; loop once so canSteer waits for
		// its launch and routes this message as a steer instead of returning 409 (unless that
		// turn acts as someone else).
		if gErr := c.checkTurnJoin(threadID, input.UserID, input.CausedBy); gErr != nil {
			return SendResult{}, gErr
		}
	}
	return SendResult{}, ErrTurnAlreadyActive
}

// canSteer reports whether threadID has a live harness turn that accepts steering input.
func (c *Coordinator) canSteer(ctx context.Context, threadID string) bool {
	_, takesInput := c.lookForTurn(ctx, threadID)
	return takesInput
}

// lookForTurn reports whether threadID has a turn, and whether that turn accepts steering input. Both come from one
// look: asked one after the other, a turn that starts in between seems to be one that is ending (TON-461).
func (c *Coordinator) lookForTurn(ctx context.Context, threadID string) (runs, takesInput bool) {
	m, active := c.liveTurn(ctx, threadID)
	if active == nil {
		if p := c.peerProxy(); p != nil && p.ActiveTurnID(threadID) != "" {
			return true, true
		}
		return m != nil, false
	}
	if _, ok := active.(harness.SteerableTurn); !ok {
		return true, false
	}
	if in, ok := active.(harness.InputStateReporter); ok && !in.AcceptsInput() {
		return true, false
	}
	return true, true
}

// CancelTurn gracefully stops the currently active turn on threadID. Its thread does not go on by itself after a
// restart either: dontContinue comes first, so a turn that starts by itself right now is found by cancelTurn.
// No turn found can also mean that a draining server has just cut it and let the thread go on: once more, then.
func (c *Coordinator) CancelTurn(ctx context.Context, threadID string) error {
	return c.stop(ctx, threadID, false)
}

// StopAll is CancelTurn for a thread that nobody goes on with, because it was deleted or its captain was: background
// subagents and shells of the turn end too.
func (c *Coordinator) StopAll(ctx context.Context, threadID string) error {
	return c.stop(ctx, threadID, true)
}

func (c *Coordinator) stop(ctx context.Context, threadID string, all bool) error {
	err := c.dontContinue(ctx, threadID)
	cancelErr := c.cancelTurn(ctx, threadID, all)
	if errors.Is(cancelErr, ErrNoActiveTurn) {
		err = c.dontContinue(ctx, threadID)
		cancelErr = c.cancelTurn(ctx, threadID, all)
	}
	if err != nil {
		return err // the turn is stopped, but nobody may believe that this is all
	}
	return cancelErr
}

func (c *Coordinator) cancelTurn(ctx context.Context, threadID string, all bool) error {
	c.mu.RLock()
	m, ok := c.active[threadID]
	c.mu.RUnlock()
	if !ok {
		if p := c.peerProxy(); p != nil && p.ActiveTurnID(threadID) != "" {
			if full, ok := p.(FullStopPeer); ok && all {
				return full.StopAll(ctx, threadID)
			}
			return p.CancelTurn(ctx, threadID)
		}
		return c.reconcileStuckThread(ctx, threadID)
	}
	return c.endTurn(ctx, m, all)
}

// endTurn stops exactly this turn, whatever runs in its thread now.
func (c *Coordinator) endTurn(ctx context.Context, m *managedTurn, all bool) error {
	c.mu.RLock()
	m.stopped.Store(true)
	active := m.active
	c.mu.RUnlock()
	// If background subagents or shells are running, interrupt only the main turn so
	// those background tasks keep running (matches Claude Code ESC behaviour). A device that is
	// away can't answer an interrupt: Stop then ends the whole turn at once (TON-374).
	if active != nil && !all && !m.device.waiting() {
		if interruptible, ok := active.(harness.InterruptibleTurn); ok {
			if keptAlive, err := interruptible.InterruptMain(ctx); err == nil && keptAlive {
				return nil
			}
		}
	}
	// A turn still launching observes the cancelled context and ends with turn_cancelled.
	m.cancelCtx()
	if active != nil {
		return active.Cancel(ctx)
	}
	return nil
}

// ReconcileStaleRunningThread cleans up a thread whose DB status is still `running` even though
// no live turn exists in this coordinator (emits task_completed + turn_cancelled + thread.updated).
func (c *Coordinator) ReconcileStaleRunningThread(ctx context.Context, threadID string) error {
	if c.IsTurnActive(threadID) {
		return nil
	}
	return c.reconcileStuckThread(ctx, threadID)
}

// reconcileStuckThread recovers a thread whose DB status is still active (running / awaiting_*)
// even though no live turn exists in memory. Returns ErrNoActiveTurn if the thread is already idle.
func (c *Coordinator) reconcileStuckThread(ctx context.Context, threadID string) error {
	if c.endUnwritten(threadID) {
		c.retryTurnEnds(ctx) // it is not stuck: its turn has ended, and that is not saved yet
		return nil
	}
	thread, err := c.store.GetThread(ctx, threadID)
	if err != nil {
		return ErrNoActiveTurn
	}
	switch thread.Status {
	case protocol.ThreadStatusRunning, protocol.ThreadStatusAwaitingApproval, protocol.ThreadStatusAwaitingQuestion:
	default:
		return ErrNoActiveTurn
	}
	// Whoever starts a turn takes the thread's slot first, and the turn has no id there until it is known to be
	// stored (TON-414). Looked at after the thread was read, so no start slips in between.
	c.mu.RLock()
	starting := c.active[threadID] != nil
	c.mu.RUnlock()
	if starting {
		return ErrNoActiveTurn // not stuck
	}

	now := time.Now().UTC().Format(time.RFC3339Nano)
	turnID := strings.TrimSpace(thread.LastTurnID)
	shouldCancelTurn := false
	if turnID != "" {
		existingTurn, getErr := c.store.GetTurn(ctx, turnID)
		shouldCancelTurn = getErr != nil || existingTurn.Status == protocol.TurnStatusRunning || existingTurn.Status == protocol.TurnStatusQueued
	}
	if shouldCancelTurn {
		if err := c.store.StoreUnstoredEvents(ctx, turnID); err != nil {
			log.Printf("turn %s: complete the blocks of a stale turn: %s", turnID, errkind.Of(err))
		}
		_, _ = c.store.UpdateTurnStatus(ctx, turnID, protocol.TurnStatusCancelled, "cancelled", "Cancelled stale turn", nil)
	}

	if blocks, listErr := c.store.ListBlocks(ctx, threadID); listErr == nil {
		for _, blk := range blocks {
			dirty := false
			var completedTaskEv *protocol.StreamEvent
			switch blk.Kind {
			case protocol.BlockKindTask:
				if blk.Task != nil && (blk.Task.Status == protocol.BackgroundTaskRunning || blk.Task.Status == protocol.BackgroundTaskWaiting) {
					blk.Task.Status = protocol.BackgroundTaskStopped
					blk.Task.LiveActivity = ""
					blk.Task.CompletedAt = now
					blk.Status = string(protocol.BackgroundTaskStopped)
					blk.CompletedAt = now
					blk.UpdatedAt = now
					dirty = true
					completedTaskEv = &protocol.StreamEvent{
						Type:        "task_completed",
						TurnID:      blk.TurnID,
						BlockID:     blk.ID,
						TaskID:      blk.Task.ID,
						CallID:      blk.Task.CallID,
						Status:      string(protocol.BackgroundTaskStopped),
						CompletedAt: now,
					}
				}
			case protocol.BlockKindToolCall:
				if blk.Status == string(protocol.ToolCallRunning) {
					blk.Status = string(protocol.ToolCallCancelled)
					blk.CompletedAt = now
					blk.UpdatedAt = now
					dirty = true
				}
			case protocol.BlockKindApproval:
				if blk.Status == string(protocol.ApprovalPending) {
					blk.Status = string(protocol.ApprovalExpired)
					blk.UpdatedAt = now
					dirty = true
				}
			case protocol.BlockKindQuestion:
				if blk.Status == string(protocol.QuestionPending) {
					blk.Status = string(protocol.QuestionSkipped)
					blk.UpdatedAt = now
					dirty = true
				}
			}
			if dirty {
				_, _ = c.store.UpsertBlock(ctx, blk)
				if completedTaskEv != nil {
					if rec, appErr := c.store.AppendEvent(ctx, threadID, blk.TurnID, completedTaskEv.Type, *completedTaskEv); appErr == nil && c.broadcaster != nil {
						c.broadcaster.BroadcastThreadEvent(rec)
					}
				}
			}
		}
	}

	if shouldCancelTurn && turnID != "" {
		ev := protocol.StreamEvent{
			Type:        "turn_cancelled",
			TurnID:      turnID,
			Reason:      "cancelled",
			CompletedAt: now,
		}
		if rec, appErr := c.store.AppendEvent(ctx, threadID, turnID, ev.Type, ev); appErr == nil && c.broadcaster != nil {
			c.broadcaster.BroadcastThreadEvent(rec)
		}
	}
	_ = c.store.UpdateThreadStatus(ctx, threadID, protocol.ThreadStatusIdle)
	c.broadcastThreadSnapshot(ctx, threadID)
	return nil
}

// StopTask stops an individual background task / subagent / monitor on threadID,
// forwarding a stop request to the active harness when supported and persisting a
// `task_completed` event with status `"stopped"`.
func (c *Coordinator) StopTask(ctx context.Context, threadID, taskID string) error {
	taskID = strings.TrimSpace(taskID)
	if taskID == "" {
		return errors.New("taskId is required")
	}

	c.mu.RLock()
	m, hasActive := c.active[threadID]
	var activeTurnID string
	var norm *Normalizer
	if hasActive && m != nil {
		activeTurnID, norm = m.turnID, m.normalizer
	}
	c.mu.RUnlock()

	if hasActive && m != nil {
		if active := c.harnessTurn(m); active != nil {
			if stopper, ok := active.(harness.TaskStopper); ok {
				_ = stopper.StopTask(ctx, taskID)
			}
		}
		if norm != nil {
			_, err := norm.Emit(ctx, protocol.StreamEvent{
				Type:        "task_completed",
				TurnID:      activeTurnID,
				BlockID:     "task-" + taskID,
				TaskID:      taskID,
				Status:      string(protocol.BackgroundTaskStopped),
				Summary:     "Stopped by user",
				CompletedAt: time.Now().UTC().Format(time.RFC3339Nano),
			})
			return err
		}
	} else if p := c.peerProxy(); p != nil && p.ActiveTurnID(threadID) != "" {
		return p.StopTask(ctx, threadID, taskID)
	}

	// No active turn: update any persisted running task block directly and emit task_completed.
	blocks, err := c.store.ListBlocks(ctx, threadID)
	if err != nil {
		return err
	}
	for _, blk := range blocks {
		if blk.Kind != protocol.BlockKindTask || blk.Task == nil {
			continue
		}
		if blk.Task.ID != taskID && blk.ID != "task-"+taskID && blk.ID != taskID {
			continue
		}
		now := time.Now().UTC().Format(time.RFC3339Nano)
		blk.Task.Status = protocol.BackgroundTaskStopped
		blk.Task.LiveActivity = ""
		blk.Task.CompletedAt = now
		if blk.Task.Summary == "" {
			blk.Task.Summary = "Stopped by user"
		}
		blk.Status = string(protocol.BackgroundTaskStopped)
		blk.CompletedAt = now
		blk.UpdatedAt = now
		if _, err := c.store.UpsertBlock(ctx, blk); err != nil {
			return err
		}
		ev := protocol.StreamEvent{
			Type:        "task_completed",
			TurnID:      blk.TurnID,
			BlockID:     blk.ID,
			TaskID:      blk.Task.ID,
			CallID:      blk.Task.CallID,
			Status:      string(protocol.BackgroundTaskStopped),
			Summary:     blk.Task.Summary,
			CompletedAt: now,
		}
		rec, err := c.store.AppendEvent(ctx, threadID, blk.TurnID, ev.Type, ev)
		if err != nil {
			return err
		}
		if c.broadcaster != nil {
			c.broadcaster.BroadcastThreadEvent(rec)
		}
		return nil
	}

	return ErrTaskNotFound
}

// SteerTurn injects follow-up guidance into an active turn (compat helper for WS `turn.steer`).
func (c *Coordinator) SteerTurn(ctx context.Context, threadID, text string) error {
	_, err := c.SteerTurnWithAttachments(ctx, threadID, text, nil)
	return err
}

func isClosedInputErr(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, harness.ErrTurnClosing) ||
		errors.Is(err, os.ErrClosed) ||
		errors.Is(err, io.ErrClosedPipe) ||
		errors.Is(err, syscall.EPIPE) {
		return true
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "stdin closed") ||
		strings.Contains(msg, "broken pipe") ||
		strings.Contains(msg, "file already closed")
}

// SteerTurnWithAttachments injects a mid-turn steering message with optional image/file attachments,
// returning a SteerReceipt {steerId, turnId, status}. Harnesses supporting deferred consumption
// (Claude Code, OpenCode) emit `turn_steered` with `steerId` when the harness actually consumes the message;
// simpler harnesses fall back to immediate delivery.
func (c *Coordinator) SteerTurnWithAttachments(ctx context.Context, threadID, text string, attachments []protocol.TurnAttachment) (protocol.SteerReceipt, error) {
	return c.SteerTurnFrom(ctx, threadID, text, attachments, SteerSourceFrom(ctx))
}

// SteerTurnFrom is SteerTurnWithAttachments with the steer's sender recorded (nil = the owner),
// so its steer block shows who sent it. A steer forwarded to a draining older server keeps its
// text header but loses the structured source; the UI falls back to parsing that header.
func (c *Coordinator) SteerTurnFrom(ctx context.Context, threadID, text string, attachments []protocol.TurnAttachment, source *protocol.MessageSource) (protocol.SteerReceipt, error) {
	text = harness.MessageText(text)
	if text == "" && len(attachments) == 0 {
		return protocol.SteerReceipt{}, errors.New("steer text is required")
	}
	if err := harness.ValidateAttachments(attachments); err != nil {
		return protocol.SteerReceipt{}, err
	}
	// Steers run inside the live turn, with its user's route and token (TON-107).
	sender := SenderFrom(ctx)
	if err := c.checkTurnJoin(threadID, sender, auth.CauseFrom(ctx)); err != nil {
		return protocol.SteerReceipt{}, err
	}
	attachments = c.withTypedMentionsFor(ctx, threadID, sender, text, attachments)
	intent := SteerIntentFrom(ctx)
	replyTo := SteerReplyToFrom(ctx)
	person := steerFromPerson(ctx, source)
	if receipt, ok, err := c.queueWhilePreparing(ctx, threadID, sender, text, attachments, source, intent, replyTo); err != nil {
		return protocol.SteerReceipt{}, err
	} else if ok {
		return receipt, nil
	}
	replyPrefix := ""
	promptText := text
	if !harness.IsSlashCommand(text) {
		replyPrefix = formatReplyPromptPrefix(replyTo)
		if replyPrefix != "" {
			promptText = replyPrefix + text
		}
	}
	m, active := c.liveTurn(ctx, threadID)
	if m != nil && (!inputAllowed(m.actingUser, sender) || !m.causeJoins(auth.CauseFrom(ctx))) {
		return protocol.SteerReceipt{}, ErrTurnOwnerOnly // another member's turn started meanwhile
	}
	if active == nil {
		if p := c.peerProxy(); p != nil && p.ActiveTurnID(threadID) != "" {
			// The turn lives on a draining older server process (hot reload). It may predate
			// uploaded attachments and would base64-decode a blob reference, so send it the image
			// bytes inline (TON-87).
			peerAtts, cleanupPeer, err := c.hydrateForThread(ctx, threadID, sender, nil, attachments)
			if err != nil {
				cleanupPeer(context.Background())
				return protocol.SteerReceipt{}, err
			}
			defer cleanupPeer(context.Background())
			return p.SteerTurn(WithSteerSource(ctx, source, person), threadID, promptText, peerAtts)
		}
		return protocol.SteerReceipt{}, ErrNoActiveTurn
	}

	steerID := uuid.NewString()
	// Record before handing it to the harness: it may consume the steer and emit turn_steered
	// before SteerWithOptions returns. Roll back if steering fails before the harness accepts it.
	m.rememberSteerSource(steerID, source)
	m.rememberSteerIntent(steerID, intent)
	m.rememberSteerReplyTo(steerID, replyTo, replyPrefix)
	m.rememberSteerPerson(steerID, person)
	steerAccepted := false
	defer func() {
		if !steerAccepted {
			m.forgetSteerSource(steerID, source)
			m.forgetSteerPerson(steerID)
		}
	}()
	if steerable, ok := active.(harness.SteerableTurn); ok {
		harnessAtts := attachments
		var cleanupSteerAtts func(context.Context)
		if len(attachments) > 0 {
			c.mu.RLock()
			execTgt := m.execTarget
			c.mu.RUnlock()
			hydrated, cleanup, hErr := c.hydrateForThread(ctx, threadID, sender, execTgt, attachments)
			if hErr != nil {
				cleanup(context.Background())
				return protocol.SteerReceipt{}, hErr
			}
			harnessAtts = hydrated
			cleanupSteerAtts = cleanup
		}
		receipt, err := steerable.SteerWithOptions(ctx, harness.SteerInput{
			SteerID:     steerID,
			Text:        promptText,
			Attachments: harnessAtts,
			FromPerson:  sentByPerson(source),
			Origin:      steerOrigin(source, person, sender, text),
		})
		unknown := errors.Is(err, harness.ErrInputUnknown) // it may still arrive: keep what belongs to it
		if err != nil && !unknown {
			if cleanupSteerAtts != nil {
				cleanupSteerAtts(context.Background())
			}
			if isClosedInputErr(err) {
				return protocol.SteerReceipt{}, ErrNoActiveTurn
			}
			return protocol.SteerReceipt{}, err
		}
		if cleanupSteerAtts != nil {
			c.mu.RLock()
			res := m.res
			c.mu.RUnlock()
			if res != nil {
				res.addCleanup(cleanupSteerAtts)
			} else {
				cleanupSteerAtts(context.Background())
			}
		}
		steerAccepted = true
		if unknown {
			return protocol.SteerReceipt{}, err
		}
		status := receipt.Status
		if status == "" {
			status = "queued"
		}
		sid := receipt.SteerID
		if sid == "" {
			sid = steerID
		}
		if sid != steerID {
			m.rememberSteerSource(sid, source)
			m.rememberSteerIntent(sid, intent)
			m.rememberSteerReplyTo(sid, replyTo, replyPrefix)
			m.rememberSteerPerson(sid, person)
		}
		return protocol.SteerReceipt{
			SteerID: sid,
			TurnID:  m.turnID,
			Status:  status,
		}, nil
	}

	if err := active.Steer(ctx, promptText); err != nil {
		if isClosedInputErr(err) {
			return protocol.SteerReceipt{}, ErrNoActiveTurn
		}
		return protocol.SteerReceipt{}, err
	}
	steerAccepted = true
	if m.normalizer != nil {
		_, _ = m.normalizer.Emit(context.Background(), protocol.StreamEvent{
			Type:        "turn_steered",
			TurnID:      m.turnID,
			SteerID:     steerID,
			Text:        text,
			SteerText:   text,
			Attachments: compactBlobAttachmentsForEvent(threadID, attachments),
			Source:      source,
			Intent:      intent,
			ReplyTo:     replyTo,
			TS:          time.Now().UTC().Format(time.RFC3339Nano),
		})
	}
	return protocol.SteerReceipt{
		SteerID: steerID,
		TurnID:  m.turnID,
		Status:  "delivered",
	}, nil
}

// sentByPerson: the owner (nil source) or a person reaching a bot through Lark or GitHub, as
// opposed to another agent thread or a server notice.
func sentByPerson(source *protocol.MessageSource) bool {
	return source == nil || source.Kind == protocol.MessageSourceConnector
}

// CancelSteer withdraws a previously queued steer message before the harness consumes it
// and emits `steer_cancelled` on the thread event stream.
func (c *Coordinator) CancelSteer(ctx context.Context, threadID, steerID string) error {
	steerID = strings.TrimSpace(steerID)
	if steerID == "" {
		return harness.ErrSteerNotFound
	}
	c.mu.RLock()
	launching := c.active[threadID]
	c.mu.RUnlock()
	if launching.cancelPending(steerID) {
		return nil
	}
	m, active := c.liveTurn(ctx, threadID)
	if active == nil {
		if p := c.peerProxy(); p != nil && p.ActiveTurnID(threadID) != "" {
			return p.CancelSteer(ctx, threadID, steerID)
		}
		return ErrNoActiveTurn
	}
	steerable, ok := active.(harness.SteerableTurn)
	if !ok {
		return harness.ErrSteerAlreadyDelivered
	}
	if err := steerable.CancelSteer(ctx, steerID); err != nil {
		return err
	}
	if m.normalizer != nil {
		_, _ = m.normalizer.Emit(context.Background(), protocol.StreamEvent{
			Type:    "steer_cancelled",
			TurnID:  m.turnID,
			SteerID: steerID,
			TS:      time.Now().UTC().Format(time.RFC3339Nano),
		})
	}
	return nil
}

// CompactThread asks the harness to summarize/compact conversation history within the active session.
func (c *Coordinator) CompactThread(ctx context.Context, threadID string) error {
	if c.IsTurnActive(threadID) {
		return ErrTurnAlreadyActive
	}
	_, err := c.StartOrHold(ctx, threadID, StartTurnInput{
		Message:  "/compact",
		UserID:   SenderFrom(ctx),
		CausedBy: auth.CauseFrom(ctx),
	})
	return err
}
