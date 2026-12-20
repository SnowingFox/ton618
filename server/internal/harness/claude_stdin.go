// Claude Code stdin lifecycle: NDJSON frame writes, steer queue (mid-turn user messages),
// and the idle-close policy that keeps stdin open while background tasks or queued steers remain.
package harness

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/google/uuid"
)

func (t *claudeActiveTurn) writeJSONLine(v any) error {
	return t.writeJSONLines(v)
}

func (t *claudeActiveTurn) writeJSONLines(frames ...any) error {
	var buf []byte
	for _, v := range frames {
		data, err := json.Marshal(v)
		if err != nil {
			return err
		}
		buf = append(buf, data...)
		buf = append(buf, '\n')
	}

	t.writeMu.Lock()
	defer t.writeMu.Unlock()
	if t.stdinClosed || t.proc.Stdin == nil {
		return fmt.Errorf("%w: claude stdin closed", ErrTurnClosing)
	}
	_, err := t.proc.Stdin.Write(buf)
	return err
}

// AcceptsInput reports whether stdin is still open, i.e. a steer would reach Claude.
func (t *claudeActiveTurn) AcceptsInput() bool {
	if t.cancelled.Load() {
		return false
	}
	return !t.inputClosed.Load() && t.proc.Stdin != nil
}

func (t *claudeActiveTurn) closeStdin() {
	t.stateMu.Lock()
	if t.idleCloseTimer != nil {
		t.idleCloseTimer.Stop()
		t.idleCloseTimer = nil
	}
	t.stateMu.Unlock()
	t.writeMu.Lock()
	defer t.writeMu.Unlock()
	if !t.stdinClosed && t.proc.Stdin != nil {
		t.stdinClosed = true
		t.inputClosed.Store(true)
		_ = t.proc.Stdin.Close()
	}
}

func (t *claudeActiveTurn) hasActiveBackgroundTasksLocked() bool {
	for _, task := range t.activeTasks {
		if task == nil {
			continue
		}
		if task.Status == protocol.BackgroundTaskRunning || task.Status == protocol.BackgroundTaskWaiting {
			return true
		}
	}
	return false
}

func (t *claudeActiveTurn) hasPendingSteerLocked() bool {
	for _, st := range t.pendingSteers {
		if !st.cancelled && !st.completed {
			return true
		}
	}
	return false
}

func (t *claudeActiveTurn) cancelIdleCloseLocked() {
	if t.idleCloseTimer != nil {
		t.idleCloseTimer.Stop()
		t.idleCloseTimer = nil
	}
}

// claudePromptState tracks the turn's initial prompt (`t.userMsgUUID`) across `--resume` orphan
// background-task replays. When Claude Code resumes a session whose previous turn ended with
// active background tasks, it emits a 0-turn synthetic `result` (`origin.kind: "task-notification"`,
// `queued_turn_count: 0`) BEFORE starting `t.userMsgUUID`. Closing stdin on that synthetic result
// permanently breaks every subsequent steer and control response while the turn runs (TON-248).
type claudePromptState struct {
	initialQueued         bool
	initialStarted        bool
	initialDone           bool
	sawUnfinishedAtResume bool
}

func (t *claudeActiveTurn) canCloseStdinLocked() bool {
	return t.sawResult &&
		t.promptState.initialDone &&
		!t.hasPendingSteerLocked() &&
		!t.hasActiveBackgroundTasksLocked()
}

// closeStdinIfIdle atomically re-checks canCloseStdinLocked under stateMu and closes stdin
// under writeMu, preventing a concurrent SteerWithOptions from racing with stdin shutdown.
func (t *claudeActiveTurn) closeStdinIfIdle() bool {
	t.stateMu.Lock()
	if !t.canCloseStdinLocked() {
		t.stateMu.Unlock()
		return false
	}
	t.cancelIdleCloseLocked()
	t.writeMu.Lock()
	if !t.stdinClosed && t.proc.Stdin != nil {
		t.stdinClosed = true
		t.inputClosed.Store(true)
		_ = t.proc.Stdin.Close()
	}
	t.writeMu.Unlock()
	t.stateMu.Unlock()
	return true
}

// closeStdinOnErrorIfNoTasks closes stdin after an error result only when no background tasks
// are keeping the Claude CLI process alive. When a background Monitor/shell is still active,
// Claude ignores stdin EOF anyway, so keeping stdin open allows recovery steers instead of
// trapping subsequent steers behind a closed pipe.
func (t *claudeActiveTurn) closeStdinOnErrorIfNoTasks() bool {
	t.stateMu.Lock()
	if t.hasActiveBackgroundTasksLocked() {
		t.stateMu.Unlock()
		return false
	}
	t.cancelIdleCloseLocked()
	t.writeMu.Lock()
	if !t.stdinClosed && t.proc.Stdin != nil {
		t.stdinClosed = true
		t.inputClosed.Store(true)
		_ = t.proc.Stdin.Close()
	}
	t.writeMu.Unlock()
	t.stateMu.Unlock()
	return true
}

// idleCloseGrace is how long stdin stays open after all background tasks complete following an
// intermediate `result`, giving Claude time to emit follow-up activity before closing stdin.
var idleCloseGrace = 45 * time.Second

// scheduleCloseIfIdleLocked schedules a generous safety grace timer to close stdin
// after all background tasks finish when a `result` has already been seen. Any new
// model activity, steer, status:requesting, or control frame cancels the timer and clears
// sawResult so Claude can run follow-up turns with stdin open even on slow TTFT models.
func (t *claudeActiveTurn) scheduleCloseIfIdleLocked() {
	if !t.canCloseStdinLocked() {
		return
	}
	t.cancelIdleCloseLocked()
	t.idleCloseTimer = time.AfterFunc(idleCloseGrace, func() {
		t.stateMu.Lock()
		t.idleCloseTimer = nil
		t.stateMu.Unlock()
		t.closeStdinIfIdle()
	})
}

func (t *claudeActiveTurn) handleSystemStatus(status, permissionMode string, userMsgUUIDs []string) {
	if permissionMode != "" {
		t.notePermissionMode(permissionMode)
	}
	switch strings.ToLower(strings.TrimSpace(status)) {
	case "requesting", "compacting":
		t.markTurnActiveFromCLI(userMsgUUIDs)
	}
}

func (t *claudeActiveTurn) markTurnActiveFromCLI(userMsgUUIDs []string) {
	clearWaiting := false
	t.stateMu.Lock()
	t.sawResult = false
	t.cancelIdleCloseLocked()
	if t.waitingOn > 0 {
		t.waitingOn = 0
		clearWaiting = true
	}
	for _, uid := range userMsgUUIDs {
		uid = strings.TrimSpace(uid)
		if uid != "" && uid == t.userMsgUUID {
			t.promptState.initialQueued = true
			t.promptState.initialStarted = true
		}
	}
	t.stateMu.Unlock()

	consumedAny := false
	for _, uid := range userMsgUUIDs {
		if uid = strings.TrimSpace(uid); uid != "" && uid != t.userMsgUUID {
			if t.markSteerConsumed(uid) {
				consumedAny = true
			}
		}
	}
	if clearWaiting && !consumedAny {
		t.emitTurnWaiting(0)
	}
}

func (t *claudeActiveTurn) markRetryActive() {
	t.stateMu.Lock()
	t.sawResult = false
	t.cancelIdleCloseLocked()
	t.stateMu.Unlock()
}

func (t *claudeActiveTurn) noteResumeTaskNotification(subtype, reason string) {
	if subtype != "task_notification" || !strings.EqualFold(strings.TrimSpace(reason), "unfinished_at_resume") {
		return
	}
	t.stateMu.Lock()
	t.promptState.sawUnfinishedAtResume = true
	t.stateMu.Unlock()
}

func (t *claudeActiveTurn) noteUserFrameUUID(uid string) {
	uid = strings.TrimSpace(uid)
	if uid == "" {
		return
	}
	if uid == t.userMsgUUID {
		t.stateMu.Lock()
		t.promptState.initialQueued = true
		t.promptState.initialStarted = true
		t.sawResult = false
		t.cancelIdleCloseLocked()
		t.stateMu.Unlock()
		return
	}
	t.markSteerConsumed(uid)
}

func (t *claudeActiveTurn) Steer(ctx context.Context, text string) error {
	_, err := t.SteerWithOptions(ctx, SteerInput{
		SteerID: uuid.NewString(),
		Text:    text,
	})
	return err
}

func joinSteerTexts(a, b string) string {
	a = strings.TrimSpace(a)
	b = strings.TrimSpace(b)
	switch {
	case a == "":
		return b
	case b == "":
		return a
	default:
		return a + "\n\n" + b
	}
}

func (t *claudeActiveTurn) SteerWithOptions(ctx context.Context, input SteerInput) (SteerReceipt, error) {
	if err := ctx.Err(); err != nil {
		return SteerReceipt{}, err
	}
	if t.cancelled.Load() {
		return SteerReceipt{}, errors.New("turn already cancelled")
	}
	steerID := strings.TrimSpace(input.SteerID)
	if steerID == "" {
		steerID = uuid.NewString()
	}

	// Serialize steer coalescing so rapid bursts merge into one combined user frame cleanly.
	t.steerMu.Lock()
	defer t.steerMu.Unlock()

	mergedText := input.Text
	mergedAttachments := append([]protocol.TurnAttachment(nil), input.Attachments...)
	mergedIDs := []string{steerID}
	queuedAt := time.Now()
	fromPerson := input.FromPerson

	// If an earlier steer is still unconsumed in Claude's async queue, cancel it and fold
	// both messages into ONE combined frame instead of feeding them one by one.
	t.stateMu.Lock()
	prevID := t.lastPendingSteerID
	var prev *claudePendingSteer
	if prevID != "" {
		if candidate, ok := t.pendingSteers[prevID]; ok && !candidate.consumed && !candidate.cancelled && !candidate.completed {
			prev = candidate
		}
	}
	t.stateMu.Unlock()

	if prev != nil {
		callCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
		raw, err := t.sendControlRequest(callCtx, map[string]any{
			"subtype":      "cancel_async_message",
			"message_uuid": prev.steerID,
		})
		cancel()
		if err == nil {
			var resp struct {
				Cancelled bool `json:"cancelled"`
			}
			_ = json.Unmarshal(raw, &resp)
			if resp.Cancelled {
				t.stateMu.Lock()
				// Note: Claude emits `command_lifecycle` state="cancelled" for our own
				// cancel_async_message before (or racing with) control_response, which sets
				// cur.cancelled=true. Merge whenever it wasn't consumed, user-cancelled, or
				// already merged so earlier steers + images are never silently dropped.
				if cur, ok := t.pendingSteers[prev.steerID]; ok && !cur.consumed && !cur.userCancelled && !cur.merged {
					cur.cancelled = true
					cur.merged = true
					mergedText = joinSteerTexts(cur.text, input.Text)
					combinedAtt := make([]protocol.TurnAttachment, 0, len(cur.attachments)+len(input.Attachments))
					combinedAtt = append(combinedAtt, cur.attachments...)
					combinedAtt = append(combinedAtt, input.Attachments...)
					mergedAttachments = combinedAtt
					ids := make([]string, 0, len(cur.mergedIDs)+1)
					if len(cur.mergedIDs) > 0 {
						ids = append(ids, cur.mergedIDs...)
					} else {
						ids = append(ids, cur.steerID)
					}
					ids = append(ids, steerID)
					mergedIDs = ids
					if cur.fromPerson && (!fromPerson || cur.queuedAt.Before(queuedAt)) {
						queuedAt = cur.queuedAt
					}
					fromPerson = fromPerson || cur.fromPerson
					for _, oldID := range ids {
						if oldID != steerID {
							t.steerAlias[oldID] = steerID
						}
					}
				}
				t.stateMu.Unlock()
			}
		}
	}

	content, err := BuildClaudeUserContent(mergedText, mergedAttachments)
	if err != nil {
		return SteerReceipt{}, err
	}

	t.stateMu.Lock()
	t.cancelIdleCloseLocked()
	t.pendingSteers[steerID] = &claudePendingSteer{
		steerID:     steerID,
		mergedIDs:   mergedIDs,
		text:        mergedText,
		attachments: mergedAttachments,
		queuedAt:    queuedAt,
		fromPerson:  fromPerson,
	}
	t.lastPendingSteerID = steerID
	t.steers = append(t.steers, input.Text)
	t.stateMu.Unlock()

	frame := map[string]any{
		"type": "user",
		"uuid": steerID,
		"message": map[string]any{
			"role":    "user",
			"content": content,
		},
	}
	if err := t.writeJSONLine(frame); err != nil {
		t.stateMu.Lock()
		delete(t.pendingSteers, steerID)
		if t.lastPendingSteerID == steerID {
			t.lastPendingSteerID = ""
		}
		t.stateMu.Unlock()
		return SteerReceipt{}, err
	}
	// If the main agent is blocked on a long foreground command or subagent, move it to the
	// background once a person's steer has waited a moment, so it is not held until it returns.
	t.stateMu.Lock()
	t.scheduleSteerNudgeLocked()
	t.stateMu.Unlock()
	return SteerReceipt{
		SteerID: steerID,
		Status:  "queued",
	}, nil
}

func (t *claudeActiveTurn) CancelSteer(ctx context.Context, steerID string) error {
	steerID = strings.TrimSpace(steerID)
	if steerID == "" {
		return ErrSteerNotFound
	}
	// Serialize with SteerWithOptions so user cancel and steer coalescing never race.
	t.steerMu.Lock()
	defer t.steerMu.Unlock()

	t.stateMu.Lock()
	if canonical, aliased := t.steerAlias[steerID]; aliased {
		steerID = canonical
	}
	st, ok := t.pendingSteers[steerID]
	if !ok {
		t.stateMu.Unlock()
		return ErrSteerNotFound
	}
	if st.consumed {
		t.stateMu.Unlock()
		return ErrSteerAlreadyDelivered
	}
	if st.cancelled {
		st.userCancelled = true
		t.stateMu.Unlock()
		return nil
	}
	t.stateMu.Unlock()

	callCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	raw, err := t.sendControlRequest(callCtx, map[string]any{
		"subtype":      "cancel_async_message",
		"message_uuid": steerID,
	})
	if err != nil {
		// Re-check local state in case the message was consumed concurrently.
		t.stateMu.Lock()
		if st2, ok2 := t.pendingSteers[steerID]; ok2 && st2.consumed {
			t.stateMu.Unlock()
			return ErrSteerAlreadyDelivered
		}
		t.stateMu.Unlock()
		return err
	}

	var resp struct {
		Cancelled bool `json:"cancelled"`
	}
	_ = json.Unmarshal(raw, &resp)
	if !resp.Cancelled {
		return ErrSteerAlreadyDelivered
	}

	t.stateMu.Lock()
	if st2, ok2 := t.pendingSteers[steerID]; ok2 {
		st2.cancelled = true
		st2.userCancelled = true
	}
	if t.lastPendingSteerID == steerID {
		t.lastPendingSteerID = ""
	}
	t.stateMu.Unlock()
	t.closeStdinIfIdle()
	return nil
}

func (t *claudeActiveTurn) handleCommandLifecycle(cmdUUID, state string) {
	cmdUUID = strings.TrimSpace(cmdUUID)
	if cmdUUID == "" {
		return
	}
	switch strings.ToLower(strings.TrimSpace(state)) {
	case "queued":
		t.stateMu.Lock()
		if cmdUUID == t.userMsgUUID {
			t.promptState.initialQueued = true
		}
		t.cancelIdleCloseLocked()
		t.stateMu.Unlock()
	case "started":
		clearWaiting := false
		t.stateMu.Lock()
		t.sawResult = false
		t.cancelIdleCloseLocked()
		if cmdUUID == t.userMsgUUID {
			t.promptState.initialQueued = true
			t.promptState.initialStarted = true
		}
		if t.waitingOn > 0 {
			t.waitingOn = 0
			clearWaiting = true
		}
		t.stateMu.Unlock()
		consumed := false
		if cmdUUID != t.userMsgUUID {
			consumed = t.markSteerConsumed(cmdUUID)
		}
		if clearWaiting && !consumed {
			t.emitTurnWaiting(0)
		}
	case "cancelled":
		t.stateMu.Lock()
		if cmdUUID == t.userMsgUUID {
			t.promptState.initialDone = true
		}
		if st, ok := t.pendingSteers[cmdUUID]; ok {
			st.cancelled = true
		}
		t.stateMu.Unlock()
	case "completed":
		t.stateMu.Lock()
		if cmdUUID == t.userMsgUUID {
			t.promptState.initialDone = true
		}
		if st, ok := t.pendingSteers[cmdUUID]; ok {
			st.consumed = true
			st.completed = true
		}
		t.stateMu.Unlock()
	}
}

func (t *claudeActiveTurn) markSteerConsumed(steerID string) bool {
	t.stateMu.Lock()
	st, ok := t.pendingSteers[steerID]
	if !ok || st.consumed || st.cancelled {
		t.stateMu.Unlock()
		return false
	}
	st.consumed = true
	t.sawResult = false
	t.waitingOn = 0
	t.cancelIdleCloseLocked()
	if t.lastPendingSteerID == steerID {
		t.lastPendingSteerID = ""
	}
	text := st.text
	attachments := st.attachments
	var mergedIDs []string
	if len(st.mergedIDs) > 1 {
		mergedIDs = append([]string(nil), st.mergedIDs...)
	}
	t.stateMu.Unlock()

	t.cb.emit(protocol.StreamEvent{
		Type:           "turn_steered",
		TurnID:         t.req.TurnID,
		SteerID:        steerID,
		MergedSteerIDs: mergedIDs,
		Text:           text,
		SteerText:      text,
		Attachments:    attachments,
		TS:             nowRFC3339(),
	})
	return true
}
