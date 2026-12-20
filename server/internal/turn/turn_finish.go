package turn

import (
	"context"
	"log"
	"strings"
	"time"

	"github.com/SnowingFox/ton618/server/internal/harness"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/target"
)

func (c *Coordinator) finishTurn(
	turnCtx context.Context,
	m *managedTurn,
	runner harness.Runner,
	makeCallbacks func(suppressMissingSessionErr bool) harness.Callbacks,
	thread protocol.Thread,
	turnRecord protocol.TurnRecord,
	execTarget target.ExecutionTarget,
	effectiveCwd string,
	turnReq harness.TurnRequest,
) {
	finalStatus, finalErr := "completed", ""
	wakeStatus, wakeSummary := "", ""
	completedStatus := protocol.TurnStatusCompleted
	completedText := ""
	defer func() {
		if m.beforeRelease != nil {
			m.beforeRelease()
		}
		m.res.release(finalStatus, finalErr)
		m.cancelCtx()
		c.mu.Lock()
		if c.active[thread.ID] == m {
			delete(c.active, thread.ID)
		}
		c.mu.Unlock()
		// Enqueue any crew-to-bot wake BEFORE closing m.done so WaitAllIdle (used by hot-reload
		// drain) can never wake up and exit before FlushPendingCrewWakes sees this wake event.
		if wakeStatus != "" && !m.shutdown.Load() && !thread.IsCaptain && strings.TrimSpace(thread.CaptainID) != "" {
			latestThread := thread
			if fresh, err := c.store.GetThread(context.Background(), thread.ID); err == nil {
				latestThread = fresh
			}
			c.maybeNotifyCaptainCrewEvent(context.Background(), latestThread, wakeStatus, wakeSummary)
		}
		close(m.done)
		c.cfgMu.RLock()
		onFin := c.onTurnFinished
		onComp := c.onTurnCompleted
		c.cfgMu.RUnlock()
		if onFin != nil {
			onFin(thread.ID)
		}
		if onComp != nil && !m.shutdown.Load() {
			tr := turnRecord
			if tr.ErrorMessage == "" && finalErr != "" {
				tr.ErrorMessage = finalErr
			}
			onComp(thread, tr, completedStatus, completedText, m.allSteerSources())
		}
		// Members who wrote while this turn ran are next (TON-228).
		if !m.shutdown.Load() {
			c.afterWorkstreamTurn(thread)
		}
	}()

	outcome, waitErr := c.harnessTurn(m).Wait()
	if outcome == nil {
		outcome = &harness.TurnOutcome{}
		if waitErr != nil {
			outcome.ErrorCode = "wait_error"
			outcome.ErrorMessage = waitErr.Error()
		}
	}

	ctx := context.Background()

	// Self-heal stale native provider sessions (e.g. after a cloud container recreate, snapshot
	// restore, or working-directory change): clear the dead HarnessSessionID and transparently
	// retry once in a fresh session with a concise prior-conversation summary.
	if strings.TrimSpace(turnReq.ProviderSessionID) != "" &&
		!outcome.Cancelled && !m.planDecided.Load() &&
		isMissingProviderSessionError(outcome.ErrorMessage) {
		log.Printf("turn %s (thread %s): provider session %q not found on runtime; clearing stale session ID",
			turnRecord.ID, thread.ID, turnReq.ProviderSessionID)
		_ = c.store.UpdateThreadSessionID(ctx, thread.ID, "", true)
		thread.HarnessSessionID = ""
		thread.ResumeSessionAt = ""

		if runner != nil && makeCallbacks != nil && turnCtx.Err() == nil && !m.normalizer.HasVisibleOutput() {
			retryReq := turnReq
			retryReq.ProviderSessionID = ""
			retryReq.ResumeSessionAt = ""
			retryReq.ForkSession = false
			retryReq.ResumeFallback = nil
			// The session file is gone: carry the conversation into the fresh session
			// (unless this turn already carried it over) (TON-141).
			if !m.carried.Load() {
				retryReq.Prompt = c.carryoverPrefix(WithSender(ctx, strings.TrimSpace(turnRecord.UserID)), thread, turnRecord.ID, turnReq.RouteMeta.ContextWindow, carryoverReasonLost, m.normalizer) + retryReq.Prompt
			}
			if retryActive, retryErr := runner.StartTurn(turnCtx, execTarget, retryReq, makeCallbacks(false)); retryErr == nil {
				c.mu.Lock()
				m.active = retryActive
				c.mu.Unlock()
				if turnCtx.Err() != nil {
					_ = retryActive.Cancel(context.Background())
				}
				turnReq = retryReq
				outcome, waitErr = retryActive.Wait()
				if outcome == nil {
					outcome = &harness.TurnOutcome{}
					if waitErr != nil {
						outcome.ErrorCode = "wait_error"
						outcome.ErrorMessage = waitErr.Error()
					}
				}
			} else {
				log.Printf("turn %s (thread %s): fresh-session retry failed to start: %v", turnRecord.ID, thread.ID, retryErr)
			}
		}
	}

	if thread.IsCaptain {
		c.absorbBotFiles(thread, execTarget)
	} else if persona, ok := c.integrationPersona(ctx, thread); ok {
		c.absorbIntegrationFiles(thread, persona, execTarget)
	}
	if outcome.SessionID != "" {
		c.persistSessionID(ctx, thread.ID, outcome.SessionID)
		c.recordSessionOrigin(ctx, thread, turnReq, outcome.SessionID, turnRecord.ID)
	}
	if outcome.UserMessageID != "" || outcome.AssistantMessageID != "" {
		_ = c.store.UpdateTurnHarnessIDs(ctx, turnRecord.ID, outcome.UserMessageID, outcome.AssistantMessageID)
	}

	m.normalizer.FlushDirty(ctx)

	durMS := time.Since(m.startedAt).Milliseconds()
	completedAt := time.Now().UTC().Format(time.RFC3339Nano)

	m.gwErrMu.Lock()
	gwCode, gwMsg := m.gwErrCode, m.gwErrMessage
	m.gwErrMu.Unlock()
	if gwCode != "" && !outcome.Cancelled {
		outcome.ErrorCode = gwCode
		if gwMsg != "" {
			outcome.ErrorMessage = gwMsg
		} else if outcome.ErrorMessage == "" {
			outcome.ErrorMessage = "Out of credits"
		}
	}

	switch {
	case m.planDecided.Load():
		// The user approved or revised this turn's plan while it was still live; DecidePlan
		// stopped the harness to hand the thread to the next turn. The plan was the turn's
		// result, so it ends as completed. Background work it was still waiting on is moot.
		m.normalizer.FinalizeOpenTasks(ctx, protocol.BackgroundTaskStopped)
		finalUsage := outcome.Usage
		if finalUsage == nil {
			finalUsage = m.normalizer.LastUsage()
		}
		_, _ = c.store.UpdateTurnStatus(ctx, turnRecord.ID, protocol.TurnStatusCompleted, "", "", &durMS)
		_, _ = m.normalizer.Emit(ctx, protocol.StreamEvent{
			Type:        "turn_completed",
			TurnID:      turnRecord.ID,
			CompletedAt: completedAt,
			DurationMS:  &durMS,
			Usage:       finalUsage,
			StopReason:  planDecidedStopReason,
		})
		_ = c.store.UpdateThreadStatus(ctx, thread.ID, protocol.ThreadStatusIdle)

	case outcome.Cancelled:
		finalStatus = "cancelled"
		completedStatus = protocol.TurnStatusCancelled
		code, msg, reason := "", "", "cancelled"
		if m.shutdown.Load() {
			// The server ended it (shutdown, drain cap), not the user: resumable, the next
			// message continues the same native session.
			m.normalizer.InterruptOpenTasks(ctx)
			code, msg, reason = ServerRestartedCode, ServerRestartedMessage, ServerRestartedCode
		} else {
			m.normalizer.FinalizeOpenTasks(ctx, protocol.BackgroundTaskStopped)
		}
		_, _ = c.store.UpdateTurnStatus(ctx, turnRecord.ID, protocol.TurnStatusCancelled, code, msg, &durMS)
		_, _ = m.normalizer.Emit(ctx, protocol.StreamEvent{
			Type:        "turn_cancelled",
			TurnID:      turnRecord.ID,
			Reason:      reason,
			Code:        code,
			Message:     msg,
			CompletedAt: completedAt,
		})
		_ = c.store.UpdateThreadStatus(ctx, thread.ID, protocol.ThreadStatusIdle)

	case outcome.ErrorMessage != "":
		finalStatus, finalErr = "failed", outcome.ErrorMessage
		completedStatus = protocol.TurnStatusFailed
		if !m.shutdown.Load() {
			wakeStatus = "failed"
			wakeSummary = outcome.ErrorMessage
		}
		m.normalizer.InterruptOpenTasks(ctx)
		classified := c.classifyErrorForTurn(ctx, thread, turnRecord.ID, turnReq, m, outcome.ErrorCode, outcome.ErrorMessage)
		_, _ = c.store.UpdateTurnStatus(ctx, turnRecord.ID, protocol.TurnStatusFailed, classified.Code, classified.Message, &durMS)
		_, _ = m.normalizer.Emit(ctx, protocol.StreamEvent{
			Type:        "turn_failed",
			TurnID:      turnRecord.ID,
			Code:        classified.Code,
			Message:     classified.Message,
			CompletedAt: completedAt,
		})
		_ = c.store.UpdateThreadStatus(ctx, thread.ID, protocol.ThreadStatusError)

	default:
		// Capture post-turn git diff snapshot when running in a git repository with changes.
		if effectiveCwd != "" && !turnRecord.PlanMode {
			diffCtx, cancelDiff := context.WithTimeout(ctx, 8*time.Second)
			gitInfo, gitErr := execTarget.GitStatusAndDiff(diffCtx, effectiveCwd)
			cancelDiff()
			if gitErr == nil && gitInfo != nil && gitInfo.IsRepo && len(gitInfo.Diffs) > 0 {
				adds := gitInfo.TotalAdditions
				dels := gitInfo.TotalDeletions
				_, _ = m.normalizer.Emit(ctx, protocol.StreamEvent{
					Type:           "diff_snapshot",
					TurnID:         turnRecord.ID,
					Files:          gitInfo.Diffs,
					TotalAdditions: &adds,
					TotalDeletions: &dels,
				})
			}
		}

		// Plan Mode: ensure a proposed plan block exists and transition thread to awaiting_plan.
		hasProposedPlan := m.normalizer.PlanProposed()
		if turnRecord.PlanMode && !hasProposedPlan {
			hasProposedPlan = c.maybeCaptureImplicitPlan(ctx, m.normalizer, turnRecord.Harness, outcome)
		}

		// Tasks still running when the harness process exited never finished: mark them interrupted
		// (resumable when Claude gave the subagent an agent id) rather than silently stopped.
		m.normalizer.InterruptOpenTasks(ctx)

		finalUsage := outcome.Usage
		if finalUsage == nil {
			finalUsage = m.normalizer.LastUsage()
		}
		_, _ = c.store.UpdateTurnStatus(ctx, turnRecord.ID, protocol.TurnStatusCompleted, "", "", &durMS)
		_, _ = m.normalizer.Emit(ctx, protocol.StreamEvent{
			Type:        "turn_completed",
			TurnID:      turnRecord.ID,
			CompletedAt: completedAt,
			DurationMS:  &durMS,
			Usage:       finalUsage,
			StopReason:  outcome.StopReason,
		})

		nextThreadStatus := protocol.ThreadStatusIdle
		if hasProposedPlan {
			nextThreadStatus = protocol.ThreadStatusAwaitingPlan
		}
		_ = c.store.UpdateThreadStatus(ctx, thread.ID, nextThreadStatus)

		if !m.shutdown.Load() {
			wakeSummary = strings.TrimSpace(outcome.FinalText)
			if wakeSummary == "" {
				wakeSummary = strings.TrimSpace(m.normalizer.AccumulatedText())
			}
			completedText = wakeSummary
			if hasProposedPlan {
				wakeStatus = "plan_proposed"
			} else {
				wakeStatus = "completed"
			}
		}

		// Re-title after the first turn only when the launch-time title attempt didn't run or
		// produced nothing usable (the title is still default). autoTitleAsync also skips a
		// thread whose title is still being generated, so one first turn costs one generation.
		if !thread.IsCaptain && turnRecord.TurnIndex <= 1 && strings.TrimSpace(turnRecord.UserMessage) != "" {
			if latest, err := c.store.GetThread(ctx, thread.ID); err == nil && (latest.TitleSource == "" || latest.TitleSource == "default") {
				go c.autoTitleAsync(latest, execTarget, turnReq, nil, turnRecord.UserMessage)
			}
		}
	}

	c.broadcastThreadSnapshot(ctx, thread.ID)
}
