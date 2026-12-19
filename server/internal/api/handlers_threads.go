package api

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"log"
	"mime"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/drive"
	"github.com/SnowingFox/ton618/server/internal/harness"
	"github.com/SnowingFox/ton618/server/internal/machines"
	"github.com/SnowingFox/ton618/server/internal/machines/lifecycle"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/target"
	"github.com/SnowingFox/ton618/server/internal/turn"
)

// listAutomationsParam maps ?automations= to the list filter: shown | only, else hidden.
func listAutomationsParam(raw string) string {
	switch strings.TrimSpace(raw) {
	case "shown", "only":
		return strings.TrimSpace(raw)
	}
	return "hidden"
}

func (s *Server) handleListThreads(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	filter := db.ThreadFilter{
		WorkspaceID:     s.callerWorkspaceID(r),
		ViewerUserID:    s.callerUserID(r),
		ProjectID:       strings.TrimSpace(q.Get("projectId")),
		TargetID:        strings.TrimSpace(q.Get("targetId")),
		Status:          protocol.ThreadStatus(strings.TrimSpace(q.Get("status"))),
		Query:           strings.TrimSpace(q.Get("q")),
		IncludeArchived: strings.EqualFold(q.Get("archived"), "true"),
		ArchivedOnly:    strings.EqualFold(q.Get("archived"), "only"),
		CaptainID:       strings.TrimSpace(q.Get("captainId")),
		// automations=shown|only and automationId=<id> (TON-168): threads automation runs started.
		// Lists people browse hide them unless asked; internal callers see every thread.
		Automations:  listAutomationsParam(q.Get("automations")),
		AutomationID: strings.TrimSpace(q.Get("automationId")),
	}
	if threadCodeRe.MatchString(filter.CaptainID) {
		th, ok := s.lookupThreadCode(r.Context(), auth.FromContext(r.Context()), filter.CaptainID)
		if !ok || !th.IsCaptain {
			writeJSON(w, http.StatusOK, []protocol.Thread{})
			return
		}
		filter.CaptainID = th.ID
	}
	// participant=me|<userId> (TON-161): threads that user created or may edit. Visibility is
	// unchanged, so another member's private threads stay hidden whatever is asked.
	if part := strings.TrimSpace(q.Get("participant")); part != "" {
		if strings.EqualFold(part, "me") {
			filter.ParticipantUserID = s.callerUserID(r)
			// Local mode: rows without a creator are the local owner's own (older builds).
			filter.ParticipantIncludeUnowned = s.cfg.AuthMode != "jwt"
			if filter.ParticipantUserID == "" && !filter.ParticipantIncludeUnowned {
				writeJSON(w, http.StatusOK, []protocol.Thread{})
				return
			}
			if filter.ParticipantUserID == "" {
				// Only unowned rows match: use a value no creator column can hold.
				filter.ParticipantUserID = "~unowned~"
			}
		} else {
			filter.ParticipantUserID = part
		}
		// role=creator: only threads that user created (the sidebar, TON-161); default is
		// creator or editor (the Threads page's My threads).
		filter.ParticipantCreatorOnly = strings.EqualFold(strings.TrimSpace(q.Get("role")), "creator")
	}
	if rawCap := strings.TrimSpace(q.Get("isCaptain")); rawCap != "" {
		b := strings.EqualFold(rawCap, "true") || rawCap == "1"
		filter.IsCaptain = &b
	}
	if rawLim := strings.TrimSpace(q.Get("limit")); rawLim != "" {
		if n, err := strconv.Atoi(rawLim); err == nil {
			filter.Limit = n
		}
	}
	if rawOff := strings.TrimSpace(q.Get("offset")); rawOff != "" {
		if n, err := strconv.Atoi(rawOff); err == nil {
			filter.Offset = n
		}
	}

	threads, err := s.db.ListThreads(r.Context(), filter)
	if err != nil {
		handleDBError(w, err, "list threads failed")
		return
	}
	if s.coordinator != nil {
		for i := range threads {
			if s.coordinator.IsTurnActive(threads[i].ID) && threads[i].Status == protocol.ThreadStatusIdle {
				threads[i].Status = protocol.ThreadStatusRunning
			}
		}
	}
	s.fillUnread(r, threads)
	writeJSON(w, http.StatusOK, threads)
}

// fillUnread sets Thread.Unread for the caller's own "Mark as unread" marks (TON-170). Best
// effort: a failed lookup leaves everything read rather than failing the list.
func (s *Server) fillUnread(r *http.Request, threads []protocol.Thread) {
	uid := s.callerUserID(r)
	if uid == "" || len(threads) == 0 {
		return
	}
	ids := make([]string, len(threads))
	for i := range threads {
		ids[i] = threads[i].ID
	}
	unread, err := s.db.UnreadThreadIDs(r.Context(), uid, ids)
	if err != nil {
		return
	}
	for i := range threads {
		threads[i].Unread = unread[threads[i].ID]
	}
}

// handleMarkThreadRead / handleMarkThreadUnread: the caller's personal read state (TON-170).
// Anyone who can see the thread may mark it for themselves (viewers included); it changes
// nothing for anyone else, so it is not a write to the thread and is never broadcast.
func (s *Server) handleMarkThreadRead(w http.ResponseWriter, r *http.Request) {
	s.setThreadUnread(w, r, false)
}

func (s *Server) handleMarkThreadUnread(w http.ResponseWriter, r *http.Request) {
	s.setThreadUnread(w, r, true)
}

func (s *Server) setThreadUnread(w http.ResponseWriter, r *http.Request, unread bool) {
	th, ok := s.loadAccessibleThread(w, r, strings.TrimSpace(chi.URLParam(r, "id")))
	if !ok {
		return
	}
	uid := s.callerUserID(r)
	if uid == "" || auth.FromContext(r.Context()).Kind == auth.PrincipalTurn {
		writeError(w, http.StatusForbidden, "forbidden", "read state belongs to a person")
		return
	}
	if err := s.db.SetThreadUnread(r.Context(), th.ID, uid, unread); err != nil {
		handleDBError(w, err, "could not update read state")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"id": th.ID, "unread": unread})
}

func (s *Server) handleCreateThread(w http.ResponseWriter, r *http.Request) {
	var in struct {
		ProjectID       string `json:"projectId"`
		TargetID        string `json:"targetId"`
		MachineID       string `json:"machineId"`
		RunOn           string `json:"runOn"`           // "cloud" | "target" (cloud sandbox when Cloud is on; legacy lazy cloud machine otherwise)
		CarryLocal      bool   `json:"carryLocal"`      // explicit opt-in (TON-213): upload local folder / git overlay on first cloud turn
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
	}
	if err := decodeJSON(r, &in); err != nil {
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
			machineID, targetID = d.machineID, d.targetID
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

	// A workstream's crew run only on Cloud machines (TON-228): a named device is refused, and
	// crew placement defaults never apply.
	if owningBot != nil && protocol.IsWorkstream(*owningBot) {
		reqTarget, reqMachine := strings.TrimSpace(in.TargetID), strings.TrimSpace(in.MachineID)
		if reqMachine != "" || (reqTarget != "" && !isCloudTargetID(reqTarget)) || strings.EqualFold(strings.TrimSpace(in.RunOn), "target") {
			writeError(w, http.StatusBadRequest, protocol.ErrCodeWorkstreamCloudOnly, protocol.WorkstreamCloudOnlyMessage)
			return
		}
		if !s.cloudEnabled() {
			writeError(w, http.StatusConflict, protocol.CloudErrUnavailable, "Cloud is off on this server, so this workstream can't start crew.")
			return
		}
		targetID, machineID = "", ""
		in.RunOn = "cloud"
	}

	if !s.projectAccessibleBy(r, in.ProjectID) {
		writeError(w, http.StatusNotFound, "not_found", "project not found")
		return
	}
	// A cloud project (no device, TON-74) runs in the cloud unless the request names a target or
	// machine.
	if strings.TrimSpace(in.RunOn) == "" && targetID == "" && machineID == "" && strings.TrimSpace(in.ProjectID) != "" && (s.cloudEnabled() || s.machines != nil) {
		if proj, err := s.db.GetProject(ctx, in.ProjectID); err == nil && proj.WorkspaceID == wsID && strings.TrimSpace(proj.TargetID) == "" {
			in.RunOn = "cloud"
		}
	}

	// Cloud (TON-203): runOn == "cloud" binds the workspace cloud target; the first turn starts
	// the thread's sandbox. Turn tokens may only when their own thread runs in the cloud.
	if strings.EqualFold(strings.TrimSpace(in.RunOn), "cloud") && machineID == "" && targetID == "" && s.cloudEnabled() {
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
		iss, err := s.db.GetIssue(ctx, wsID, issueRef)
		if err != nil {
			handleDBError(w, err, "issue not found")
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
			// proj.Cwd is a path on the project's own target; on another target it doesn't
			// exist (docker exec then fails with exit 127), so the target default applies.
			if targetID != proj.TargetID && cwd == strings.TrimSpace(proj.Cwd) {
				cwd = ""
			}
			// On another target the coordinator clones the project's repo at turn start
			// (ensureProjectCheckoutOnTarget) and branches the worktree off it there.
			foreignCheckout = targetID != proj.TargetID && strings.TrimSpace(proj.RepoURL) != ""
			if cwd == "" && targetID == proj.TargetID {
				cwd = proj.Cwd
			}
			// TON-161: a project can live on several of the caller's machines. On another one
			// a repository project resolves its recorded checkout at turn start (verified, and
			// re-cloned when it went away), so a cwd naming that checkout is left to it; a
			// folder project has nothing to clone, so its recorded folder is the cwd.
			if targetID != "" && targetID != proj.TargetID {
				if recorded := s.projectCwdOnTarget(ctx, proj, targetID); recorded != "" {
					if foreignCheckout && sameDirPath(cwd, recorded) {
						cwd = ""
					} else if cwd == "" && !foreignCheckout {
						cwd = recorded
					}
				}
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
	// An explicitly picked route must be the caller's or shared; one inherited from a bot or
	// project default is checked when a turn runs (a calm "pick your own model" there).
	if !s.refuseForeignPersonalRoute(w, r, wsID, in.RouteID) {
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
	// Never spend before approval (TON-169): crew on an outcome's plan wait for its budget. Agents
	// are the captain's turn token AND its local CLI (local owner + acting-thread header), the
	// same test the crew limit uses.
	if owningBot != nil && s.isAgentRequestFor(r, *owningBot) {
		if msg := s.outcomeCrewGate(r.Context(), owningBot.ID, in.FlowID); msg != "" {
			writeError(w, http.StatusConflict, "outcome_budget_needed", msg)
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
		if cwd == "" || branch == "" {
			writeError(w, http.StatusBadRequest, "validation_error", "createWorktree needs a git working directory and a branch")
			return
		}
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

	title := strings.TrimSpace(in.Title)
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
	if in.CarryLocal && isCloudTargetID(created.TargetID) {
		s.prepareCloudHandoff(ctx, r, protocol.Thread{
			ProjectID: created.ProjectID,
			Cwd:       strings.TrimSpace(in.Cwd),
			Branch:    strings.TrimSpace(in.Branch),
		}, created, true)
	}

	// Link and transition the requested issue before launching any initial turn so the agent sees it immediately.
	// The patch is applied onto the locked issue row (a concurrent edit of other fields
	// survives); it upserts the assignee's thread link and records one assignee_changed event
	// (no separate linked event); the explicit link is only a fallback. A crew's issue without a
	// captain becomes the bot's, so the bot sees it in its panel and `ton issues list`.
	if linkedIssue != nil {
		issueCtx := s.issueActorContext(r)
		crewID, botID := created.ID, ""
		if owningBot != nil {
			botID = owningBot.ID
		}
		updatedIss, issErr := s.db.UpdateIssueWith(issueCtx, wsID, linkedIssue.ID, func(cur protocol.Issue) db.IssuePatch {
			p := db.IssuePatch{AssignedThreadID: &crewID}
			if cur.Status == protocol.IssueStatusTodo {
				inProgress := protocol.IssueStatusInProgress
				p.Status = &inProgress
			}
			if botID != "" && cur.CaptainID == "" {
				p.CaptainID = &botID
			}
			return p
		})
		if issErr == nil {
			s.broadcastIssueEvent("issue.updated", updatedIss.ID, &updatedIss)
		} else {
			_, _ = s.db.AddIssueLink(issueCtx, protocol.IssueLink{
				IssueID:  linkedIssue.ID,
				Kind:     protocol.IssueLinkThread,
				ThreadID: created.ID,
			})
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
	if s.coordinator != nil && foreignCheckout && strings.TrimSpace(in.InitialMessage) == "" && len(in.Attachments) == 0 {
		go s.coordinator.PrepareThreadCheckout(context.WithoutCancel(ctx), created.ID)
	}

	// If initialMessage (or attachments) was supplied, immediately launch the first turn and return the updated thread.
	if (strings.TrimSpace(in.InitialMessage) != "" || len(in.Attachments) > 0) && s.coordinator != nil {
		if boundAtts, status, _, _ := s.resolveUploadedAttachments(ctx, r, created.ID, in.Attachments); status == 0 {
			in.Attachments = boundAtts
		}
		if _, err := s.coordinator.StartTurn(ctx, created.ID, turn.StartTurnInput{
			Message:     in.InitialMessage,
			Attachments: in.Attachments,
			UserID:      callerUserID,
		}); err == nil {
			if refreshed, err := s.db.GetThread(ctx, created.ID); err == nil {
				created = refreshed
			}
		}
	}

	writeJSON(w, http.StatusCreated, created)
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

func parseBoolQuery(q url.Values, key string) bool {
	v := strings.TrimSpace(q.Get(key))
	return v == "1" || strings.EqualFold(v, "true")
}

// allowedAttachmentImageMIME restricts served thread attachment bytes to safe raster image types
// (explicitly excluding SVG and non-image types to prevent stored XSS).
var allowedAttachmentImageMIME = map[string]bool{
	"image/png":  true,
	"image/jpeg": true,
	"image/gif":  true,
	"image/webp": true,
	"image/avif": true,
}

func (s *Server) handleGetThread(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(chi.URLParam(r, "id"))
	th, ok := s.loadAccessibleThread(w, r, id)
	if !ok {
		return
	}
	q := r.URL.Query()
	var opts db.ThreadDetailOptions
	if rawLim := strings.TrimSpace(q.Get("limitTurns")); rawLim != "" {
		if n, err := strconv.Atoi(rawLim); err == nil && n > 0 {
			if n > 200 {
				n = 200
			}
			opts.LimitTurns = n
		}
	}
	opts.CompactAttachments = parseBoolQuery(q, "compactAttachments")
	// The top-level tasks list duplicates every task block; only send it on request.
	opts.IncludeTasks = parseBoolQuery(q, "includeTasks")

	detail, err := s.db.GetThreadDetailWindow(r.Context(), id, opts)
	if err != nil {
		handleDBError(w, err, "thread not found")
		return
	}
	// The caller's own unread mark (TON-170). Reads never clear it (the detail refetches on
	// focus and events); the client clears it once when the person opens the thread.
	if uid := s.callerUserID(r); uid != "" {
		if unread, err := s.db.UnreadThreadIDs(r.Context(), uid, []string{id}); err == nil {
			detail.Thread.Unread = unread[id]
		}
	}
	if s.coordinator != nil {
		if activeTurnID := s.coordinator.ActiveTurnID(id); activeTurnID != "" {
			waitingOn := s.coordinator.ActiveTurnWaitingOn(id)
			detail.LiveActive = true
			detail.ActiveTurnID = activeTurnID
			if detail.Thread.Status == protocol.ThreadStatusIdle {
				detail.Thread.Status = protocol.ThreadStatusRunning
			}
			for i := range detail.Turns {
				if detail.Turns[i].ID == activeTurnID {
					if detail.Turns[i].Status != protocol.TurnStatusRunning &&
						detail.Turns[i].Status != protocol.TurnStatusQueued {
						detail.Turns[i].Status = protocol.TurnStatusRunning
						detail.Turns[i].CompletedAt = ""
					}
					if waitingOn > 0 {
						detail.Turns[i].WaitingOnTasks = waitingOn
					}
				}
			}
		}
	}
	if protocol.IsWorkstream(th) || protocol.UsesChatLayout(th) {
		// A chat shows who sent each message (TON-228); a workstream also who is waiting.
		fillTurnSenders(detail.Turns)
		if s.coordinator != nil && protocol.IsWorkstream(th) {
			detail.QueuedMessages = s.coordinator.QueuedMessages(r.Context(), id)
		}
	}
	writeJSON(w, http.StatusOK, detail)
}

// fillTurnSenders exposes each turn's sender (turns.user_id) on a workstream's turns, so the
// chat draws the right person's avatar and name.
func fillTurnSenders(turns []protocol.TurnRecord) {
	for i := range turns {
		turns[i].SenderUserID = strings.TrimSpace(turns[i].UserID)
	}
}

func (s *Server) handleGetThreadHistory(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(chi.URLParam(r, "id"))
	th, ok := s.loadAccessibleThread(w, r, id)
	if !ok {
		return
	}
	q := r.URL.Query()
	rawBefore := strings.TrimSpace(q.Get("beforeTurnIndex"))
	if rawBefore == "" {
		writeError(w, http.StatusBadRequest, "validation_error", "beforeTurnIndex is required")
		return
	}
	beforeTurnIndex, err := strconv.Atoi(rawBefore)
	if err != nil || beforeTurnIndex < 0 {
		writeError(w, http.StatusBadRequest, "validation_error", "beforeTurnIndex must be a non-negative integer")
		return
	}
	limit := 12
	if rawLim := strings.TrimSpace(q.Get("limit")); rawLim != "" {
		if n, parseErr := strconv.Atoi(rawLim); parseErr == nil && n > 0 {
			limit = n
		}
	}
	compactAttachments := parseBoolQuery(q, "compactAttachments")

	page, err := s.db.ListThreadHistoryPage(r.Context(), id, beforeTurnIndex, limit, compactAttachments)
	if err != nil {
		handleDBError(w, err, "thread history lookup failed")
		return
	}
	if protocol.IsWorkstream(th) || protocol.UsesChatLayout(th) {
		fillTurnSenders(page.Turns)
	}
	writeJSON(w, http.StatusOK, page)
}

func (s *Server) handleGetThreadAttachment(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(chi.URLParam(r, "id"))
	th, ok := s.loadAccessibleThread(w, r, id)
	if !ok {
		return
	}
	attachmentID := strings.TrimSpace(chi.URLParam(r, "attachmentId"))
	if attachmentID == "" {
		writeError(w, http.StatusBadRequest, "validation_error", "attachmentId is required")
		return
	}

	// 1. Blob-backed attachment (TON-85): stream straight from blobstore after workspace + thread check.
	if s.blobs != nil {
		if row, err := s.db.GetThreadUploadedAttachment(r.Context(), id, attachmentID); err == nil {
			if row.WorkspaceID == "" || th.WorkspaceID == "" || row.WorkspaceID == th.WorkspaceID {
				s.streamUploadedAttachment(w, r, row)
				return
			}
			writeError(w, http.StatusNotFound, "not_found", "attachment not found")
			return
		} else if !errors.Is(err, db.ErrNotFound) {
			handleDBError(w, err, "attachment not found")
			return
		}
	}

	// 2. Legacy inline base64 dataUrl attachment stored on the turn/steer record.
	dataURL, fallbackMIME, err := s.db.GetThreadAttachmentDataURL(r.Context(), id, attachmentID)
	if err != nil {
		handleDBError(w, err, "attachment not found")
		return
	}

	contentType, rawBytes, status, code, msg := decodeAttachmentImageDataURL(dataURL, fallbackMIME)
	if status != http.StatusOK {
		writeError(w, status, code, msg)
		return
	}

	// The bytes are stored on the turn record and never change under this id (TON-93): keep
	// them for a year, and answer a forced reload with 304 instead of the decoded image.
	sum := sha256.Sum256(rawBytes)
	etag := strongETag(hex.EncodeToString(sum[:]))
	w.Header().Set("X-Content-Type-Options", "nosniff")
	setCacheHeaders(w, cacheImmutablePrivate, etag, time.Time{})
	if requestNotModified(r, etag, time.Time{}) {
		writeNotModified(w)
		return
	}
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("Content-Length", strconv.Itoa(len(rawBytes)))
	w.WriteHeader(http.StatusOK)
	if r.Method != http.MethodHead {
		_, _ = w.Write(rawBytes)
	}
}

func decodeAttachmentImageDataURL(dataURL, fallbackMIME string) (string, []byte, int, string, string) {
	trimmed := strings.TrimSpace(dataURL)
	if len(trimmed) < 5 || !strings.EqualFold(trimmed[:5], "data:") {
		return "", nil, http.StatusUnsupportedMediaType, "unsupported_media_type", "attachment is not a base64 data URL"
	}
	meta, encoded, ok := strings.Cut(trimmed[5:], ",")
	if !ok {
		return "", nil, http.StatusBadRequest, "invalid_attachment", "malformed attachment data URL"
	}

	parts := strings.Split(meta, ";")
	rawMIME := strings.TrimSpace(parts[0])
	isBase64 := false
	for _, p := range parts[1:] {
		if strings.EqualFold(strings.TrimSpace(p), "base64") {
			isBase64 = true
			break
		}
	}
	if !isBase64 {
		return "", nil, http.StatusUnsupportedMediaType, "unsupported_media_type", "attachment data URL must be base64-encoded"
	}

	if rawMIME == "" {
		rawMIME = strings.TrimSpace(fallbackMIME)
	}
	mediaType := strings.ToLower(strings.TrimSpace(rawMIME))
	if parsed, _, err := mime.ParseMediaType(mediaType); err == nil && parsed != "" {
		mediaType = strings.ToLower(parsed)
	}
	if !allowedAttachmentImageMIME[mediaType] {
		return "", nil, http.StatusUnsupportedMediaType, "unsupported_media_type", "attachment image MIME type is not allowed"
	}

	cleaned := strings.Map(func(r rune) rune {
		if r == '\r' || r == '\n' || r == ' ' || r == '\t' {
			return -1
		}
		return r
	}, encoded)
	rawBytes, err := base64.StdEncoding.DecodeString(cleaned)
	if err != nil {
		rawBytes, err = base64.RawStdEncoding.DecodeString(cleaned)
		if err != nil {
			return "", nil, http.StatusBadRequest, "invalid_attachment", "invalid base64 attachment payload"
		}
	}
	return mediaType, rawBytes, http.StatusOK, "", ""
}

func (s *Server) handleUpdateThread(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(chi.URLParam(r, "id"))
	existing, ok := s.loadAccessibleThread(w, r, id)
	if !ok {
		return
	}
	before := existing

	var in struct {
		Title      *string `json:"title"`
		Visibility *string `json:"visibility"`
		// EditorUserIDs replaces the thread's editors (TON-116): workspace members who may
		// change the thread besides its creator.
		EditorUserIDs      *[]string               `json:"editorUserIds"`
		Harness            *protocol.HarnessID     `json:"harness"`
		ModelKey           *string                 `json:"modelKey"`
		RouteID            *string                 `json:"routeId"`
		Effort             *protocol.EffortLevel   `json:"effort"`
		FastMode           *bool                   `json:"fastMode"`
		PlanMode           *bool                   `json:"planMode"`
		PermissionMode     *string                 `json:"permissionMode"`
		Pinned             *bool                   `json:"pinned"`
		Archived           *bool                   `json:"archived"`
		IsCaptain          *bool                   `json:"isCaptain"`
		CaptainID          *string                 `json:"captainId"`
		CaptainDescription *string                 `json:"captainDescription"`
		CaptainAvatar      *protocol.CaptainAvatar `json:"captainAvatar"`
		// Re-point the thread (validated on the target). worktreePath "" clears it.
		Cwd          *string `json:"cwd"`
		Branch       *string `json:"branch"`
		WorktreePath *string `json:"worktreePath"`
		// Switch the thread's execution runtime (local / SSH devbox / cloud machine).
		TargetID  *string `json:"targetId"`
		MachineID *string `json:"machineId"`
		// RunOn "cloud" is "Continue in cloud" (TON-203): the thread moves to the workspace
		// cloud target. "target" is accepted for symmetry and needs targetId.
		RunOn *string `json:"runOn"`
		// CarryLocal (TON-213): defaults true when a person moves a device thread to Cloud
		// (explicit Continue in cloud); set false to start clean from remote/empty.
		CarryLocal *bool `json:"carryLocal"`
	}
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}

	// TON-228: a workstream stays a workstream, and its people change through
	// PUT /api/workstreams/{id}/members (which also hands over crew and drops queued messages).
	if protocol.IsWorkstream(existing) {
		if (in.IsCaptain != nil && !*in.IsCaptain) || (in.CaptainID != nil && strings.TrimSpace(*in.CaptainID) != "") {
			writeError(w, http.StatusBadRequest, "validation_error", "a workstream is always a team captain; archive it instead")
			return
		}
		if in.Visibility != nil || in.EditorUserIDs != nil {
			writeError(w, http.StatusBadRequest, "workstream_members", "change a workstream's people with Invite / Remove (PUT /api/workstreams/{id}/members)")
			return
		}
	}

	// TON-163: a side thread keeps its parent's harness, machine, working directory and sharing.
	// Model, effort and title stay changeable like on any thread.
	if strings.TrimSpace(existing.ParentThreadID) != "" {
		if in.Harness != nil && *in.Harness != existing.Harness {
			writeError(w, http.StatusBadRequest, "side_thread_harness_locked", "a side thread uses its parent thread's agent")
			return
		}
		if in.Visibility != nil || in.EditorUserIDs != nil {
			writeError(w, http.StatusBadRequest, "side_thread_sharing", "a side thread is shared like its parent thread; change the parent's sharing")
			return
		}
		if in.TargetID != nil || in.MachineID != nil || in.RunOn != nil || in.Cwd != nil || in.Branch != nil || in.WorktreePath != nil ||
			in.IsCaptain != nil || in.CaptainID != nil || (in.PlanMode != nil && *in.PlanMode) {
			writeError(w, http.StatusBadRequest, "side_thread_locked", "a side thread runs where its parent thread runs")
			return
		}
	}

	// TON-116: sharing (visibility, editors) is for the creator and workspace owners/admins;
	// archiving for those who may write and owners/admins; everything else needs write access.
	p := writerPrincipal(r)
	canWrite := s.canWriteThread(r.Context(), p, existing)
	changesSharing := in.Visibility != nil || in.EditorUserIDs != nil
	changesContent := in.Title != nil || in.Harness != nil || in.ModelKey != nil || in.RouteID != nil ||
		in.Effort != nil || in.FastMode != nil || in.PlanMode != nil || in.PermissionMode != nil ||
		in.Pinned != nil || in.IsCaptain != nil || in.CaptainID != nil || in.CaptainDescription != nil ||
		in.CaptainAvatar != nil || in.Cwd != nil || in.Branch != nil || in.WorktreePath != nil ||
		in.TargetID != nil || in.MachineID != nil || in.RunOn != nil
	switch {
	case changesContent && !canWrite,
		in.Archived != nil && !canWrite && !isWorkspaceAdmin(p):
		s.auditDenied(r, auth.FromContext(r.Context()), "read-only thread "+existing.ID)
		writeReadOnly(w)
		return
	case changesSharing && !s.canManageThreadSharing(p, existing):
		s.auditDenied(r, auth.FromContext(r.Context()), "thread sharing by a non-owner "+existing.ID)
		if !canWrite {
			writeReadOnly(w)
		} else {
			writeError(w, http.StatusForbidden, "owner_only", "only the thread's owner can change who it is shared with")
		}
		return
	}
	var nextEditors []string
	if in.EditorUserIDs != nil {
		var status int
		var code, msg string
		if nextEditors, status, code, msg = s.validateThreadEditors(r.Context(), existing, *in.EditorUserIDs); status != 0 {
			writeError(w, status, code, msg)
			return
		}
	}

	var switchedRuntime bool
	var nextMachineID string
	toCloud := in.RunOn != nil && strings.EqualFold(strings.TrimSpace(*in.RunOn), "cloud")
	if in.RunOn != nil && !toCloud && strings.TrimSpace(*in.RunOn) != "target" && strings.TrimSpace(*in.RunOn) != "" {
		writeError(w, http.StatusBadRequest, "validation_error", "runOn must be cloud or target")
		return
	}
	if toCloud && ((in.TargetID != nil && strings.TrimSpace(*in.TargetID) != "") || (in.MachineID != nil && strings.TrimSpace(*in.MachineID) != "")) {
		writeError(w, http.StatusBadRequest, "validation_error", "runOn cloud takes no targetId or machineId")
		return
	}
	if !toCloud && ((in.TargetID != nil && strings.TrimSpace(*in.TargetID) != "" && !isCloudTargetID(strings.TrimSpace(*in.TargetID))) ||
		(in.MachineID != nil && strings.TrimSpace(*in.MachineID) != "") ||
		(in.RunOn != nil && strings.TrimSpace(*in.RunOn) == "target")) && s.cloudOnlyThread(r.Context(), existing) {
		// A workstream and its crew never move to a device (TON-228).
		writeError(w, http.StatusBadRequest, protocol.ErrCodeWorkstreamCloudOnly, protocol.WorkstreamCloudOnlyMessage)
		return
	}
	if in.TargetID != nil || in.MachineID != nil || toCloud {
		if s.hasActiveTurnOrSideTurn(r.Context(), existing) {
			writeError(w, http.StatusConflict, "thread_running", "wait for the current turn to finish before switching runtime")
			return
		}
		var newTargetID string
		if toCloud {
			if !s.turnMayUseCloud(r.Context(), auth.FromContext(r.Context())) {
				writeError(w, http.StatusForbidden, "forbidden", "turn tokens cannot move a thread to the cloud")
				return
			}
			ws, _ := s.machineWorkspace(r)
			if existing.WorkspaceID != "" {
				ws = existing.WorkspaceID
			}
			tid, ok := s.cloudTargetFor(r.Context(), w, r, ws)
			if !ok {
				return
			}
			newTargetID = tid
		} else if in.MachineID != nil && strings.TrimSpace(*in.MachineID) != "" {
			mid := strings.TrimSpace(*in.MachineID)
			mt, ok := s.machineTargetForThread(r.Context(), w, r, mid)
			if !ok {
				return
			}
			if in.TargetID != nil && strings.TrimSpace(*in.TargetID) != "" && strings.TrimSpace(*in.TargetID) != mt {
				writeError(w, http.StatusBadRequest, "validation_error", "targetId does not belong to machineId")
				return
			}
			newTargetID = mt
			nextMachineID = mid
		} else if in.TargetID != nil && strings.TrimSpace(*in.TargetID) != "" {
			tid := strings.TrimSpace(*in.TargetID)
			tgt, err := s.db.GetTarget(r.Context(), tid)
			if err != nil {
				handleDBError(w, err, "target not found")
				return
			}
			ws, _ := s.machineWorkspace(r)
			if (tgt.WorkspaceID != "" && tgt.WorkspaceID != ws) || !s.targetUsableBy(r.Context(), auth.FromContext(r.Context()), tgt) {
				writeError(w, http.StatusNotFound, "not_found", "target not found")
				return
			}
			newTargetID = tgt.ID
			nextMachineID = tgt.MachineID
		}
		if newTargetID != "" && newTargetID != existing.TargetID {
			switchedRuntime = true
			existing.TargetID = newTargetID
			// Target-local paths and harness sessions live on the old machine's filesystem.
			existing.WorktreePath = ""
			existing.HarnessSessionID = ""
			existing.ResumeSessionAt = ""
			if isCloudTargetID(newTargetID) && in.Branch == nil {
				existing.Branch = s.cloudThreadBranch(r.Context(), existing.ProjectID, existing.Branch, existing.Title)
			}
			if in.Cwd == nil {
				existing.Cwd = ""
				if existing.ProjectID != "" {
					if proj, err := s.db.GetProject(r.Context(), existing.ProjectID); err == nil {
						if proj.TargetID == newTargetID {
							existing.Cwd = proj.Cwd
						} else if strings.TrimSpace(proj.RepoURL) == "" {
							// A folder project on another of the caller's machines (TON-161).
							existing.Cwd = s.projectCwdOnTarget(r.Context(), proj, newTargetID)
						}
					}
				}
			}
		}
	}

	if in.Cwd != nil || in.Branch != nil || in.WorktreePath != nil {
		// Validating a re-point runs git on the thread's device (TON-120). Switching the
		// runtime to one's own device in the same request is fine: existing.TargetID is new.
		if !s.threadDeviceUsableBy(r.Context(), auth.FromContext(r.Context()), existing) {
			writeError(w, http.StatusForbidden, errCodePersonalDevice, personalDeviceMessage)
			return
		}
		repointed, status, code, msg := s.validateThreadRepoint(r.Context(), existing, in.Cwd, in.Branch, in.WorktreePath)
		if status != 0 {
			writeError(w, status, code, msg)
			return
		}
		existing = repointed
	}

	if in.Title != nil {
		trimmedTitle := strings.TrimSpace(*in.Title)
		if trimmedTitle != "" {
			existing.Title = trimmedTitle
			existing.TitleSource = "user"
		}
	}
	if in.Visibility != nil {
		switch v := strings.TrimSpace(*in.Visibility); v {
		case "workspace":
			existing.Visibility = v
		case "private":
			if ws, err := s.db.GetWorkspace(r.Context(), existing.WorkspaceID); err == nil && !ws.AllowPrivateThreads {
				writeError(w, http.StatusBadRequest, "private_threads_disabled", "this workspace does not allow private threads")
				return
			}
			existing.Visibility = v
		default:
			writeError(w, http.StatusBadRequest, "validation_error", "visibility must be workspace or private")
			return
		}
	}
	if in.Harness != nil && *in.Harness != existing.Harness {
		existing.Harness = *in.Harness
		existing.HarnessSessionID = ""
	}
	if in.ModelKey != nil {
		existing.ModelKey = strings.TrimSpace(*in.ModelKey)
	}
	if in.RouteID != nil {
		next := strings.TrimSpace(*in.RouteID)
		if next != existing.RouteID && !s.refuseForeignPersonalRoute(w, r, existing.WorkspaceID, next) {
			return
		}
		existing.RouteID = next
	}
	if in.Effort != nil {
		existing.Effort = *in.Effort
	}
	if in.FastMode != nil {
		existing.FastMode = *in.FastMode
	}
	if in.PlanMode != nil {
		existing.PlanMode = *in.PlanMode
	}
	if in.PermissionMode != nil {
		existing.PermissionMode = harness.NormalizePermissionMode(*in.PermissionMode)
	}
	if in.Pinned != nil {
		existing.Pinned = *in.Pinned
	}
	// A changed harness, model or route must still fit together (TON-144).
	if (in.Harness != nil || in.ModelKey != nil || in.RouteID != nil) &&
		!s.refuseIncompatibleModel(w, r, existing.Harness, existing.RouteID, existing.ModelKey) {
		return
	}
	demotedCaptain := false
	if in.IsCaptain != nil {
		demotedCaptain = existing.IsCaptain && !*in.IsCaptain
		existing.IsCaptain = *in.IsCaptain
		if *in.IsCaptain {
			existing.CaptainID = ""
		}
	}
	if in.CaptainID != nil {
		capRef := strings.TrimSpace(*in.CaptainID)
		if threadCodeRe.MatchString(capRef) {
			th, ok := s.lookupThreadCode(r.Context(), auth.FromContext(r.Context()), capRef)
			if !ok || !th.IsCaptain {
				threadCodeNotFound(w, capRef)
				return
			}
			capRef = th.ID
		}
		if !s.threadRefAccessible(r, capRef) {
			writeError(w, http.StatusNotFound, "not_found", "captain not found")
			return
		}
		// Joining a captain's crew lets that captain's agent drive the thread and wakes it with
		// crew events: the caller must be able to change the captain too (TON-116).
		if capRef != "" && capRef != existing.CaptainID && !s.threadRefWritable(r, capRef) {
			writeReadOnly(w)
			return
		}
		existing.CaptainID = capRef
	}
	if in.CaptainDescription != nil {
		existing.CaptainDescription = strings.TrimSpace(*in.CaptainDescription)
	}
	if in.CaptainAvatar != nil {
		existing.CaptainAvatar = in.CaptainAvatar
	}
	if in.Archived != nil {
		if *in.Archived && !before.Archived && strings.TrimSpace(existing.ParentThreadID) == "" && isCloudTargetID(existing.TargetID) && s.hasActiveTurnOrSideTurn(r.Context(), existing) {
			writeError(w, http.StatusConflict, "thread_running", "wait for the current turn to finish before archiving")
			return
		}
		existing.Archived = *in.Archived
		if *in.Archived {
			existing.Status = protocol.ThreadStatusArchived
		} else if existing.Status == protocol.ThreadStatusArchived {
			existing.Status = protocol.ThreadStatusIdle
		}
	} else if s.coordinator != nil && s.coordinator.IsTurnActive(id) && existing.Status == protocol.ThreadStatusIdle {
		// Never clobber an active turn's live status during a concurrent metadata PATCH.
		existing.Status = protocol.ThreadStatusRunning
	}

	if (in.Visibility != nil || in.EditorUserIDs != nil || in.CaptainID != nil) && strings.TrimSpace(existing.CaptainID) != "" {
		if capThread, cErr := s.db.GetThread(r.Context(), strings.TrimSpace(existing.CaptainID)); cErr == nil && capThread.IsCaptain && capThread.Visibility == "private" {
			candidate := existing
			if in.EditorUserIDs != nil {
				candidate.EditorUserIDs = nextEditors
			}
			if !drive.CanShareCaptainDrive(candidate, capThread) {
				writeError(w, http.StatusConflict, "visibility_mismatch", "cannot share a crew thread more widely than its private captain")
				return
			}
		}
	}
	if existing.CaptainID != before.CaptainID || (before.IsCaptain && !existing.IsCaptain) {
		nextCap := existing.CaptainID
		if existing.IsCaptain {
			nextCap = existing.ID
		}
		if !s.requireRetireThreadDriveMirror(w, r.Context(), before, nextCap) {
			return
		}
	}

	updated, err := s.db.UpdateThread(r.Context(), existing)
	if err != nil {
		handleDBError(w, err, "thread not found")
		return
	}
	if in.EditorUserIDs != nil {
		if updated, err = s.db.SetThreadEditors(r.Context(), updated.ID, nextEditors); err != nil {
			handleDBError(w, err, "thread not found")
			return
		}
	}
	if updated.TargetID != before.TargetID || updated.RouteID != before.RouteID || updated.ModelKey != before.ModelKey || updated.Harness != before.Harness {
		s.InvalidateThreadContextCache(updated.ID)
	}
	if changesSharing {
		// TON-224/225: immediately disconnect interactive cloud sockets whose thread read/write
		// access was just revoked or downgraded from editor to viewer.
		s.cloudWS.recheckThread(r.Context(), updated.ID)
	}
	if in.Archived != nil && *in.Archived && !before.Archived && strings.TrimSpace(updated.ParentThreadID) == "" && isCloudTargetID(updated.TargetID) {
		s.endCloudSandbox(r.Context(), updated.ID, protocol.CloudEndRequest) // archived: nothing will run there
	}
	if switchedRuntime {
		if err := s.db.SetThreadMachineID(r.Context(), updated.ID, nextMachineID); err != nil {
			handleDBError(w, err, "bind thread to runtime failed")
			return
		}
		if isCloudTargetID(before.TargetID) && !isCloudTargetID(updated.TargetID) {
			// Moved off the cloud: capture folder/overlay changes first, end sandbox (carrying pre-move
			// checkout path for WIP push), apply to device (TON-213 + TON-217).
			s.returnCloudThreadToDevice(r.Context(), r, before, updated)
		} else if !isCloudTargetID(before.TargetID) && isCloudTargetID(updated.TargetID) {
			// Explicit user-initiated Continue in cloud from a device (TON-213).
			wantCarry := in.CarryLocal == nil || *in.CarryLocal
			s.prepareCloudHandoff(r.Context(), r, before, updated, wantCarry)
		}
		// Keep side threads following the parent's runtime/target cleanly (TON-217).
		if strings.TrimSpace(updated.ParentThreadID) == "" {
			if sides, err := s.db.SyncSideThreadRuntime(r.Context(), updated, nextMachineID); err != nil {
				log.Printf("thread %s: sync side thread runtime: %v", updated.ID, err)
			} else if s.realtimeHub != nil {
				for i := range sides {
					cp := sides[i]
					ev := protocol.WorkspaceEvent{
						WorkspaceID: cp.WorkspaceID,
						Type:        "thread.updated",
						ThreadID:    cp.ID,
						Thread:      &cp,
					}
					if ev.ScopeToThread(cp) {
						s.realtimeHub.BroadcastWorkspaceEvent(ev)
					}
				}
			}
		}
	}
	if demotedCaptain {
		// Chat apps only talk to captains: pause the connectors of a demoted captain.
		s.disableBotConnectors(r.Context(), updated.WorkspaceID, updated.ID)
	}
	if s.realtimeHub != nil {
		cp := updated
		ev := protocol.WorkspaceEvent{
			WorkspaceID: updated.WorkspaceID,
			Type:        "thread.updated",
			ThreadID:    updated.ID,
			Thread:      &cp,
		}
		if ev.ScopeToThread(updated) {
			s.realtimeHub.BroadcastWorkspaceEvent(ev)
		}
		if changesSharing {
			s.notifyLostThreadAccess(before, updated)
		}
	}
	if changesSharing {
		// Side threads follow their parent's sharing (TON-163).
		if err := s.db.SyncSideThreadSharing(r.Context(), updated); err != nil {
			log.Printf("thread %s: sync side thread sharing: %v", updated.ID, err)
		}
		go s.recheckCloudWSThread(updated.ID)
	}
	writeJSON(w, http.StatusOK, updated)
}

// validateThreadEditors checks a new editor list for thread th: workspace members of th's
// workspace (the creator is implied and dropped), at most maxThreadEditors. Returns the
// normalized list, or an HTTP status/code/message when invalid.
func (s *Server) validateThreadEditors(ctx context.Context, th protocol.Thread, ids []string) ([]string, int, string, string) {
	editors := db.NormalizeEditorUserIDs(ids, th.CreatedByUserID)
	if len(editors) > maxThreadEditors {
		return nil, http.StatusBadRequest, "validation_error", fmt.Sprintf("a thread can have at most %d editors", maxThreadEditors)
	}
	for _, uid := range editors {
		if _, err := s.db.GetWorkspaceMemberRole(ctx, th.WorkspaceID, uid); err != nil {
			if errors.Is(err, db.ErrNotFound) {
				return nil, http.StatusBadRequest, "not_a_member", "editors must be members of this workspace"
			}
			return nil, http.StatusInternalServerError, "internal_error", "failed to verify workspace membership"
		}
	}
	return editors, 0, "", ""
}

// maxThreadEditors caps a thread's editor list.
const maxThreadEditors = 50

// notifyLostThreadAccess tells the people who could see before but not after a sharing change
// (the workspace, when a thread goes private; removed editors of a private thread) that the
// thread changed — an id-only event, so their lists refetch and drop it — and closes their
// open thread sockets.
func (s *Server) notifyLostThreadAccess(before, after protocol.Thread) {
	if s.realtimeHub == nil {
		return
	}
	prev, next := protocol.ThreadAudience(before), protocol.ThreadAudience(after)
	if next == nil {
		return // workspace-visible now: nobody lost access
	}
	ev := protocol.WorkspaceEvent{WorkspaceID: after.WorkspaceID, Type: "thread.updated", ThreadID: after.ID}
	if prev != nil {
		keep := make(map[string]bool, len(next))
		for _, id := range next {
			keep[id] = true
		}
		for _, id := range prev {
			if !keep[id] {
				ev.OnlyUserIDs = append(ev.OnlyUserIDs, id)
			}
		}
		if len(ev.OnlyUserIDs) == 0 {
			return
		}
	}
	s.realtimeHub.BroadcastWorkspaceEvent(ev)
	go s.realtimeHub.ReauthorizeThread(after.ID)
}

// hasActiveTurnOrSideTurn reports whether th, any of its side threads, or (for a cloud thread)
// its live running sandbox currently has an active in-process turn lease (TON-217). Relies on
// in-process coordinator/lease state rather than persisted DB busy_holder so a server crash/restart
// can never permanently lock out runtime switches or branch checkouts.
func (s *Server) hasActiveTurnOrSideTurn(ctx context.Context, th protocol.Thread) bool {
	if s.coordinator != nil && s.coordinator.IsTurnActive(th.ID) {
		return true
	}
	if strings.TrimSpace(th.ParentThreadID) != "" {
		return false
	}
	if s.db != nil && s.coordinator != nil {
		if sides, err := s.db.ListThreads(ctx, db.ThreadFilter{
			WorkspaceID:     th.WorkspaceID,
			AllVisibility:   true,
			ParentThreadID:  th.ID,
			IncludeArchived: true,
			Limit:           maxSideThreadsPerParent,
		}); err == nil {
			for _, side := range sides {
				if s.coordinator.IsTurnActive(side.ID) {
					return true
				}
			}
		}
	}
	if s.cloud != nil && s.db != nil && isCloudTargetID(th.TargetID) {
		if live, err := s.db.GetLiveThreadSandbox(ctx, th.ID); err == nil && live.State == protocol.CloudSandboxRunning && s.cloud.Busy(live.ID) {
			return true
		}
	}
	return false
}

func (s *Server) cancelSideTurns(ctx context.Context, workspaceID, parentID string) {
	if s.coordinator == nil || s.db == nil || strings.TrimSpace(parentID) == "" {
		return
	}
	sides, err := s.db.ListThreads(ctx, db.ThreadFilter{
		WorkspaceID:     workspaceID,
		AllVisibility:   true,
		ParentThreadID:  parentID,
		IncludeArchived: true,
		Limit:           maxSideThreadsPerParent,
	})
	if err != nil {
		return
	}
	for _, side := range sides {
		if s.coordinator.IsTurnActive(side.ID) {
			_ = s.coordinator.CancelTurn(ctx, side.ID)
		}
	}
}

// threadRefWritable reports whether the caller may change thread threadID (canWriteThread).
func (s *Server) threadRefWritable(r *http.Request, threadID string) bool {
	th, err := s.db.GetThread(r.Context(), strings.TrimSpace(threadID))
	return err == nil && s.canWriteThread(r.Context(), writerPrincipal(r), th)
}

func (s *Server) handleDeleteThread(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(chi.URLParam(r, "id"))
	existing, ok := s.loadDeletableThread(w, r, id)
	if !ok {
		return
	}
	if s.coordinator != nil && s.coordinator.IsTurnActive(id) {
		_ = s.coordinator.CancelTurn(r.Context(), id)
	}
	if strings.TrimSpace(existing.ParentThreadID) == "" {
		s.cancelSideTurns(r.Context(), existing.WorkspaceID, id)
	}
	// A deleted captain's crew would otherwise lose their captain and fall into the owner's
	// thread list; archive them first, as DELETE /bots/{id} does.
	if existing.IsCaptain {
		if err := s.archiveBotCrew(r.Context(), existing.WorkspaceID, existing.ID); err != nil {
			handleDBError(w, err, "archive crew failed")
			return
		}
	}
	driveBlobKeys, err := s.db.DeleteThreadReturningDriveBlobs(r.Context(), id)
	if err != nil {
		handleDBError(w, err, "thread not found")
		return
	}
	s.cleanupOrphanDriveBlobs(r.Context(), driveBlobKeys)
	// Its cloud sandbox ends with it (the row stays as history). Deleting a side thread never
	// ends its parent's shared sandbox (TON-217). Triggered after DB deletion succeeds so a failed
	// DELETE never destroys the live sandbox.
	if strings.TrimSpace(existing.ParentThreadID) == "" {
		s.endCloudSandbox(r.Context(), id, protocol.CloudEndThreadDeleted)
	}
	go s.recheckCloudWSThread(id)
	if s.realtimeHub != nil {
		ev := protocol.WorkspaceEvent{
			WorkspaceID: existing.WorkspaceID,
			Type:        "thread.deleted",
			ThreadID:    id,
		}
		if ev.ScopeToThread(existing) {
			s.realtimeHub.BroadcastWorkspaceEvent(ev)
		}
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleSendTurn(w http.ResponseWriter, r *http.Request) {
	threadID := strings.TrimSpace(chi.URLParam(r, "id"))
	thread, ok := s.loadWritableRunnableThread(w, r, threadID)
	if !ok {
		return
	}
	var in struct {
		Message        string                    `json:"message"`
		Attachments    []protocol.TurnAttachment `json:"attachments"`
		Harness        protocol.HarnessID        `json:"harness"`
		ModelKey       string                    `json:"modelKey"`
		RouteID        string                    `json:"routeId"`
		Effort         protocol.EffortLevel      `json:"effort"`
		FastMode       *bool                     `json:"fastMode"`
		PlanMode       *bool                     `json:"planMode"`
		PermissionMode string                    `json:"permissionMode"`
		// Intent: the message was sent as a command (TON-176); unknown values are dropped.
		Intent string `json:"intent"`
	}
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	if strings.TrimSpace(in.Message) == "" && len(in.Attachments) == 0 {
		writeError(w, http.StatusBadRequest, "validation_error", "message or attachments is required")
		return
	}
	if resolvedAtts, status, code, msg := s.resolveUploadedAttachments(r.Context(), r, threadID, in.Attachments); status != 0 {
		writeError(w, status, code, msg)
		return
	} else {
		in.Attachments = resolvedAtts
	}
	if err := harness.ValidateAttachments(in.Attachments); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_attachment", err.Error())
		return
	}
	if !s.turnKeepsPermissionMode(w, r, threadID, in.PermissionMode) {
		return
	}
	// Starting a turn on an idle crew thread counts toward its captain's maxConcurrentCrew
	// (agents could otherwise create idle crew and send to each). Steering a running one
	// doesn't add a running crew, so the thread itself is not counted.
	if th, err := s.db.GetThread(r.Context(), threadID); err == nil && th.CaptainID != "" && th.Status == protocol.ThreadStatusIdle {
		if bot, err := s.db.GetThread(r.Context(), th.CaptainID); err == nil && bot.IsCaptain {
			unlock, ok := s.crewLimitAllowsExcluding(w, r, bot, th.ID)
			if !ok {
				return
			}
			defer unlock()
		}
	}

	// A per-send route switch must be the caller's own or shared. The thread's current route is
	// left to the turn, which fails calmly when it is another member's personal one.
	wsID, callerUserID := s.machineWorkspace(r)
	if in.RouteID != thread.RouteID && !s.refuseForeignPersonalRoute(w, r, wsID, in.RouteID) {
		return
	}
	// Per-send overrides apply onto the thread: the result must still fit together (TON-144).
	if in.Harness != "" || strings.TrimSpace(in.ModelKey) != "" || strings.TrimSpace(in.RouteID) != "" {
		h, mk, rid := thread.Harness, thread.ModelKey, thread.RouteID
		if in.Harness != "" {
			h = in.Harness
		}
		if v := strings.TrimSpace(in.ModelKey); v != "" {
			mk = v
		}
		if v := strings.TrimSpace(in.RouteID); v != "" {
			rid = v
		}
		if !s.refuseIncompatibleModel(w, r, h, rid, mk) {
			return
		}
	}
	input := turn.StartTurnInput{
		Message:        in.Message,
		Attachments:    in.Attachments,
		Harness:        in.Harness,
		ModelKey:       strings.TrimSpace(in.ModelKey),
		RouteID:        strings.TrimSpace(in.RouteID),
		Effort:         in.Effort,
		FastMode:       in.FastMode,
		PlanMode:       in.PlanMode,
		PermissionMode: strings.TrimSpace(in.PermissionMode),
		UserID:         callerUserID,
		Intent:         protocol.NormalizeTurnIntent(in.Intent),
	}
	var res turn.SendResult
	var err error
	if protocol.IsWorkstream(thread) {
		// Every member's message makes a workstream answer (TON-228): while another member's
		// turn runs it waits on the server (202 queued) and is sent when that turn ends. A
		// queued message keeps the thread's settings: per-send overrides apply to own turns only.
		var qr turn.QueueResult
		qr, err = s.coordinator.SendOrQueue(r.Context(), threadID, input)
		if err == nil && qr.Queued != nil {
			writeJSON(w, http.StatusAccepted, struct {
				Queued *protocol.QueuedMessage `json:"queued"`
			}{Queued: qr.Queued})
			return
		}
		res = qr.SendResult
	} else {
		res, err = s.coordinator.SendOrSteer(r.Context(), threadID, input)
	}
	if err != nil {
		writeSendTurnError(w, err)
		return
	}
	if res.Steer != nil {
		// A live turn accepted the message as a steer: 202 with a body the client can tell apart
		// from a TurnRecord (`steered: true`).
		writeJSON(w, http.StatusAccepted, struct {
			Steered bool   `json:"steered"`
			SteerID string `json:"steerId"`
			TurnID  string `json:"turnId"`
			Status  string `json:"status"`
		}{Steered: true, SteerID: res.Steer.SteerID, TurnID: res.Steer.TurnID, Status: res.Steer.Status})
		return
	}
	if res.Turn != nil && protocol.UsesChatLayout(thread) {
		res.Turn.SenderUserID = callerUserID // the chat draws who sent it (TON-228)
	}
	writeJSON(w, http.StatusCreated, res.Turn)
}

// agentSenderThread is the agent thread making this request: the turn token's thread, or for
// a local-owner caller (an agent on the server's own computer) the ActingThreadHeader thread.
// ok is false for the owner's own requests.
func (s *Server) agentSenderThread(r *http.Request) (protocol.Thread, bool) {
	p := auth.FromContext(r.Context())
	threadID := ""
	switch p.Kind {
	case auth.PrincipalTurn:
		threadID = strings.TrimSpace(p.ThreadID)
	case auth.PrincipalLocalOwner:
		threadID = strings.TrimSpace(r.Header.Get(ActingThreadHeader))
	}
	if threadID == "" || s.db == nil {
		return protocol.Thread{}, false
	}
	th, err := s.db.GetThread(r.Context(), threadID)
	if err != nil {
		return protocol.Thread{}, false
	}
	return th, true
}

// threadMessageHeader is the plain-text first line the receiving agent sees; the UI draws the
// structured Source instead.
func threadMessageHeader(sender protocol.Thread) string {
	ref := strings.TrimSpace(sender.Code)
	if ref == "" {
		ref = sender.ID
	}
	title := strings.Join(strings.Fields(sender.Title), " ")
	if title == "" {
		return "[message from " + ref + "]"
	}
	return fmt.Sprintf("[message from %s %q]", ref, title)
}

// handleSendThreadMessage is `ton threads tell`: an agent thread messages another thread as
// itself. It steers the target's live turn or starts one, like POST /turns, but the turn or
// steer records the sender so the UI does not draw it as the owner's own message.
func (s *Server) handleSendThreadMessage(w http.ResponseWriter, r *http.Request) {
	threadID := strings.TrimSpace(chi.URLParam(r, "id"))
	target, ok := s.loadWritableRunnableThread(w, r, threadID)
	if !ok {
		return
	}
	sender, isAgent := s.agentSenderThread(r)
	if !isAgent {
		writeError(w, http.StatusBadRequest, "no_sender",
			"only an agent thread can send a thread message; use POST /turns (ton threads send) as the owner")
		return
	}
	if sender.ID == target.ID {
		writeError(w, http.StatusBadRequest, "validation_error", "a thread cannot message itself")
		return
	}
	var in struct {
		Message     string                    `json:"message"`
		Attachments []protocol.TurnAttachment `json:"attachments"`
	}
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	body := strings.TrimSpace(in.Message)
	if body == "" && len(in.Attachments) == 0 {
		writeError(w, http.StatusBadRequest, "validation_error", "message or attachments is required")
		return
	}
	if resolvedAtts, status, code, msg := s.resolveUploadedAttachments(r.Context(), r, target.ID, in.Attachments); status != 0 {
		writeError(w, status, code, msg)
		return
	} else {
		in.Attachments = resolvedAtts
	}
	if err := harness.ValidateAttachments(in.Attachments); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_attachment", err.Error())
		return
	}
	// Starting a turn on an idle crew thread counts toward its captain's maxConcurrentCrew.
	if target.CaptainID != "" && target.Status == protocol.ThreadStatusIdle {
		if bot, err := s.db.GetThread(r.Context(), target.CaptainID); err == nil && bot.IsCaptain {
			unlock, ok := s.crewLimitAllowsExcluding(w, r, bot, target.ID)
			if !ok {
				return
			}
			defer unlock()
		}
	}

	message := threadMessageHeader(sender)
	if body != "" {
		message += "\n" + body
	}
	_, callerUserID := s.machineWorkspace(r)
	res, err := s.coordinator.SendOrSteer(r.Context(), target.ID, turn.StartTurnInput{
		Message:     message,
		Attachments: in.Attachments,
		UserID:      callerUserID,
		AutoWake:    true,
		Source: &protocol.MessageSource{
			Kind:       protocol.MessageSourceThread,
			ThreadID:   sender.ID,
			ThreadCode: strings.TrimSpace(sender.Code),
			Title:      strings.TrimSpace(sender.Title),
			IsBot:      sender.IsCaptain,
		},
	})
	if err != nil {
		switch {
		case errors.Is(err, db.ErrNotFound):
			writeError(w, http.StatusNotFound, "not_found", "thread not found")
		case errors.Is(err, turn.ErrSenderNotDeviceOwner):
			writeError(w, http.StatusForbidden, errCodePersonalDevice, personalDeviceMessage)
		case errors.Is(err, turn.ErrParentThreadUnavailable):
			writeError(w, http.StatusConflict, "parent_thread_unavailable", err.Error())
		case errors.Is(err, turn.ErrTurnAlreadyActive):
			writeTurnBusy(w, err)
		default:
			writeError(w, http.StatusInternalServerError, "start_turn_failed", err.Error())
		}
		return
	}
	if res.Steer != nil {
		writeJSON(w, http.StatusAccepted, struct {
			Steered bool   `json:"steered"`
			SteerID string `json:"steerId"`
			TurnID  string `json:"turnId"`
			Status  string `json:"status"`
		}{Steered: true, SteerID: res.Steer.SteerID, TurnID: res.Steer.TurnID, Status: res.Steer.Status})
		return
	}
	writeJSON(w, http.StatusCreated, res.Turn)
}

func (s *Server) handleEditTurn(w http.ResponseWriter, r *http.Request) {
	threadID := strings.TrimSpace(chi.URLParam(r, "id"))
	thread, ok := s.loadWritableRunnableThread(w, r, threadID)
	if !ok {
		return
	}
	turnID := strings.TrimSpace(chi.URLParam(r, "turnId"))
	var in struct {
		Message        string                     `json:"message"`
		Attachments    *[]protocol.TurnAttachment `json:"attachments"`
		Harness        protocol.HarnessID         `json:"harness"`
		ModelKey       string                     `json:"modelKey"`
		RouteID        string                     `json:"routeId"`
		Effort         protocol.EffortLevel       `json:"effort"`
		FastMode       *bool                      `json:"fastMode"`
		PlanMode       *bool                      `json:"planMode"`
		PermissionMode string                     `json:"permissionMode"`
		Intent         string                     `json:"intent"`
	}
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	var attachments []protocol.TurnAttachment
	attachmentsProvided := in.Attachments != nil
	if attachmentsProvided {
		attachments = *in.Attachments
	}
	if strings.TrimSpace(in.Message) == "" && attachmentsProvided && len(attachments) == 0 {
		writeError(w, http.StatusBadRequest, "validation_error", "message or attachments is required")
		return
	}
	if attachmentsProvided && len(attachments) > 0 {
		if resolvedAtts, status, code, msg := s.resolveUploadedAttachments(r.Context(), r, threadID, attachments); status != 0 {
			writeError(w, status, code, msg)
			return
		} else {
			attachments = resolvedAtts
		}
	}

	wsID, callerUserID := s.machineWorkspace(r)
	if in.RouteID != thread.RouteID && !s.refuseForeignPersonalRoute(w, r, wsID, in.RouteID) {
		return
	}
	rec, err := s.coordinator.EditTurn(r.Context(), threadID, turnID, in.Message, turn.StartTurnInput{
		Attachments:         attachments,
		AttachmentsProvided: attachmentsProvided,
		Harness:             in.Harness,
		ModelKey:            strings.TrimSpace(in.ModelKey),
		RouteID:             strings.TrimSpace(in.RouteID),
		Effort:              in.Effort,
		FastMode:            in.FastMode,
		PlanMode:            in.PlanMode,
		PermissionMode:      strings.TrimSpace(in.PermissionMode),
		UserID:              callerUserID,
		Intent:              protocol.NormalizeTurnIntent(in.Intent),
	})
	if err != nil {
		switch {
		case errors.Is(err, turn.ErrWorkstreamHistoryShared):
			writeError(w, http.StatusForbidden, "workstream_history_shared", err.Error())
		case errors.Is(err, db.ErrNotFound), errors.Is(err, turn.ErrTurnNotFound):
			writeError(w, http.StatusNotFound, "not_found", err.Error())
		case errors.Is(err, turn.ErrSenderNotDeviceOwner):
			writeError(w, http.StatusForbidden, errCodePersonalDevice, personalDeviceMessage)
		case errors.Is(err, turn.ErrParentThreadUnavailable):
			writeError(w, http.StatusConflict, "parent_thread_unavailable", err.Error())
		case errors.Is(err, turn.ErrTurnAlreadyActive):
			writeTurnBusy(w, err)
		default:
			writeError(w, http.StatusInternalServerError, "edit_turn_failed", err.Error())
		}
		return
	}
	writeJSON(w, http.StatusCreated, rec)
}

func (s *Server) handleCancelTurn(w http.ResponseWriter, r *http.Request) {
	threadID := strings.TrimSpace(chi.URLParam(r, "id"))
	if _, ok := s.loadWritableThread(w, r, threadID); !ok {
		return
	}
	if err := s.coordinator.CancelTurn(r.Context(), threadID); err != nil {
		if errors.Is(err, turn.ErrNoActiveTurn) {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		writeError(w, http.StatusInternalServerError, "cancel_failed", err.Error())
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleSteerTurn(w http.ResponseWriter, r *http.Request) {
	threadID := strings.TrimSpace(chi.URLParam(r, "id"))
	if _, ok := s.loadWritableRunnableThread(w, r, threadID); !ok {
		return
	}
	var in struct {
		Text        string                    `json:"text"`
		Attachments []protocol.TurnAttachment `json:"attachments"`
		Intent      string                    `json:"intent"`
	}
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	if strings.TrimSpace(in.Text) == "" && len(in.Attachments) == 0 {
		writeError(w, http.StatusBadRequest, "validation_error", "text or attachments is required")
		return
	}
	if resolvedAtts, status, code, msg := s.resolveUploadedAttachments(r.Context(), r, threadID, in.Attachments); status != 0 {
		writeError(w, status, code, msg)
		return
	} else {
		in.Attachments = resolvedAtts
	}
	if err := harness.ValidateAttachments(in.Attachments); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_attachment", err.Error())
		return
	}
	steerCtx := turn.WithSteerIntent(r.Context(), protocol.NormalizeTurnIntent(in.Intent))
	receipt, err := s.coordinator.SteerTurnWithAttachments(steerCtx, threadID, in.Text, in.Attachments)
	if err != nil {
		if errors.Is(err, turn.ErrTurnOwnerOnly) {
			writeTurnBusy(w, err)
			return
		}
		if errors.Is(err, turn.ErrNoActiveTurn) {
			writeError(w, http.StatusConflict, "no_active_turn", err.Error())
			return
		}
		writeError(w, http.StatusInternalServerError, "steer_failed", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, receipt)
}

// handleRetryCheckout re-runs a thread whose project checkout failed (the Retry fix action).
func (s *Server) handleRetryCheckout(w http.ResponseWriter, r *http.Request) {
	threadID := strings.TrimSpace(chi.URLParam(r, "id"))
	if _, ok := s.loadWritableRunnableThread(w, r, threadID); !ok {
		return
	}
	if s.coordinator.IsTurnActive(threadID) {
		writeError(w, http.StatusConflict, "turn_already_active", "the thread is already running")
		return
	}
	rec, err := s.coordinator.RetryCheckout(r.Context(), threadID, turn.StartTurnInput{UserID: s.callerUserID(r)})
	if err != nil {
		if errors.Is(err, turn.ErrWorkstreamHistoryShared) || errors.Is(err, turn.ErrWorkstreamNotMember) {
			writeError(w, http.StatusConflict, "workstream_retry_refused", err.Error())
			return
		}
		if errors.Is(err, turn.ErrNothingToRetry) {
			writeError(w, http.StatusConflict, "nothing_to_retry", err.Error())
			return
		}
		if errors.Is(err, turn.ErrSenderNotDeviceOwner) {
			writeError(w, http.StatusForbidden, errCodePersonalDevice, personalDeviceMessage)
			return
		}
		if errors.Is(err, turn.ErrParentThreadUnavailable) {
			writeError(w, http.StatusConflict, "parent_thread_unavailable", err.Error())
			return
		}
		writeError(w, http.StatusInternalServerError, "retry_failed", err.Error())
		return
	}
	if rec.ID == "" {
		w.WriteHeader(http.StatusAccepted)
		return
	}
	writeJSON(w, http.StatusAccepted, rec)
}

func (s *Server) handleCancelSteer(w http.ResponseWriter, r *http.Request) {
	threadID := strings.TrimSpace(chi.URLParam(r, "id"))
	if _, ok := s.loadWritableThread(w, r, threadID); !ok {
		return
	}
	steerID := strings.TrimSpace(chi.URLParam(r, "steerId"))
	if steerID == "" {
		writeError(w, http.StatusBadRequest, "validation_error", "steerId is required")
		return
	}
	err := s.coordinator.CancelSteer(r.Context(), threadID, steerID)
	if err != nil {
		switch {
		case errors.Is(err, harness.ErrSteerAlreadyDelivered):
			writeError(w, http.StatusConflict, "already_delivered", "steer message was already consumed by the harness")
		case errors.Is(err, turn.ErrNoActiveTurn):
			writeError(w, http.StatusConflict, "already_delivered", "no active turn on this thread")
		case errors.Is(err, harness.ErrSteerNotFound):
			writeError(w, http.StatusNotFound, "not_found", "steer not found")
		default:
			writeError(w, http.StatusInternalServerError, "cancel_steer_failed", err.Error())
		}
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleRewindTurn(w http.ResponseWriter, r *http.Request) {
	threadID := strings.TrimSpace(chi.URLParam(r, "id"))
	rewound, ok := s.loadWritableRunnableThread(w, r, threadID)
	if !ok {
		return
	}
	turnID := strings.TrimSpace(chi.URLParam(r, "turnId"))
	var in struct {
		RestoreFiles bool `json:"restoreFiles"`
	}
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	if strings.TrimSpace(rewound.ParentThreadID) != "" {
		// A side thread never changed files; restoring would touch its parent's checkout.
		in.RestoreFiles = false
	}
	res, err := s.coordinator.RewindTurn(turn.WithSender(r.Context(), s.callerUserID(r)), threadID, turnID, in.RestoreFiles)
	if err != nil {
		switch {
		case errors.Is(err, turn.ErrWorkstreamHistoryShared):
			writeError(w, http.StatusForbidden, "workstream_history_shared", err.Error())
		case errors.Is(err, db.ErrNotFound), errors.Is(err, turn.ErrTurnNotFound):
			writeError(w, http.StatusNotFound, "not_found", err.Error())
		case errors.Is(err, turn.ErrSenderNotDeviceOwner):
			writeError(w, http.StatusForbidden, errCodePersonalDevice, personalDeviceMessage)
		case errors.Is(err, turn.ErrTurnAlreadyActive):
			writeTurnBusy(w, err)
		default:
			writeError(w, http.StatusInternalServerError, "rewind_failed", err.Error())
		}
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleAskBtw(w http.ResponseWriter, r *http.Request) {
	threadID := strings.TrimSpace(chi.URLParam(r, "id"))
	if _, ok := s.loadWritableRunnableThread(w, r, threadID); !ok {
		return
	}
	var in struct {
		Question    string                    `json:"question"`
		Attachments []protocol.TurnAttachment `json:"attachments"`
	}
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	if strings.TrimSpace(in.Question) == "" && len(in.Attachments) == 0 {
		writeError(w, http.StatusBadRequest, "validation_error", "question or attachments is required")
		return
	}
	if resolvedAtts, status, code, msg := s.resolveUploadedAttachments(r.Context(), r, threadID, in.Attachments); status != 0 {
		writeError(w, status, code, msg)
		return
	} else {
		in.Attachments = resolvedAtts
	}
	if err := harness.ValidateAttachments(in.Attachments); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_attachment", err.Error())
		return
	}
	ans, err := s.coordinator.AskBtw(r.Context(), threadID, in.Question, in.Attachments)
	if err != nil {
		var routeErr *turn.RouteError
		switch {
		case errors.As(err, &routeErr):
			writeError(w, http.StatusBadRequest, routeErr.Code, routeErr.Message)
		case errors.Is(err, db.ErrNotFound):
			writeError(w, http.StatusNotFound, "not_found", "thread not found")
		default:
			writeError(w, http.StatusInternalServerError, "btw_failed", err.Error())
		}
		return
	}
	writeJSON(w, http.StatusOK, ans)
}

func (s *Server) handleDeleteBtw(w http.ResponseWriter, r *http.Request) {
	threadID := strings.TrimSpace(chi.URLParam(r, "id"))
	if _, ok := s.loadWritableThread(w, r, threadID); !ok {
		return
	}
	btwID := strings.TrimSpace(chi.URLParam(r, "btwId"))
	if btwID == "" {
		writeError(w, http.StatusBadRequest, "validation_error", "btwId is required")
		return
	}
	if err := s.db.DeleteBtwEntry(r.Context(), threadID, btwID); err != nil {
		handleDBError(w, err, "delete btw entry failed")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleClearBtw(w http.ResponseWriter, r *http.Request) {
	threadID := strings.TrimSpace(chi.URLParam(r, "id"))
	if _, ok := s.loadWritableThread(w, r, threadID); !ok {
		return
	}
	if err := s.db.ClearBtwEntries(r.Context(), threadID); err != nil {
		handleDBError(w, err, "clear btw entries failed")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleCompactThread(w http.ResponseWriter, r *http.Request) {
	threadID := strings.TrimSpace(chi.URLParam(r, "id"))
	if _, ok := s.loadWritableRunnableThread(w, r, threadID); !ok {
		return
	}
	if err := s.coordinator.CompactThread(r.Context(), threadID); err != nil {
		switch {
		case errors.Is(err, db.ErrNotFound):
			writeError(w, http.StatusNotFound, "not_found", "thread not found")
		case errors.Is(err, turn.ErrSenderNotDeviceOwner):
			writeError(w, http.StatusForbidden, errCodePersonalDevice, personalDeviceMessage)
		case errors.Is(err, turn.ErrTurnAlreadyActive):
			writeTurnBusy(w, err)
		default:
			writeError(w, http.StatusInternalServerError, "compact_failed", err.Error())
		}
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleDecidePlan(w http.ResponseWriter, r *http.Request) {
	threadID := strings.TrimSpace(chi.URLParam(r, "id"))
	if _, ok := s.loadWritableRunnableThread(w, r, threadID); !ok {
		return
	}
	planID := strings.TrimSpace(chi.URLParam(r, "planId"))
	var in struct {
		Decision       protocol.PlanDecision `json:"decision"`
		Markdown       string                `json:"markdown"`
		Feedback       string                `json:"feedback"`
		PermissionMode string                `json:"permissionMode"`
	}
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	// Approving leaves plan mode and runs with bypassPermissions whatever permissionMode the
	// client sends; DecidePlan persists both once the planning turn has ended, so a refused
	// decision changes nothing.
	if err := s.coordinator.DecidePlan(r.Context(), threadID, planID, in.Decision, in.Markdown, in.Feedback); err != nil {
		switch {
		case errors.Is(err, db.ErrNotFound), errors.Is(err, turn.ErrPlanNotFound):
			writeError(w, http.StatusNotFound, "not_found", err.Error())
		case errors.Is(err, turn.ErrInvalidPlanDecision):
			writeError(w, http.StatusBadRequest, "invalid_decision", err.Error())
		case errors.Is(err, turn.ErrPlanAlreadyDecided):
			writeError(w, http.StatusConflict, "plan_already_decided", "This plan was already decided.")
		case errors.Is(err, turn.ErrPlanTurnBusy):
			writeError(w, http.StatusConflict, "plan_turn_busy", "The planning turn is still stopping. Try again in a moment.")
		case errors.Is(err, turn.ErrSenderNotDeviceOwner):
			writeError(w, http.StatusForbidden, errCodePersonalDevice, personalDeviceMessage)
		case errors.Is(err, turn.ErrTurnAlreadyActive):
			writeError(w, http.StatusConflict, "turn_already_active", "Another turn is running on this thread. Wait for it to finish or stop it, then build the plan.")
		default:
			writeError(w, http.StatusInternalServerError, "plan_decide_failed", err.Error())
		}
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleDecideApproval(w http.ResponseWriter, r *http.Request) {
	threadID := strings.TrimSpace(chi.URLParam(r, "id"))
	if _, ok := s.loadWritableRunnableThread(w, r, threadID); !ok {
		return
	}
	approvalID := strings.TrimSpace(chi.URLParam(r, "approvalId"))
	var in struct {
		Decision protocol.ApprovalDecision `json:"decision"`
	}
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	if err := s.coordinator.DecideApproval(r.Context(), threadID, approvalID, in.Decision); err != nil {
		if errors.Is(err, turn.ErrPendingNotFound) {
			writeError(w, http.StatusNotFound, "not_found", err.Error())
			return
		}
		writeError(w, http.StatusBadRequest, "approval_failed", err.Error())
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleAnswerQuestion(w http.ResponseWriter, r *http.Request) {
	threadID := strings.TrimSpace(chi.URLParam(r, "id"))
	if _, ok := s.loadWritableRunnableThread(w, r, threadID); !ok {
		return
	}
	questionID := strings.TrimSpace(chi.URLParam(r, "questionId"))
	var in struct {
		Answers protocol.QuestionAnswers `json:"answers"`
		Skipped bool                     `json:"skipped"`
	}
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	if err := s.coordinator.AnswerQuestion(r.Context(), threadID, questionID, in.Answers, in.Skipped); err != nil {
		if errors.Is(err, turn.ErrTurnOwnerOnly) {
			writeError(w, http.StatusForbidden, "turn_owner_only", "Only the member whose turn this is can answer its questions.")
			return
		}
		if errors.Is(err, turn.ErrPendingNotFound) {
			writeError(w, http.StatusNotFound, "not_found", err.Error())
			return
		}
		writeError(w, http.StatusBadRequest, "question_failed", err.Error())
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// handleResumeTask continues a stopped/interrupted Claude Code subagent (body: optional
// `{message}`). 202 `{resumed, taskId, steered, steerId?, turnId}`: steered into the live turn
// when one accepts input, else a new turn was started.
func (s *Server) handleResumeTask(w http.ResponseWriter, r *http.Request) {
	threadID := strings.TrimSpace(chi.URLParam(r, "id"))
	if _, ok := s.loadWritableRunnableThread(w, r, threadID); !ok {
		return
	}
	taskID := strings.TrimSpace(chi.URLParam(r, "taskId"))
	var in struct {
		Message string `json:"message"`
	}
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	res, err := s.coordinator.ResumeTask(r.Context(), threadID, taskID, in.Message)
	if err != nil {
		switch {
		case errors.Is(err, db.ErrNotFound), errors.Is(err, turn.ErrTaskNotFound):
			writeError(w, http.StatusNotFound, "not_found", err.Error())
		case errors.Is(err, turn.ErrTaskNotResumable):
			writeError(w, http.StatusConflict, "task_not_resumable", err.Error())
		case errors.Is(err, turn.ErrSenderNotDeviceOwner):
			writeError(w, http.StatusForbidden, errCodePersonalDevice, personalDeviceMessage)
		case errors.Is(err, turn.ErrTurnAlreadyActive):
			writeTurnBusy(w, err)
		default:
			writeError(w, http.StatusInternalServerError, "resume_task_failed", err.Error())
		}
		return
	}
	out := struct {
		Resumed bool   `json:"resumed"`
		TaskID  string `json:"taskId"`
		Steered bool   `json:"steered"`
		SteerID string `json:"steerId,omitempty"`
		TurnID  string `json:"turnId"`
	}{Resumed: true, TaskID: res.TaskID}
	if res.Send.Steer != nil {
		out.Steered = true
		out.SteerID = res.Send.Steer.SteerID
		out.TurnID = res.Send.Steer.TurnID
	} else if res.Send.Turn != nil {
		out.TurnID = res.Send.Turn.ID
	}
	writeJSON(w, http.StatusAccepted, out)
}

func (s *Server) handleStopTask(w http.ResponseWriter, r *http.Request) {
	threadID := strings.TrimSpace(chi.URLParam(r, "id"))
	if _, ok := s.loadWritableThread(w, r, threadID); !ok {
		return
	}
	taskID := strings.TrimSpace(chi.URLParam(r, "taskId"))
	if taskID == "" {
		writeError(w, http.StatusBadRequest, "validation_error", "taskId is required")
		return
	}
	if err := s.coordinator.StopTask(r.Context(), threadID, taskID); err != nil {
		if errors.Is(err, db.ErrNotFound) || errors.Is(err, turn.ErrTaskNotFound) {
			writeError(w, http.StatusNotFound, "not_found", err.Error())
			return
		}
		writeError(w, http.StatusInternalServerError, "stop_task_failed", err.Error())
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// crewDefaults are the runtime and model a bot's new crew thread gets when the request leaves
// them out.
type crewDefaults struct {
	machineID, targetID string
	harness             protocol.HarnessID
	modelKey, routeID   string
	// modelHarness is the harness modelKey was picked for: the model is only inherited by a
	// crew thread running that harness.
	modelHarness protocol.HarnessID
	effort       protocol.EffortLevel
}

// crewDefaultsFor resolves a bot's crew defaults: each BotConfig.Crew* value when set, else the
// bot thread's own (an empty crew config means "same as the bot"). The crew model and route go
// together: BotConfig.CrewModelKey with CrewRouteID, else the bot's model with the bot's route.
func crewDefaultsFor(bot protocol.Thread) crewDefaults {
	var cfg protocol.BotConfig
	if bot.BotConfig != nil {
		cfg = *bot.BotConfig
	}
	d := crewDefaults{harness: cfg.CrewHarness, effort: cfg.CrewEffort}
	switch {
	case strings.TrimSpace(cfg.CrewMachineID) != "":
		d.machineID = strings.TrimSpace(cfg.CrewMachineID)
	case strings.TrimSpace(cfg.CrewTargetID) != "":
		d.targetID = strings.TrimSpace(cfg.CrewTargetID)
	default:
		d.targetID = bot.TargetID
	}
	if d.harness == "" {
		d.harness = bot.Harness
	}
	if m := strings.TrimSpace(cfg.CrewModelKey); m != "" {
		d.modelKey, d.routeID, d.modelHarness = m, strings.TrimSpace(cfg.CrewRouteID), d.harness
	} else {
		d.modelKey, d.routeID, d.modelHarness = strings.TrimSpace(bot.ModelKey), strings.TrimSpace(bot.RouteID), bot.Harness
	}
	if d.effort == "" {
		d.effort = bot.Effort
	}
	return d
}

// crewLimitMessage is the error of a refused crew thread (code crewLimitCode, HTTP 429): the
// bot's running crew count and its BotConfig.MaxConcurrentCrew.
const (
	crewLimitCode    = "crew_limit"
	crewLimitMessage = "bot already has %d running crew (maxConcurrentCrew=%d); wait for one to finish or raise the limit"
)

// crewCreateLocks serializes crew creation per bot so concurrent requests cannot both pass the
// MaxConcurrentCrew check.
var crewCreateLocks sync.Map // bot id -> *sync.Mutex

// crewLimitAllows enforces BotConfig.MaxConcurrentCrew (> 0) on a new crew thread of bot when
// an agent asks for it: a turn token, or the local `ton` CLI acting as the bot or one of its
// crew (ActingThreadHeader). The owner's own requests are never limited. Running and awaiting_*
// crew count; idle, error and archived ones do not. On refusal it writes 429 and returns false;
// otherwise the returned unlock must be called once the thread (and its first turn) is started.
func (s *Server) crewLimitAllows(w http.ResponseWriter, r *http.Request, bot protocol.Thread) (func(), bool) {
	return s.crewLimitAllowsExcluding(w, r, bot, "")
}

// botMaxConcurrentCrew is the live-crew cap of bot: botConfig.maxConcurrentCrew, else
// turn.DefaultMaxConcurrentCrew (the cap its preamble tells it about).
func botMaxConcurrentCrew(bot protocol.Thread) int {
	if bot.BotConfig != nil {
		return turn.EffectiveMaxConcurrentCrew(bot.BotConfig.MaxConcurrentCrew)
	}
	return turn.DefaultMaxConcurrentCrew
}

// crewLimitAllowsExcluding is crewLimitAllows for starting a turn on an existing crew thread
// (exclude): that thread is not counted, so a running crew can be steered.
func (s *Server) crewLimitAllowsExcluding(w http.ResponseWriter, r *http.Request, bot protocol.Thread, exclude string) (func(), bool) {
	noop := func() {}
	if s.db == nil || !s.isAgentRequestFor(r, bot) {
		return noop, true
	}
	v, _ := crewCreateLocks.LoadOrStore(bot.ID, &sync.Mutex{})
	mu := v.(*sync.Mutex)
	mu.Lock()
	n, err := s.db.CountActiveCrew(r.Context(), bot.WorkspaceID, bot.ID, exclude)
	if err != nil {
		mu.Unlock()
		handleDBError(w, err, "count crew failed")
		return noop, false
	}
	if limit := botMaxConcurrentCrew(bot); n >= limit {
		mu.Unlock()
		writeError(w, http.StatusTooManyRequests, crewLimitCode, fmt.Sprintf(crewLimitMessage, n, limit))
		return noop, false
	}
	return mu.Unlock, true
}

// isAgentRequestFor reports whether r comes from an agent of bot rather than its owner: any
// turn token, or a local-owner caller whose ActingThreadHeader names the bot or one of its crew.
func (s *Server) isAgentRequestFor(r *http.Request, bot protocol.Thread) bool {
	p := auth.FromContext(r.Context())
	switch p.Kind {
	case auth.PrincipalTurn:
		return true
	case auth.PrincipalLocalOwner:
		acting := strings.TrimSpace(r.Header.Get(ActingThreadHeader))
		if acting == "" {
			return false
		}
		if acting == bot.ID {
			return true
		}
		th, err := s.db.GetThread(r.Context(), acting)
		return err == nil && (th.CaptainID == bot.ID || th.IntegrationBotID == bot.ID)
	default:
		return false
	}
}

// turnAllowedTarget reports whether a turn token's thread may spawn a crew thread on targetID:
// always on its own target, and for a Bot (captain) also on its owner-configured BotConfig
// crew target or crew machine (verified within the same workspace).
func (s *Server) turnAllowedTarget(ctx context.Context, own protocol.Thread, targetID string) bool {
	if targetID == own.TargetID {
		return true
	}
	if own.IntegrationBotID != "" && !own.IsCaptain && s.db != nil {
		// An integration thread places crew where its captain may.
		if bot, err := s.db.GetThread(ctx, own.IntegrationBotID); err == nil && bot.IsCaptain && bot.WorkspaceID == own.WorkspaceID {
			return s.turnAllowedTarget(ctx, bot, targetID)
		}
		return false
	}
	if !own.IsCaptain || own.BotConfig == nil || s.db == nil {
		return false
	}
	if crewTgt := strings.TrimSpace(own.BotConfig.CrewTargetID); crewTgt != "" && targetID == crewTgt {
		if tgt, err := s.db.GetTarget(ctx, crewTgt); err == nil && (tgt.WorkspaceID == "" || tgt.WorkspaceID == own.WorkspaceID) {
			return true
		}
	}
	if crewMach := strings.TrimSpace(own.BotConfig.CrewMachineID); crewMach != "" {
		if m, err := s.db.GetMachine(ctx, crewMach); err == nil &&
			m.TargetID == targetID &&
			(m.WorkspaceID == "" || m.WorkspaceID == own.WorkspaceID) &&
			m.State != machines.StateDeleted && m.State != machines.StateDeleting {
			return true
		}
	}
	return false
}

// turnThreadCreate applies the turn-token rules of POST /api/threads (other callers pass):
// an agent may only start subtask threads on the target it already runs on (or, for a Bot, its
// owner-configured crew target/machine within the same workspace), in its own permission mode (no
// escalation to bypassPermissions), never as a captain, and in its own crew (captainId defaults
// to its thread, so it can drive them) or its captain's. Writes 403 and returns false on refusal;
// on success it rewrites permissionMode and captainID.
func (s *Server) turnThreadCreate(w http.ResponseWriter, r *http.Request, targetID string, permissionMode, captainID *string, isCaptain *bool) bool {
	p := auth.FromContext(r.Context())
	if p.Kind != auth.PrincipalTurn {
		return true
	}
	own, ok := s.turnOwnThread(w, r, p)
	if !ok {
		return false
	}
	switch {
	case !s.turnAllowedTarget(r.Context(), own, targetID):
		s.auditDenied(r, p, "turn token thread on another target")
		writeError(w, http.StatusForbidden, "forbidden", "turn tokens can only create threads on their own target")
		return false
	case strings.TrimSpace(*permissionMode) != "" && harness.NormalizePermissionMode(*permissionMode) != harness.NormalizePermissionMode(own.PermissionMode):
		s.auditDenied(r, p, "turn token permission mode escalation")
		writeError(w, http.StatusForbidden, "forbidden", "turn tokens can only create threads in their own permission mode ("+harness.NormalizePermissionMode(own.PermissionMode)+")")
		return false
	case *isCaptain:
		s.auditDenied(r, p, "turn token captain thread")
		writeError(w, http.StatusForbidden, "forbidden", "turn tokens cannot create captains")
		return false
	}
	switch c := strings.TrimSpace(*captainID); {
	case own.IntegrationBotID != "" && (c == "" || c == own.IntegrationBotID):
		// An integration thread starts its captain's crew (handleCreateThread records the origin).
		*captainID = own.IntegrationBotID
	case c == "":
		*captainID = own.ID // recorded as its crew, so the agent may drive it
	case c == own.ID || (own.CaptainID != "" && c == own.CaptainID):
		// Its own crew, or (`ton threads create --crew` from a crew thread) its captain's.
	default:
		s.auditDenied(r, p, "turn token crew for another captain")
		writeError(w, http.StatusForbidden, "forbidden", "turn tokens can only create threads in their own crew")
		return false
	}
	*permissionMode = harness.NormalizePermissionMode(own.PermissionMode)
	return true
}

// turnKeepsPermissionMode refuses a turn token's send that would change the thread's permission
// mode (writes 403 and returns false). Other callers pass.
func (s *Server) turnKeepsPermissionMode(w http.ResponseWriter, r *http.Request, threadID, mode string) bool {
	p := auth.FromContext(r.Context())
	if p.Kind != auth.PrincipalTurn || strings.TrimSpace(mode) == "" {
		return true
	}
	th, err := s.db.GetThread(r.Context(), threadID)
	if err != nil {
		handleDBError(w, err, "thread not found")
		return false
	}
	if harness.NormalizePermissionMode(mode) != harness.NormalizePermissionMode(th.PermissionMode) {
		s.auditDenied(r, p, "turn token permission mode change")
		writeError(w, http.StatusForbidden, "forbidden", "turn tokens cannot change a thread's permission mode")
		return false
	}
	return true
}

// turnOwnThread loads the thread of turn token p (writes 403 when it is gone or in another
// workspace).
func (s *Server) turnOwnThread(w http.ResponseWriter, r *http.Request, p auth.Principal) (protocol.Thread, bool) {
	if s.db != nil && p.ThreadID != "" {
		th, err := s.db.GetThread(r.Context(), p.ThreadID)
		if err == nil && (p.WorkspaceID == "" || th.WorkspaceID == p.WorkspaceID) {
			return th, true
		}
	}
	s.auditDenied(r, p, "turn token thread not found")
	writeError(w, http.StatusForbidden, "forbidden", "this turn token's thread no longer exists")
	return protocol.Thread{}, false
}

// writeSendTurnError maps a SendOrSteer / SendOrQueue failure to its HTTP error.
func writeSendTurnError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, db.ErrNotFound):
		writeError(w, http.StatusNotFound, "not_found", "thread not found")
	case errors.Is(err, turn.ErrSenderNotDeviceOwner):
		writeError(w, http.StatusForbidden, errCodePersonalDevice, personalDeviceMessage)
	case errors.Is(err, turn.ErrSideThreadHarnessLocked):
		writeError(w, http.StatusBadRequest, "side_thread_harness_locked", err.Error())
	case errors.Is(err, turn.ErrParentThreadUnavailable):
		writeError(w, http.StatusConflict, "parent_thread_unavailable", err.Error())
	case errors.Is(err, turn.ErrWorkstreamNotMember):
		writeError(w, http.StatusForbidden, protocol.ErrCodeWorkstreamNotMember, err.Error())
	case errors.Is(err, turn.ErrWorkstreamCloudOnly):
		writeError(w, http.StatusBadRequest, protocol.ErrCodeWorkstreamCloudOnly, protocol.WorkstreamCloudOnlyMessage)
	case errors.Is(err, db.ErrQueueFull):
		writeError(w, http.StatusTooManyRequests, "queue_full", err.Error())
	case errors.Is(err, turn.ErrTurnAlreadyActive):
		writeTurnBusy(w, err)
	default:
		writeError(w, http.StatusInternalServerError, "start_turn_failed", err.Error())
	}
}
