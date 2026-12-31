package api

import (
	"context"
	"net/http"
	"strings"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/harness"
	"github.com/SnowingFox/ton618/server/internal/hiddentoken"
	"github.com/SnowingFox/ton618/server/internal/machines/lifecycle"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/target"
	"github.com/SnowingFox/ton618/server/internal/turn"
)

func (s *Server) handleCreateThread(w http.ResponseWriter, r *http.Request) {
	var in struct {
		ProjectID       string `json:"projectId"`
		TargetID        string `json:"targetId"`
		MachineID       string `json:"machineId"`
		RunOn           string `json:"runOn"`           // "cloud" | "target" (cloud sandbox when Cloud is on; legacy lazy cloud machine otherwise)
		CarryLocal      bool   `json:"carryLocal"`      // explicit opt-in (TON-213): upload local folder / git overlay on first cloud turn
		LocalWorkSource string `json:"localWorkSource"` // what the person agreed to bring (GET local-work)
		MachineSize     string `json:"machineSize"`     // optional size for lazy cloud machine
		MachineProvider string `json:"machineProvider"` // optional provider for lazy cloud machine
		Visibility      string `json:"visibility"`      // "workspace" | "private"
		Cwd             string `json:"cwd"`
		Branch          string `json:"branch"`
		BaseBranch      string `json:"baseBranch"`
		CreateWorktree  bool   `json:"createWorktree"`
		IssueID         string `json:"issueId"`
		// FlowID + FlowStep link the new (crew) thread to a step of its captain's flow; with
		// IssueID the step also links that issue. A step key that does not exist yet is added.
		FlowID   string `json:"flowId"`
		FlowStep string `json:"flowStep"`
		// OutcomeID (OC-n or id): this crew works for that outcome of its captain, though it is
		// not on the plan flow (TON-185). Without it (or the plan flow) a crew never counts.
		OutcomeID          string                    `json:"outcomeId"`
		Title              string                    `json:"title"`
		Harness            protocol.HarnessID        `json:"harness"`
		ModelKey           string                    `json:"modelKey"`
		RouteID            string                    `json:"routeId"`
		Effort             protocol.EffortLevel      `json:"effort"`
		FastMode           bool                      `json:"fastMode"`
		PlanMode           bool                      `json:"planMode"`
		PermissionMode     string                    `json:"permissionMode"`
		IsCaptain          bool                      `json:"isCaptain"`
		CaptainID          string                    `json:"captainId"`
		CaptainDescription string                    `json:"captainDescription"`
		CaptainAvatar      *protocol.CaptainAvatar   `json:"captainAvatar"`
		InitialMessage     string                    `json:"initialMessage"`
		Attachments        []protocol.TurnAttachment `json:"attachments"`
		Sandbox            string                    `json:"sandbox"` // cloud crew: "new" (default), "share", or the crew thread to share with (TON-430)
		messageShares
	}
	if err := decodeText(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}

	ctx := r.Context()
	wsID, callerUserID := s.machineWorkspace(r)
	targetID := strings.TrimSpace(in.TargetID)
	machineID := strings.TrimSpace(in.MachineID)
	cwd := strings.TrimSpace(in.Cwd)
	branch := strings.TrimSpace(in.Branch)
	baseBranch := strings.TrimSpace(in.BaseBranch)
	harnessID := in.Harness
	modelKey := strings.TrimSpace(in.ModelKey)
	routeID := strings.TrimSpace(in.RouteID)

	// Load owning bot for crew inheritance when spawning under a bot/captain.
	var owningBot *protocol.Thread
	actor := s.integrationActor(r)
	botLookupID := strings.TrimSpace(in.CaptainID)
	if threadCodeRe.MatchString(botLookupID) {
		th, ok := s.lookupThreadCode(ctx, auth.FromContext(ctx), botLookupID)
		if !ok || (!th.IsCaptain && (actor.ID == "" || th.ID != actor.ID)) {
			threadCodeNotFound(w, botLookupID)
			return
		}
		botLookupID = th.ID
		in.CaptainID = th.ID
	}
	// An integration thread (TON-75) acts as its captain: crew it starts are the captain's crew,
	// with the integration thread recorded as their origin so updates go back there.
	originThreadID := ""
	if actor.ID != "" {
		if botLookupID == "" || botLookupID == actor.ID || botLookupID == actor.IntegrationBotID {
			if !in.IsCaptain {
				botLookupID = actor.IntegrationBotID
				in.CaptainID = actor.IntegrationBotID
				originThreadID = actor.ID
			}
		}
	} else if p := auth.FromContext(ctx); p.Kind == auth.PrincipalTurn {
		if botLookupID == "" && !in.IsCaptain {
			botLookupID = p.ThreadID
		} else if botLookupID != p.ThreadID {
			if s.db == nil {
				botLookupID = ""
			} else if own, err := s.db.GetThread(ctx, p.ThreadID); err != nil || own.CaptainID == "" || botLookupID != own.CaptainID {
				botLookupID = ""
			}
		}
	} else if botLookupID == "" && !in.IsCaptain && isCaptainAgent(ctx) {
		// As with a turn token: what an agent of a captain starts is crew, or it could only read it afterwards (TON-620).
		botLookupID = strings.TrimSpace(r.Header.Get(ActingThreadHeader))
		in.CaptainID = botLookupID
	}
	if botLookupID != "" && s.db != nil {
		if b, err := s.db.GetThread(ctx, botLookupID); err == nil && b.IsCaptain && (b.WorkspaceID == "" || b.WorkspaceID == wsID) {
			owningBot = &b
		}
	}
	if owningBot != nil {
		// Crew defaults: explicit request > the bot's crew config > the bot thread itself
		// (empty crew config means "same as bot") > project defaults (applied further down).
		// An owner's explicit runOn=cloud asks for a new machine; turn tokens cannot use one.
		d := crewDefaultsFor(*owningBot)
		explicitCloud := strings.EqualFold(strings.TrimSpace(in.RunOn), "cloud") && auth.FromContext(ctx).Kind != auth.PrincipalTurn
		if targetID == "" && machineID == "" && !explicitCloud {
			// If a stale CrewTargetID points to Cloud while Cloud is off, fall back to the bot's own target.
			if d.machineID == "" && d.targetID != "" && d.targetID != owningBot.TargetID && isCloudTargetID(d.targetID) && !s.cloudOn(ctx) {
				d.targetID = strings.TrimSpace(owningBot.TargetID)
				d.runOn = ""
			}
			machineID, targetID = d.machineID, d.targetID
			if targetID == "" && machineID == "" && strings.TrimSpace(in.RunOn) == "" && d.runOn != "" {
				in.RunOn = d.runOn
			}
		}
		if harnessID == "" {
			harnessID = d.harness
		}
		// A model travels with its route, and only to the harness it was picked for.
		if d.modelHarness == "" || harnessID == d.modelHarness {
			if modelKey == "" {
				modelKey = d.modelKey
				if routeID == "" {
					routeID = d.routeID
				}
			} else if routeID == "" && modelKey == d.modelKey {
				routeID = d.routeID
			}
		}
		if in.Effort == "" {
			in.Effort = d.effort
		}
	}

	if !s.projectAccessibleBy(r, in.ProjectID) {
		writeError(w, http.StatusNotFound, "not_found", "project not found")
		return
	}
	// A cloud project (no device, TON-74) runs in the cloud unless the request names a target or
	// machine.
	if strings.TrimSpace(in.RunOn) == "" && targetID == "" && machineID == "" && strings.TrimSpace(in.ProjectID) != "" && (s.cloudOn(ctx) || s.machines != nil) {
		if proj, err := s.db.GetProject(ctx, in.ProjectID); err == nil && proj.WorkspaceID == wsID && strings.TrimSpace(proj.TargetID) == "" {
			in.RunOn = "cloud"
		}
	}

	if strings.EqualFold(strings.TrimSpace(in.RunOn), "cloud") && machineID == "" && targetID == "" {
		place, projectID := newSandbox, in.ProjectID
		if !s.cloudOn(ctx) {
			place = newCloudMachine
		}
		if strings.TrimSpace(projectID) == "" && owningBot != nil {
			projectID = owningBot.ProjectID
		}
		if s.refusePlace(ctx, w, projectID, place) {
			return
		}
	}

	// Cloud (TON-203): runOn == "cloud" binds the workspace cloud target; the first turn starts
	// the thread's sandbox. Turn tokens may only when their own thread runs in the cloud.
	if strings.EqualFold(strings.TrimSpace(in.RunOn), "cloud") && machineID == "" && targetID == "" && s.cloudOn(ctx) {
		if !s.turnMayUseCloud(ctx, auth.FromContext(ctx)) {
			writeError(w, http.StatusForbidden, "forbidden", "turn tokens can start cloud threads only from a cloud thread")
			return
		}
		tid, ok := s.cloudTargetFor(ctx, w, r, wsID)
		if !ok {
			return
		}
		targetID = tid
	}

	// Legacy lazy cloud machine (Cloud off, machines on): create a sleeping cloud machine attached
	// to this thread/project (starts on first run).
	if strings.EqualFold(strings.TrimSpace(in.RunOn), "cloud") && machineID == "" && targetID == "" {
		if s.machines == nil {
			writeError(w, http.StatusServiceUnavailable, protocol.CloudErrUnavailable, "Cloud is not enabled on this server")
			return
		}
		autoName := strings.TrimSpace(in.Title)
		if autoName == "" || autoName == "New Thread" {
			autoName = "Cloud machine"
		}
		createdMachine, mErr := s.machines.Create(ctx, lifecycle.CreateInput{
			WorkspaceID: wsID,
			OwnerUserID: callerUserID,
			Name:        autoName,
			ProjectID:   strings.TrimSpace(in.ProjectID),
			Size:        strings.TrimSpace(in.MachineSize),
			Provider:    strings.TrimSpace(in.MachineProvider),
			Start:       false,
		})
		if mErr != nil {
			writeMachineError(w, mErr)
			return
		}
		machineID = createdMachine.ID
		targetID = createdMachine.TargetID
	}

	if machineID != "" && targetID == "" {
		// A thread on a cloud machine runs on the machine's own target; the machine may be
		// asleep (it wakes when the first turn starts).
		mt, ok := s.machineTargetForThread(ctx, w, r, machineID)
		if !ok {
			return
		}
		if targetID != "" && targetID != mt {
			writeError(w, http.StatusBadRequest, "validation_error", "targetId does not belong to machineId")
			return
		}
		targetID = mt
	} else if machineID != "" && strings.TrimSpace(in.TargetID) != "" {
		mt, ok := s.machineTargetForThread(ctx, w, r, machineID)
		if !ok {
			return
		}
		if targetID != mt {
			writeError(w, http.StatusBadRequest, "validation_error", "targetId does not belong to machineId")
			return
		}
	}

	// foreignCheckout: the thread's project lives on another target and has a repo URL, so a
	// requested worktree is created by the coordinator once the checkout exists.
	foreignCheckout := false
	var linkedIssue *protocol.Issue
	if issueRef := strings.TrimSpace(in.IssueID); issueRef != "" {
		iss, ok := s.loadWritableIssue(w, r, wsID, issueRef)
		if !ok {
			return
		}
		linkedIssue = &iss
		if strings.TrimSpace(in.ProjectID) == "" && iss.ProjectID != "" {
			in.ProjectID = iss.ProjectID
		}
		if branch == "" && in.CreateWorktree {
			prefix := ""
			if owningBot != nil && owningBot.BotConfig != nil {
				prefix = owningBot.BotConfig.BranchPrefix
			}
			branch = deriveIssueBranchName(prefix, iss.Code, iss.Title)
		}
	}
	// A bot's crew work in the bot's project unless the request (or its issue) names one.
	if strings.TrimSpace(in.ProjectID) == "" && owningBot != nil {
		in.ProjectID = owningBot.ProjectID
	}

	if strings.TrimSpace(in.ProjectID) != "" {
		if proj, err := s.db.GetProject(ctx, in.ProjectID); err == nil && proj.WorkspaceID == wsID {
			if targetID == "" {
				targetID = proj.TargetID
			}
			// On another target the coordinator clones the project's repo at turn start
			// (ensureProjectCheckoutOnTarget) and branches the worktree off it there.
			foreignCheckout = targetID != proj.TargetID && strings.TrimSpace(proj.RepoURL) != ""
			switch {
			case !isCloudTargetID(targetID):
				// The project's folder on this device, by the rule the turn uses (TON-367).
				cwd = s.storedProjectFolder(ctx, protocol.Thread{WorkspaceID: wsID, ProjectID: proj.ID, TargetID: firstNonEmptyStr(targetID, db.DefaultLocalTargetID), Cwd: cwd, CreatedByUserID: callerUserID, IsCaptain: in.IsCaptain})
			case sameDirPath(cwd, proj.Cwd):
				cwd = "" // a device path doesn't exist in a sandbox
			}
			if branch == "" && in.CreateWorktree {
				branch = proj.DefaultBranch
			}
			if harnessID == "" {
				harnessID = proj.DefaultHarness
			}
			if modelKey == "" {
				modelKey = proj.DefaultModelKey
			}
			if routeID == "" {
				routeID = proj.DefaultRouteID
			}
		}
	}
	if targetID == "" {
		targetID = db.DefaultLocalTargetID
	}
	if s.refusePlace(ctx, w, in.ProjectID, targetID) || s.refuseSharedReader(ctx, w, in.ProjectID, in.CaptainID) ||
		s.refuseOnlyYouSharing(ctx, w, in.ProjectID, strings.TrimSpace(in.Visibility) == "workspace") {
		return
	}
	bring, ok := s.askedLocalWork(w, r, in.CarryLocal, in.LocalWorkSource, protocol.Thread{WorkspaceID: wsID, ProjectID: strings.TrimSpace(in.ProjectID), Cwd: strings.TrimSpace(in.Cwd)}, targetID)
	if !ok {
		return
	}
	// Check the effective route, including a captain's crew or project default.
	if !s.refuseForeignPersonalRoute(w, r, wsID, routeID) {
		return
	}
	if targetID != "" && machineID == "" {
		if tgt, err := s.db.GetTarget(ctx, targetID); err == nil && ((tgt.WorkspaceID != "" && tgt.WorkspaceID != wsID) || !s.targetUsableBy(ctx, auth.FromContext(ctx), tgt)) {
			writeError(w, http.StatusNotFound, "not_found", "target not found")
			return
		}
	}
	if !s.turnThreadCreate(w, r, targetID, &in.PermissionMode, &in.CaptainID, &in.IsCaptain) {
		return
	}
	// TON-200: an Official pick is refused on a server without Official; an inherited Official
	// default (project, captain crew config) is dropped so the harness default runs instead.
	if !s.refuseOfficialOff(w, in.RouteID, in.ModelKey) {
		return
	}
	modelKey, routeID = s.dropOfficialDefault(modelKey, routeID)
	// The model must run on its route with this harness (TON-144); crew are created here too.
	if !s.refuseIncompatibleModel(w, r, harnessOrDefault(harnessID, s.cfg.DefaultHarness), routeID, modelKey) {
		return
	}
	// A turn token's captain was pinned by turnThreadCreate (its own thread, its captain, or the
	// captain an integration thread answers for); a chat-started turn may act for someone who
	// can't open that captain in the app, and still starts its crew (TON-134).
	if auth.FromContext(ctx).Kind != auth.PrincipalTurn && !s.threadRefAccessible(r, in.CaptainID) {
		writeError(w, http.StatusNotFound, "not_found", "captain not found")
		return
	}
	// A crew thread is driven by its captain's agent: starting one under a captain is a change
	// to that captain (TON-116). Turn tokens were already pinned to their own crew above.
	if strings.TrimSpace(in.CaptainID) != "" && !s.threadRefWritable(r, in.CaptainID) {
		writeReadOnly(w)
		return
	}
	// Never spend before approval (TON-169, TON-288): crew on an outcome's plan, named with
	// --outcome, or assigned to a plan issue wait for live budget availability. Agents are the
	// captain's turn token AND its local CLI (local owner + acting-thread header).
	if owningBot != nil && s.isAgentRequestFor(r, *owningBot) {
		linkedIssueID := ""
		if linkedIssue != nil {
			linkedIssueID = linkedIssue.ID
		}
		msg, err := s.outcomeCrewGate(r.Context(), owningBot.ID, in.FlowID, in.OutcomeID, linkedIssueID)
		if !s.enforceOutcomeGate(w, msg, err) {
			return
		}
	}
	if owningBot != nil {
		unlock, ok := s.crewLimitAllows(w, r, *owningBot)
		if !ok {
			return
		}
		defer unlock()
	}
	if harnessID == "" {
		harnessID = protocol.HarnessID(s.cfg.DefaultHarness)
	}
	if in.Effort == "" {
		in.Effort = protocol.EffortHigh
	}

	var worktreePath string
	if in.CreateWorktree && cwd == "" && branch != "" && foreignCheckout {
		// Deferred: the thread keeps the branch; StartTurn clones the project on this target
		// and runs EnsureWorktree from that checkout before the first turn.
		in.CreateWorktree = false
	}
	if in.CreateWorktree {
		if branch == "" {
			writeError(w, http.StatusBadRequest, "validation_error", "createWorktree needs a git working directory and a branch")
			return
		}
		tgtCfg, execTarget, err := s.execTargetFor(ctx, targetID)
		if err != nil {
			writeTargetResolveError(w, err)
			return
		}
		source, err := s.folderRules().CheckedThreadFolder(ctx, protocol.Thread{WorkspaceID: wsID, ProjectID: strings.TrimSpace(in.ProjectID), TargetID: targetID, Cwd: cwd, CreatedByUserID: callerUserID, IsCaptain: in.IsCaptain}, tgtCfg, execTarget)
		if writeProjectFolderError(w, err) {
			return
		}
		if strings.TrimSpace(in.ProjectID) != "" {
			cwd = source.Cwd
		}
		if source.CloneFirst {
			// Deferred like above: the first turn clones the project and makes the worktree.
			in.CreateWorktree = false
		} else if cwd == "" {
			writeError(w, http.StatusBadRequest, "validation_error", "createWorktree needs a git working directory and a branch")
			return
		}
	}
	if in.CreateWorktree {
		_, execTarget, err := s.execTargetFor(ctx, targetID)
		if err != nil {
			writeTargetResolveError(w, err)
			return
		}
		// Fail loudly: silently running in the main checkout would defeat the isolation the user asked for.
		wt, _, err := target.Git(execTarget).CreateWorktree(ctx, cwd, branch, baseBranch, baseBranch != "")
		if err != nil {
			writeGitError(w, err)
			return
		}
		worktreePath = wt.Path
		if baseBranch != "" {
			// Record the stacked-diff parent so `ton prs stack|restack|land` know this layer
			// even before (or without) a pull request. Best effort: a sha base is no branch.
			recordStackParent(ctx, target.Git(execTarget), wt.Path, branch, baseBranch)
		}
	}

	if resolvedAtts, status, code, msg := s.resolveUploadedAttachments(ctx, r, "", in.Attachments); status != 0 {
		writeError(w, status, code, msg)
		return
	} else {
		in.Attachments = resolvedAtts
	}

	if err := harness.ValidateAttachments(in.Attachments); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_attachment", err.Error())
		return
	}

	title := hiddentoken.Hide(strings.TrimSpace(in.Title))
	titleSource := "default"
	if title != "" && title != "New Thread" && title != "New Captain" {
		titleSource = "user"
	}

	visibility := strings.TrimSpace(in.Visibility)
	// Crew share their captain's sharing (TON-116): the captain's editors may drive its crew,
	// and a private captain's crew stay private unless the request says otherwise.
	var editors []string
	if owningBot != nil {
		// The bot's creator and editors edit its crew, whoever started the crew thread (the
		// starter is the crew's creator; NormalizeEditorUserIDs drops it from the list).
		editors = append([]string{owningBot.CreatedByUserID}, owningBot.EditorUserIDs...)
		if visibility == "" {
			visibility = owningBot.Visibility
		} else if owningBot.Visibility == "private" && visibility == "workspace" {
			if ws, err := s.db.GetWorkspace(ctx, wsID); err != nil || ws.AllowPrivateThreads {
				writeError(w, http.StatusConflict, "visibility_mismatch", "cannot create a workspace-visible crew thread under a private captain")
				return
			}
		}
	}
	if visibility != "private" && visibility != "workspace" {
		visibility = "workspace"
		if ws, err := s.db.GetWorkspace(ctx, wsID); err == nil {
			if ws.DefaultThreadVisibility == "private" && ws.AllowPrivateThreads {
				visibility = "private"
			}
		}
	} else if visibility == "private" {
		if ws, err := s.db.GetWorkspace(ctx, wsID); err == nil && !ws.AllowPrivateThreads {
			visibility = "workspace"
		}
	}

	if isCloudTargetID(targetID) {
		// A cloud sandbox is disposable: its work survives only when pushed, and ton618 never
		// pushes the default branch. A cloud thread gets its own branch.
		branch = s.cloudThreadBranch(ctx, strings.TrimSpace(in.ProjectID), branch, title)
	}
	shared, ok := s.sharesForNewCrew(w, r, owningBot, protocol.Thread{WorkspaceID: wsID, Visibility: visibility, CreatedByUserID: callerUserID, EditorUserIDs: editors},
		in.messageShares, in.Attachments)
	if !ok {
		return
	}
	placeCrew, ok := s.crewSandboxChoice(w, r, in.Sandbox, owningBot, wsID)
	if !ok {
		return
	}
	created, err := s.db.CreateThread(ctx, protocol.Thread{
		WorkspaceID:        wsID,
		ProjectID:          strings.TrimSpace(in.ProjectID),
		TargetID:           targetID,
		CreatedByUserID:    callerUserID,
		Visibility:         visibility,
		EditorUserIDs:      editors,
		Cwd:                cwd,
		Branch:             branch,
		WorktreePath:       worktreePath,
		Title:              title,
		TitleSource:        titleSource,
		Harness:            harnessID,
		ModelKey:           modelKey,
		RouteID:            routeID,
		Effort:             in.Effort,
		FastMode:           in.FastMode,
		PlanMode:           in.PlanMode,
		PermissionMode:     harness.NormalizePermissionMode(in.PermissionMode),
		Status:             protocol.ThreadStatusIdle,
		IsCaptain:          in.IsCaptain,
		CaptainID:          strings.TrimSpace(in.CaptainID),
		CaptainDescription: strings.TrimSpace(in.CaptainDescription),
		CaptainAvatar:      in.CaptainAvatar,
		OriginThreadID:     originThreadID,
	})
	if err != nil {
		handleDBError(w, err, "create thread failed")
		return
	}
	if machineID != "" {
		if err := s.db.SetThreadMachineID(ctx, created.ID, machineID); err != nil {
			handleDBError(w, err, "bind thread to machine failed")
			return
		}
	}
	crewSandbox := placeCrew(ctx, created) // before its first turn, which would start a sandbox of its own
	running := s.runningBeforeCrew(ctx, s.cloudCallerOf(r), created, crewSandbox)
	if bring != nil {
		// No branch: in.Branch is where the new thread starts, not what is checked out on the device (TON-372).
		if err := s.recordHandoff(ctx, r, *bring, created, ""); err != nil {
			handleDBError(w, err, "couldn't keep the choice to bring local work")
			return
		}
	}

	// Link and transition the requested issue before launching any initial turn so the agent sees it immediately.
	// The patch is applied onto the locked issue row (a concurrent edit of other fields
	// survives); it upserts the assignee's thread link and records one assignee_changed event
	// (no separate linked event); the explicit link is only a fallback. A crew's issue without a
	// captain becomes the bot's, so the bot sees it in its panel and `ton issues list`.
	var link *db.IssueLinkUndo
	if linkedIssue != nil {
		botID := ""
		if owningBot != nil {
			botID = owningBot.ID
		}
		var updatedIss *protocol.Issue
		if updatedIss, link = s.db.LinkIssueToNewThread(s.issueActorContext(r), wsID, linkedIssue.ID, created.ID, botID); updatedIss != nil {
			s.broadcastIssueEvent("issue.updated", updatedIss.ID, updatedIss)
		}
	}

	if flowRef := strings.TrimSpace(in.FlowID); flowRef != "" {
		s.linkCrewToFlowStep(r, wsID, flowRef, in.FlowStep, created, linkedIssue)
	}
	// Only crew that work for the outcome count toward it: on its plan flow, or named with
	// --outcome (TON-185). Other crew of the captain never do.
	s.linkCrewToOutcome(r.Context(), created, in.FlowID, in.OutcomeID)

	if s.realtimeHub != nil {
		cp := created
		ev := protocol.WorkspaceEvent{
			WorkspaceID: created.WorkspaceID,
			Type:        "thread.created",
			ThreadID:    created.ID,
			Thread:      &cp,
		}
		if ev.ScopeToThread(created) {
			s.realtimeHub.BroadcastWorkspaceEvent(ev)
		}
	}

	// TON-77: a thread on a device whose project isn't checked out there yet starts cloning now
	// (with its cloning / preparing status), so the first message rarely waits on it.
	if s.coordinator != nil && foreignCheckout && strings.TrimSpace(in.InitialMessage) == "" && len(in.Attachments)+len(shared) == 0 {
		go s.coordinator.PrepareThreadCheckout(auth.WithCause(context.WithoutCancel(ctx), s.causedBy(r)), created.ID)
	}

	// If initialMessage (or attachments) was supplied, immediately launch the first turn and return the updated thread.
	var first *protocol.FirstMessage
	if (strings.TrimSpace(in.InitialMessage) != "" || len(in.Attachments)+len(shared) > 0) && s.coordinator != nil {
		var ok bool
		created, first, ok = s.sendFirstMessage(w, r, created, linkedIssue, link, in.Attachments, func(bound []protocol.TurnAttachment) turn.StartTurnInput {
			// A captain's brief to its new crew is the captain's message (TON-349).
			msg, src := s.captainBrief(r, created, in.InitialMessage, len(shared) > 0)
			// The first brief can wait just like a later tell --issue. Keep the
			// requested issue on the captain's message; the turn checks the assignment.
			if src != nil && linkedIssue != nil && owningBot != nil && canShareChat(created, *owningBot) &&
				(linkedIssue.CaptainID == "" || linkedIssue.CaptainID == src.ThreadID) {
				src.IssueCode = linkedIssue.Code
			}
			return turn.StartTurnInput{
				Message:     msg,
				Attachments: append(s.saveOwnerAttachmentsToDrive(ctx, r, created, bound), shared...),
				UserID:      callerUserID,
				Source:      src,
			}.CausedAs(s.cause(r))
		})
		if !ok {
			return
		}
	}

	writeCreatedCrew(w, created, first, crewSandbox, running)
}

func slugifyBranchSegment(raw string, maxLen int) string {
	var b strings.Builder
	dash := false
	for i := 0; i < len(raw); i++ {
		c := raw[i]
		if c >= 'A' && c <= 'Z' {
			c += 'a' - 'A'
		}
		if (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') {
			b.WriteByte(c)
			dash = false
		} else if b.Len() > 0 && !dash {
			b.WriteByte('-')
			dash = true
		}
		if maxLen > 0 && b.Len() >= maxLen {
			break
		}
	}
	return strings.Trim(b.String(), "-")
}

func deriveIssueBranchName(prefix, code, title string) string {
	prefix = strings.Trim(strings.TrimSpace(prefix), "/")
	if prefix == "" {
		prefix = "ton618"
	}
	codeSlug := slugifyBranchSegment(code, 20)
	titleSlug := slugifyBranchSegment(title, 40)
	var name string
	switch {
	case codeSlug != "" && titleSlug != "":
		name = codeSlug + "-" + titleSlug
	case codeSlug != "":
		name = codeSlug
	case titleSlug != "":
		name = titleSlug
	default:
		name = "issue"
	}
	return prefix + "/" + name
}
