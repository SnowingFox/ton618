package turn

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/SnowingFox/ton618/server/internal/gitperson"
	"github.com/SnowingFox/ton618/server/internal/harness"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// launchTurn performs the slow part of starting a turn off the request path, then starts the
// harness and hands the live turn to finishTurn.
func (c *Coordinator) launchTurn(turnCtx context.Context, l turnLaunch) {
	defer func() {
		if r := recover(); r != nil {
			panicErr := fmt.Errorf("start turn panicked: %v", r)
			code := classifyLaunchFailure(l.tgtCfg.MachineID != "", "start_turn_failed", panicErr)
			c.failLaunch(l, code, panicErr)
		}
	}()
	ctx := turnCtx
	thread, input := l.thread, l.input

	res := &turnResources{}
	c.cfgMu.RLock()
	tracer := c.turnTracer
	tokens := c.turnTokens
	c.cfgMu.RUnlock()
	if tracer != nil {
		res.traceID, res.span, res.finish = tracer.StartTurn(thread, l.turnRecord.ID)
	}
	c.mu.Lock()
	l.m.res = res
	l.m.isCloudMachine = remoteTarget(l.tgtCfg)
	l.m.targetName = l.tgtCfg.Name
	if !remoteTarget(l.tgtCfg) {
		l.m.nodeID = l.tgtCfg.NodeID
	}
	if l.tgtCfg.NodeID != "" {
		l.m.runNode = l.tgtCfg.NodeID // a woken cloud machine's node is known only now
	}
	c.mu.Unlock()
	added, err := c.takeAdded(ctx, l)
	if err != nil {
		c.failBeforeAgent(ctx, l, err)
		return
	}
	// Until the harness starts (machine wake, clone, worktree), messages sent to the thread are
	// queued on the turn and folded into its prompt, instead of waiting on the launch.
	// A Cloud turn begins with that once it holds its sandbox, one on a computer once that answers (storesMessages).
	l.m.openPending()
	// machineCLI puts the synced `ton` CLI first on a cloud machine's agent PATH (or a person's computer).
	var machineCLI machineCLIPath

	l.gitTarget = l.tgtCfg
	if err := c.deviceReady(ctx, &l); err != nil {
		c.failBeforeAgent(ctx, l, err)
		return
	}
	ctx = gitperson.With(ctx, GitPerson(ctx, c.store, thread, input.UserID, input.Source))
	ctx = c.withGitTurn(ctx, l, res)
	if !c.checkGitAccess(ctx, l, thread, res) {
		return
	}

	// Cloud sandbox (TON-203 / TON-217): resolve ownership to the main/root thread, serialize
	// cold-start/attach setup per owner thread, resume or start the owner's sandbox, inject
	// (or attach directly when a side thread joins an already-running main sandbox), and hold
	// a refcounted lease for the turn.
	var cloud *cloudLaunch
	if isCloudTarget(l.tgtCfg) {
		cl, cliPath, ok := c.prepareCloudLaunch(ctx, &l, &thread, res, tokens)
		if !ok {
			return
		}
		cloud = cl
		machineCLI = cliPath
	}

	// Managed cloud machine: wake it (admission, scheduling, restore) and hold a run lease for
	// the whole turn, including turn_waiting on background tasks. Persistent devboxes skip this.
	if l.tgtCfg.MachineID != "" {
		cliPath, ok := c.prepareMachineLaunch(ctx, &l, thread, res)
		if !ok {
			return
		}
		machineCLI = cliPath
	}

	ws, ok := c.resolveLaunchWorkspace(ctx, l, &thread, cloud, res)
	if !ok {
		return
	}

	rc, ok := c.resolveLaunchRoute(ctx, l, thread, cloud, res, tokens)
	if !ok {
		return
	}

	// Someone's own computer: the server's `ton` for this agent only (TON-370).
	var ownCLI runtimeCLIEnv
	if cloud == nil && l.tgtCfg.MachineID == "" {
		ownCLI = c.prepareRuntimeCLI(ctx, l, res)
		machineCLI = ownCLI.path
	}

	assembled, ok := c.assembleLaunchPromptAndEnv(ctx, l, thread, &input, ws, &rc, cloud, machineCLI, res, tokens)
	if !ok {
		return
	}

	execTarget, tgtCfg := l.execTarget, l.tgtCfg
	resumeAt := strings.TrimSpace(thread.ResumeSessionAt)
	forkOnResume := resumeAt != "" && strings.TrimSpace(thread.HarnessSessionID) != ""
	turnRecord := l.turnRecord
	norm := l.norm

	extraEnv := assembled.extraEnv
	if cloud != nil {
		if dir := sandboxDriveDir(cloud); dir != "" {
			if _, ok := c.driveCaptainForSync(ctx, thread); ok {
				if extraEnv == nil {
					extraEnv = map[string]string{}
				}
				extraEnv["TON618_DRIVE_DIR"] = dir
			}
		}
	}
	codexCommand, shellEnv := ownCLI.apply(thread.Harness, extraEnv)
	if cloud == nil && l.tgtCfg.MachineID == "" {
		vars, leftOut, verr := c.projectVariablesFor(ctx, thread, extraEnv)
		if ctx.Err() != nil {
			c.failLaunch(l, "", nil)
			return
		}
		if verr != nil {
			c.failLaunch(l, "start_turn_failed", verr)
			return
		}
		l.m.projectVars = vars
		if note := leftOutVariablesNote(leftOut); note != "" {
			assembled.systemInstructions = strings.TrimSpace(assembled.systemInstructions + "\n\n" + note)
		}
	}
	c.evictWarmForOtherUser(thread, rc.actingUserID)
	turnReq := harness.TurnRequest{
		ThreadID:           thread.ID,
		TurnID:             turnRecord.ID,
		TargetID:           thread.TargetID,
		Mode:               assembled.mode,
		ReadOnly:           assembled.readOnly,
		AutoProceedPlans:   autoProceedPlans(thread),
		Model:              thread.ModelKey,
		RouteKind:          rc.routeInfo.RouteKind,
		RouteMeta:          rc.routeInfo.Meta,
		Effort:             thread.Effort,
		FastMode:           thread.FastMode,
		Cwd:                ws.effectiveCwd,
		ExtraDirs:          ws.folders.Dirs(),
		ProviderSessionID:  thread.HarnessSessionID,
		ResumeSessionAt:    resumeAt,
		ForkSession:        forkOnResume,
		SystemInstructions: assembled.systemInstructions,
		MCPServers:         rc.mcpServers,
		PermissionMode:     thread.PermissionMode,
		ExtraEnv:           extraEnv,
		CodexCommand:       codexCommand,
		ShellEnv:           shellEnv,
		UsageBaseline:      c.loadUsageBaseline(ctx, thread),
	}

	// Conversation continuity (TON-141). The harness's own session holds the full
	// conversation; prefer it. When the thread moved to another machine on the same harness,
	// move its session file over so the harness resumes natively. When there is no session to
	// resume (another agent or model, a lost file), carry the transcript into the new session.
	// Keep pending queueing open while carry-over runs (summarization / session move can take
	// 90-150s) so follow-up steers queue immediately instead of hitting liveTurn's 30s launchWait.
	l.m.newDisk = cloud != nil && !cloud.started.Reused && !cloud.started.Resumed
	carry := c.prepareCarryover(ctx, &thread, execTarget, &turnReq, turnRecord, l.m, norm)
	// A side thread's first turn starts with its parent's conversation (TON-163).
	if assembled.readOnly && carry.prefix == "" && strings.TrimSpace(thread.HarnessSessionID) == "" {
		carry.prefix = c.parentCarryoverPrefix(ctx, thread, turnRecord.ID, turnReq.RouteMeta.ContextWindow, norm)
	}
	if ctx.Err() != nil {
		c.failLaunch(l, "", nil)
		return
	}

	// A session the route under-reports never auto-compacts on its own: compact it now, while
	// messages sent meanwhile still queue for this turn (TON-329).
	c.compactBeforeTurn(ctx, thread, execTarget, turnReq, turnRecord.ID, input.Message, norm, res)
	if ctx.Err() != nil {
		c.failLaunch(l, "", nil)
		return
	}

	c.shortenSession(ctx, thread, execTarget, &turnReq)
	earlier, earlierFiles := c.takeAlong(ctx, l, input)
	foldPending(ctx, nil, turnRecord.ID, &input, added) // they came before all that follows
	c.takeNotes(ctx, l, &input)
	// Messages sent while setup or carry-over ran are folded into this turn's prompt and
	// attachments right before the harness starts.
	if pending := l.m.drainPending(); len(pending) > 0 {
		for _, p := range pending {
			l.m.rememberSteerSource(p.steerID, p.source)
			if p.held {
				l.m.reading.add(nil, []string{p.steerID})
			}
		}
		foldPending(context.Background(), norm, turnRecord.ID, &input, pending)
	}

	input.Attachments = append(earlierFiles, input.Attachments...)
	harnessAttachments, cleanupAttachments, hydErr := c.hydrateAttachmentsForHarness(ctx, thread, rc.actingUserID, execTarget, input.Attachments)
	if hydErr != nil {
		cleanupAttachments(context.Background())
		c.failLaunch(l, "invalid_attachment", hydErr)
		return
	}
	res.addCleanup(cleanupAttachments)

	isSlashCmd := harness.IsSlashCommand(input.Message)
	prompt := input.Message
	if !isSlashCmd {
		if replyPrefix := formatReplyPromptPrefix(input.ReplyTo); replyPrefix != "" {
			prompt = replyPrefix + prompt
		}
		if input.Source == nil {
			prompt = assembled.workstreamPrefix + prompt
		}
	}
	if input.PromptPrefix != "" {
		prompt = input.PromptPrefix + prompt
	}
	cutNote := c.noteAfterCut(ctx, thread.ID, input.Message)
	prompt = assembled.botPromptPrefix + cutNote + earlier + prompt + assembled.briefNote

	turnReq.Missed = carry.missed
	turnReq.Prompt = carry.missed + carry.prefix + prompt
	turnReq.Attachments = harnessAttachments
	turnReq.ResumeFallback = carry.fallback
	turnReq.Agents = &l.m.agents // from here on: what prepared the session was not the agent
	l.m.carried.Store(carry.carried)
	l.m.reading.then(func() {
		c.codeTold(context.WithoutCancel(ctx), cloud, thread.ID)
		c.agentWasTold(context.WithoutCancel(ctx), thread.ID, cutNote)
	})
	makeCallbacks := c.buildTurnCallbacksFactory(thread, turnRecord, turnReq, l.m, norm, assembled.readOnly)
	harnessStart := time.Now()
	active, err := c.startAgent(ctx, &l, turnReq, func() harness.Callbacks {
		return makeCallbacks(strings.TrimSpace(turnReq.ProviderSessionID) != "")
	})
	if err != nil {
		c.failBeforeAgent(ctx, l, err)
		return
	}
	execTarget = l.execTarget // a new one when the computer was away meanwhile

	res.addSpan("harness.start", harnessStart, nil, map[string]any{"harness": string(thread.Harness), "targetKind": string(tgtCfg.Kind)})
	c.mu.Lock()
	l.m.active = active
	l.m.execTarget = execTarget
	c.mu.Unlock()
	l.m.markLaunched()
	if ctx.Err() != nil {
		// Cancelled while the process was starting: stop it; finishTurn records the outcome.
		_ = active.Cancel(context.Background())
	}

	if l.shouldAutoTitle && strings.TrimSpace(input.Message) != "" {
		go c.autoTitleAsync(thread, execTarget, turnReq, active, input.Message)
	}

	if cloud != nil && !assembled.readOnly {
		// Nothing may live only in a sandbox: sync Captain Drive artifacts and push the thread's
		// branch when the turn ends, while the sandbox is still held (finishTurn runs it before
		// releasing resources, on its own timeout; the shared release context is short). Side
		// threads are read-only and never sync or push.
		pushThread, pushCwd := thread, ws.effectiveCwd
		l.m.beforeRelease = func() {
			c.syncCloudDriveTurnEnd(cloud, pushThread)
			c.pushCloudBranch(cloud, pushThread, pushCwd, turnRecord, assembled.git)
			c.copySession(cloud, pushThread, turnRecord.ID)
		}
	}
	c.finishTurn(ctx, l.m, l.runner, makeCallbacks, thread, turnRecord, execTarget, ws.effectiveCwd, turnReq)
}

func (c *Coordinator) buildTurnCallbacksFactory(
	thread protocol.Thread,
	turnRecord protocol.TurnRecord,
	turnReq harness.TurnRequest,
	m *managedTurn,
	norm *Normalizer,
	readOnly bool,
) func(suppressMissingSessionErr bool) harness.Callbacks {
	return func(suppressMissingSessionErr bool) harness.Callbacks {
		return harness.Callbacks{
			OnEvent: func(ev protocol.StreamEvent) {
				if ev.Type == "error" && (ev.Message != "" || ev.Code != "") {
					if suppressMissingSessionErr && isMissingProviderSessionError(ev.Message) && !norm.HasVisibleOutput() {
						return
					}
					classified := c.classifyErrorForTurn(context.Background(), thread, turnRecord.ID, turnReq, m, ev.Code, ev.Message, harness.APIFailure{})
					ev.Code = classified.Code
					ev.Message = classified.Message
				}
				if ev.Type == "turn_steered" {
					if ev.Source == nil {
						ev.Source = m.steerSource(ev.SteerID)
					}
					ev.FromPerson = ev.Source == nil && (ev.FromPerson || m.steerPerson(ev.SteerID))
					if ev.Intent == "" {
						ev.Intent = m.steerIntent(ev.SteerID, ev.MergedSteerIDs)
					}
					if ev.ReplyTo == nil {
						ev.ReplyTo = m.steerReplyTo(ev.SteerID, ev.MergedSteerIDs)
					}
					if prefixes := m.steerReplyPrefixesFor(ev.SteerID, ev.MergedSteerIDs); len(prefixes) > 0 {
						ev.Text = stripSteerReplyPrefixes(ev.Text, prefixes)
						ev.SteerText = stripSteerReplyPrefixes(ev.SteerText, prefixes)
					}
					if len(ev.Attachments) > 0 {
						ev.Attachments = compactBlobAttachmentsForEvent(thread.ID, ev.Attachments)
					}
				}
				_, _ = norm.Emit(context.Background(), ev)
				if ev.Type == "turn_steered" {
					c.steersRead(m, append([]string{ev.SteerID}, ev.MergedSteerIDs...)...)
				} else if agentSpoke(ev) {
					c.promptTaken(m)
				}
				if ev.Type == "plan_proposed" && ev.Status != string(protocol.PlanProceeding) && ev.PlanID != "" {
					m.heldPlanID.Store(ev.PlanID)
				}
				if ev.Type == "plan_proposed" && ev.Status != string(protocol.PlanProceeding) &&
					!thread.IsCaptain && strings.TrimSpace(thread.CaptainID) != "" {
					sum := strings.TrimSpace(ev.Title)
					if sum == "" {
						sum = strings.TrimSpace(ev.Overview)
					}
					if sum == "" {
						sum = "Plan proposed for review"
					}
					c.maybeNotifyCaptainCrewEvent(context.Background(), thread, "plan_proposed", sum)
				}
			},
			OnSessionID: func(sessionID string) {
				m.reading.inSession(sessionID)
				if turnReq.ForkInto != "" || turnReq.Missed != "" { // stopped before the prompt is in it, the thread goes on as before
					m.reading.then(func() {
						if turnReq.ForkInto != "" {
							c.nameOldSession(m, thread.Harness, turnReq.ProviderSessionID)
						}
						c.persistSessionID(context.Background(), thread.ID, sessionID)
					})
					return
				}
				c.persistSessionID(context.Background(), thread.ID, sessionID)
			},
			OnPromptTaken: func() { c.promptTaken(m) },
			OnApproval: func(cbCtx context.Context, req harness.ApprovalRequest) (string, error) {
				if readOnly {
					// Second line of defence for side threads (TON-163): whatever the harness
					// asks to do beyond reading is refused, never shown for approval.
					return string(protocol.ApprovalDecisionDeny), nil
				}
				return c.handleApprovalCallback(cbCtx, thread.ID, turnRecord.ID, norm, req)
			},
			OnQuestion: func(cbCtx context.Context, req harness.QuestionRequest) (map[string][]string, bool, error) {
				if readOnly {
					// A side thread asks in its reply: no question tray beside the main one.
					return nil, true, nil
				}
				return c.handleQuestionCallback(cbCtx, thread.ID, turnRecord.ID, norm, req)
			},
			LookupTask: func(id, title string) *protocol.BackgroundTask {
				return c.lookupThreadTask(context.Background(), thread.ID, id, title)
			},
			UpdatePriorTask: func(task protocol.BackgroundTask, ev protocol.StreamEvent) {
				c.updatePriorTask(context.Background(), thread.ID, task, ev)
			},
		}
	}
}
