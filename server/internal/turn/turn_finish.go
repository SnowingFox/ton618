package turn

import (
	"context"
	"log"
	"strings"
	"sync"
	"time"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/errkind"
	"github.com/SnowingFox/ton618/server/internal/harness"
	"github.com/SnowingFox/ton618/server/internal/hiddentoken"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/target"
	"github.com/SnowingFox/ton618/server/internal/turnblocks"
	"github.com/SnowingFox/ton618/server/internal/turnerror"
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
	var update *db.CrewUpdate // for its captain, stored before the turn counts as ended
	broadcastSnapshot := false
	var beforeReleaseOnce sync.Once
	runBeforeRelease := func() {
		beforeReleaseOnce.Do(func() {
			if m.beforeRelease != nil {
				m.beforeRelease()
			}
		})
	}
	defer func() {
		// Safety fallback on panic/early return: both runBeforeRelease and m.res.release are
		// sync.Once-guarded so on normal completion they already finished before turn_completed.
		runBeforeRelease()
		m.res.release(finalStatus, finalErr)
		m.cancelCtx()
		m.normalizer.waitHeld() // nothing newer gets into the thread before the turn's last event
		// WaitAllIdle and Shutdown wait for m.done, so they never stop a server before this turn's crew
		// update is on its way.
		c.mu.Lock()
		if c.active[thread.ID] == m {
			delete(c.active, thread.ID)
		}
		c.finishing[m] = struct{}{}
		c.mu.Unlock()
		if broadcastSnapshot {
			c.broadcastThreadSnapshot(context.Background(), thread.ID)
		}
		if update != nil {
			c.sendCrewUpdate(context.Background(), *update)
		}
		c.mu.Lock()
		delete(c.finishing, m)
		c.mu.Unlock()
		close(m.done)
		c.cfgMu.RLock()
		onFin := c.onTurnFinished
		c.cfgMu.RUnlock()
		if onFin != nil {
			onFin(thread.ID)
		}
		// What was written while this turn ran is next (TON-228, TON-381).
		if !m.shutdown.Load() {
			go c.DrainThreadQueue(context.Background(), thread.ID)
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
	m.normalizer.EndTexts(ctx)
	m.normalizer.WaitStored() // what follows reads what the turn has written, and stores more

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
			retryReq.ForkSession, retryReq.ForkInto = false, ""
			retryReq.ResumeFallback = nil
			retryReq.Prompt, retryReq.Missed = strings.TrimPrefix(retryReq.Prompt, retryReq.Missed), ""
			// The session file is gone: carry the conversation into the fresh session
			// (unless this turn already carried it over) (TON-141).
			if !m.carried.Load() {
				retryReq.Prompt = c.carryoverPrefix(m.onBehalfOf(ctx, turnRecord), thread, turnRecord.ID, turnReq.RouteMeta.ContextWindow, carryoverReasonLost, m.normalizer) + retryReq.Prompt
			}
			if retryActive, retryErr := runner.StartTurn(turnCtx, execTarget, forAgent(retryReq, m.projectVars), makeCallbacks(false)); retryErr == nil {
				c.mu.Lock()
				m.active = retryActive
				c.mu.Unlock()
				if turnCtx.Err() != nil {
					_ = retryActive.Cancel(context.Background())
				}
				turnReq = retryReq
				outcome, waitErr = retryActive.Wait()
				m.normalizer.EndTexts(ctx)
				m.normalizer.WaitStored()
				if outcome == nil {
					outcome = &harness.TurnOutcome{}
					if waitErr != nil {
						outcome.ErrorCode = "wait_error"
						outcome.ErrorMessage = waitErr.Error()
					}
				}
			} else {
				log.Printf("turn %s (thread %s): fresh-session retry failed to start: %s", turnRecord.ID, thread.ID, errkind.Of(retryErr))
			}
		}
	}

	if thread.IsCaptain {
		c.absorbBotFiles(thread, execTarget)
	} else if persona, ok := c.integrationPersona(ctx, thread); ok {
		c.absorbIntegrationFiles(thread, persona, execTarget)
	}
	read := m.reading.has() || !outcome.Cancelled && outcome.ErrorMessage == ""
	if outcome.SessionID != "" && (read || turnReq.ForkInto == "" && turnReq.Missed == "") {
		c.persistSessionID(ctx, thread.ID, outcome.SessionID)
	}
	if outcome.SessionID != "" && read { // else the session doesn't hold this turn
		c.recordSessionOrigin(ctx, thread, turnReq, outcome.SessionID, turnRecord.ID)
	}
	if outcome.UserMessageID != "" || outcome.AssistantMessageID != "" {
		_ = c.store.UpdateTurnHarnessIDs(ctx, turnRecord.ID, outcome.UserMessageID, outcome.AssistantMessageID)
	}

	m.normalizer.FlushDirty(ctx)

	m.gwErrMu.Lock()
	gwCode, gwMsg := m.gwErrCode, m.gwErrMessage
	m.gwErrMu.Unlock()
	if gwCode != "" && !outcome.Cancelled {
		outcome.ErrorCode, outcome.Failure = gwCode, harness.APIFailure{}
		if gwMsg != "" {
			outcome.ErrorMessage = gwMsg
		} else if outcome.ErrorMessage == "" {
			outcome.ErrorMessage = "Out of credits"
		}
	}

	if over, ok := m.overRunLimit(); ok && (outcome.Cancelled || outcome.ErrorMessage != "") {
		outcome.Cancelled, outcome.ErrorCode, outcome.ErrorMessage = false, over.Code, over.Message
	}

	if outcome.SessionID != "" {
		m.reading.inSession(outcome.SessionID)
	}
	planDecided := m.planDecided.Load()
	isCancelled := !planDecided && outcome.Cancelled
	isFailed := !planDecided && !isCancelled && outcome.ErrorMessage != ""
	isCompleted := !planDecided && !isCancelled && !isFailed

	if planDecided || isCompleted {
		c.promptTaken(m)
	}
	m.reading.waitStored()
	c.notesUnread(m, isCompleted)

	switch {
	case isCancelled:
		finalStatus = "cancelled"
	case isFailed:
		finalStatus, finalErr = "failed", hiddentoken.Hide(outcome.ErrorMessage)
	}

	// Capture post-turn git diff snapshot before teardown releases the sandbox/target.
	if isCompleted && effectiveCwd != "" && !turnRecord.PlanMode {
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

	// Complete turn-end teardown (Cloud Drive sync, git push/capture) and release turn leases
	// BEFORE emitting turn_completed / setting ThreadStatusIdle so the UI stays running until
	// teardown finishes and follow-up sends never hit spurious 409 turn_already_active (TON-283).
	runBeforeRelease()
	m.res.release(finalStatus, finalErr)

	durMS := time.Since(m.startedAt).Milliseconds()
	completedAt := time.Now().UTC().Format(time.RFC3339Nano)
	tell, summary, cut := "", "", false
	var goOn db.GoOn
	var answers []db.ChatAnswer
	answer := func(status db.ChatAnswerStatus, text string) {
		sources := append([]*protocol.MessageSource{turnRecord.Source}, m.allSteerSources()...)
		answers = db.ChatAnswersFor(thread, turnRecord.ID, status, text, finalErr, sources...)
	}
	end := func(status protocol.TurnStatus, code, msg string, threadStatus protocol.ThreadStatus) {
		update = c.writeTurnEnd(ctx, turnEnd{events: m.normalizer, threadID: thread.ID, turnID: turnRecord.ID, turnIndex: turnRecord.TurnIndex, status: status, code: code, message: msg,
			durationMS: durMS, thread: threadStatus, tell: tell, summary: summary, answers: answers, cut: cut, agentStopped: cut && m.agents.Ended(agentExitWait), goOn: goOn})
	}

	switch {
	case planDecided:
		// The user approved or revised this turn's plan while it was still live; DecidePlan
		// stopped the harness to hand the thread to the next turn. The plan was the turn's
		// result, so it ends as completed. Background work it was still waiting on is moot.
		m.normalizer.FinalizeOpenTasks(ctx, protocol.BackgroundTaskStopped)
		finalUsage := outcome.Usage
		if finalUsage == nil {
			finalUsage = m.normalizer.LastUsage()
		}
		answer(db.ChatAnswerCompleted, "")
		end(protocol.TurnStatusCompleted, "", "", protocol.ThreadStatusIdle)
		_, _ = m.normalizer.Emit(ctx, protocol.StreamEvent{
			Type:        "turn_completed",
			TurnID:      turnRecord.ID,
			ReadTurnIDs: m.reading.earlier(),
			CompletedAt: completedAt,
			DurationMS:  &durMS,
			Usage:       finalUsage,
			StopReason:  turnblocks.PlanDecidedStopReason,
		})
		_ = c.store.UpdateThreadStatus(ctx, thread.ID, protocol.ThreadStatusIdle)

	case isCancelled:
		code, msg, reason := "", "", "cancelled"
		if m.shutdown.Load() {
			// The server ended it (shutdown, drain cap), not the user: resumable, the next
			// message continues the same native session.
			cut, goOn = true, c.goOnAs(m, thread.TargetID)
			m.normalizer.InterruptOpenTasks(ctx)
			code, msg, reason = ServerRestartedCode, ServerRestartedMessage, ServerRestartedCode
		} else {
			m.normalizer.FinalizeOpenTasks(ctx, protocol.BackgroundTaskStopped)
			answer(db.ChatAnswerNothingToDo, "")
			tell = crewStatusCancelled
		}
		end(protocol.TurnStatusCancelled, code, msg, protocol.ThreadStatusIdle)
		_, _ = m.normalizer.Emit(ctx, protocol.StreamEvent{
			Type:        "turn_cancelled",
			TurnID:      turnRecord.ID,
			ReadTurnIDs: m.reading.earlier(),
			Reason:      reason,
			Code:        code,
			Message:     msg,
			CompletedAt: completedAt,
			Unread:      !m.reading.has(),
		})
		_ = c.store.UpdateThreadStatus(ctx, thread.ID, protocol.ThreadStatusIdle)

	case isFailed:
		if !m.shutdown.Load() {
			tell, summary = "failed", outcome.ErrorMessage
			answer(db.ChatAnswerFailed, "")
		} else {
			cut = true
		}
		m.normalizer.InterruptOpenTasks(ctx)
		classified, ours := m.overRunLimit() // written for the person
		if !ours {
			classified = c.classifyErrorForTurn(ctx, thread, turnRecord.ID, turnReq, m, outcome.ErrorCode, outcome.ErrorMessage, outcome.Failure)
		}
		money := c.moneyStopOf(ctx, m, thread, classified.Code)
		end(protocol.TurnStatusFailed, classified.Code, classified.Message, protocol.ThreadStatusError)
		_, _ = m.normalizer.Emit(ctx, protocol.StreamEvent{
			Type:        "turn_failed",
			TurnID:      turnRecord.ID,
			ReadTurnIDs: m.reading.earlier(),
			Code:        classified.Code,
			Message:     classified.Message,
			ErrorKind:   firstNonEmptyStr(string(classified.Kind), string(turnerror.OfCode(classified.Code))),
			ResetsAt:    firstNonEmptyStr(money.resetsAt, classified.ResetsAt),
			RaisedBy:    money.raisedBy,
			CompletedAt: completedAt,
		})
		_ = c.store.UpdateThreadStatus(ctx, thread.ID, protocol.ThreadStatusError)

	default:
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
		nextThreadStatus, wakeStatus := protocol.ThreadStatusIdle, "completed"
		if hasProposedPlan {
			nextThreadStatus, wakeStatus = protocol.ThreadStatusAwaitingPlan, "plan_proposed"
		}
		text := strings.TrimSpace(outcome.FinalText)
		if text == "" {
			text = strings.TrimSpace(m.normalizer.AccumulatedText())
		}
		text = m.normalizer.Answer(!thread.IsCaptain || turnRecord.Source.FromPerson(), text)
		answer(db.ChatAnswerCompleted, text) // also when the server stops: the next one sends it
		if !m.shutdown.Load() {
			tell, summary = wakeStatus, text
		}
		end(protocol.TurnStatusCompleted, "", "", nextThreadStatus)
		_, _ = m.normalizer.Emit(ctx, protocol.StreamEvent{
			Type:        "turn_completed",
			TurnID:      turnRecord.ID,
			ReadTurnIDs: m.reading.earlier(),
			CompletedAt: completedAt,
			DurationMS:  &durMS,
			Usage:       finalUsage,
			StopReason:  outcome.StopReason,
		})
		_ = c.store.UpdateThreadStatus(ctx, thread.ID, nextThreadStatus)

		// Re-title after the first turn only when the launch-time title attempt didn't run or
		// produced nothing usable (the title is still default). autoTitleAsync also skips a
		// thread whose title is still being generated, so one first turn costs one generation.
		if !thread.IsCaptain && turnRecord.TurnIndex <= 1 && strings.TrimSpace(turnRecord.UserMessage) != "" {
			if latest, err := c.store.GetThread(ctx, thread.ID); err == nil && (latest.TitleSource == "" || latest.TitleSource == "default") {
				go c.autoTitleAsync(latest, execTarget, turnReq, nil, turnRecord.UserMessage)
			}
		}
	}

	broadcastSnapshot = true
}
