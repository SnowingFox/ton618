package api

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/go-chi/chi/v5"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/harness"
	"github.com/SnowingFox/ton618/server/internal/machines"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/target"
	"github.com/SnowingFox/ton618/server/internal/turn"
)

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
		CaptainID:       strings.TrimSpace(q.Get("captainId")),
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
	writeJSON(w, http.StatusOK, threads)
}

func (s *Server) handleCreateThread(w http.ResponseWriter, r *http.Request) {
	var in struct {
		ProjectID          string                    `json:"projectId"`
		TargetID           string                    `json:"targetId"`
		MachineID          string                    `json:"machineId"`       // rejected: every cloud thread gets its own sandbox
		RunOn              string                    `json:"runOn"`           // "cloud" (its own sandbox) | "target"
		MachineSize        string                    `json:"machineSize"`     // sandbox size (default: project environment size, else Large)
		MachineProvider    string                    `json:"machineProvider"` // sandbox provider (default: the server default)
		Visibility         string                    `json:"visibility"`      // "workspace" | "private"
		Cwd                string                    `json:"cwd"`
		Branch             string                    `json:"branch"`
		BaseBranch         string                    `json:"baseBranch"`
		CreateWorktree     bool                      `json:"createWorktree"`
		IssueID            string                    `json:"issueId"`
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
	botLookupID := strings.TrimSpace(in.CaptainID)
	if p := auth.FromContext(ctx); p.Kind == auth.PrincipalTurn {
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
	if machineID != "" {
		writeError(w, http.StatusBadRequest, "validation_error", errMachineIDOnCreate)
		return
	}
	runOnCloud := strings.EqualFold(strings.TrimSpace(in.RunOn), "cloud")
	if owningBot != nil && owningBot.BotConfig != nil {
		cfg := owningBot.BotConfig
		if targetID == "" && !runOnCloud {
			if cfg.CrewOnCloud() {
				// Crew on cloud: each crew thread gets its own sandbox (a configured crew machine
				// is no longer shared).
				runOnCloud = true
			} else if ct := strings.TrimSpace(cfg.CrewTargetID); ct != "" {
				targetID = ct
			}
		}
		if harnessID == "" {
			harnessID = cfg.CrewHarness
		}
		if modelKey == "" {
			modelKey = strings.TrimSpace(cfg.CrewModelKey)
		}
		if routeID == "" {
			routeID = strings.TrimSpace(cfg.CrewRouteID)
		}
		if in.Effort == "" {
			in.Effort = cfg.CrewEffort
		}
	}

	// Every cloud thread runs on its own sandbox (Capy: "Every cloud thread runs on its own
	// Linux VM"). The thread row is created first; its sandbox is created bound to it below.
	if runOnCloud && targetID != "" {
		writeError(w, http.StatusBadRequest, "validation_error", `targetId cannot be combined with runOn: "cloud"`)
		return
	}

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

	if strings.TrimSpace(in.ProjectID) != "" {
		if proj, err := s.db.GetProject(ctx, in.ProjectID); err == nil && proj.WorkspaceID == wsID {
			if targetID == "" && !runOnCloud {
				targetID = proj.TargetID
			}
			// proj.Cwd is a path on the project's own target; on another target it doesn't
			// exist (docker exec then fails with exit 127), so the target default applies.
			if targetID != proj.TargetID && cwd == strings.TrimSpace(proj.Cwd) {
				cwd = ""
			}
			if cwd == "" && targetID == proj.TargetID {
				cwd = proj.Cwd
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
	if !runOnCloud {
		if targetID == "" {
			targetID = db.DefaultLocalTargetID
		}
		if tgt, err := s.db.GetTarget(ctx, targetID); err == nil {
			if tgt.WorkspaceID != "" && tgt.WorkspaceID != wsID {
				writeError(w, http.StatusNotFound, "not_found", "target not found")
				return
			}
			if tgt.MachineID != "" {
				// A sandbox is never shared. An agent asking for a crew thread on its own sandbox
				// (or its bot's crew machine) gets a new sandbox for it instead.
				if !s.sandboxCrewTarget(r, owningBot, tgt.ID) {
					writeError(w, http.StatusBadRequest, "validation_error", errMachineIDOnCreate)
					return
				}
				runOnCloud, targetID = true, ""
				if cwd == strings.TrimSpace(tgt.DefaultCwd) {
					cwd = ""
				}
			}
		}
	}
	if runOnCloud && s.machines == nil {
		writeError(w, http.StatusServiceUnavailable, "machines_disabled", "cloud machines are not enabled on this server")
		return
	}
	if !s.turnThreadCreate(w, r, targetID, runOnCloud, &in.PermissionMode, &in.CaptainID, &in.IsCaptain) {
		return
	}
	if harnessID == "" {
		harnessID = protocol.HarnessID(s.cfg.DefaultHarness)
	}
	if in.Effort == "" {
		in.Effort = protocol.EffortHigh
	}

	var worktreePath string
	if in.CreateWorktree && !runOnCloud {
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

	// A cloud thread is created on the default local target and moved onto its sandbox right
	// after (the sandbox is bound to the thread id, which exists only once the row does).
	rowTarget := targetID
	if runOnCloud {
		rowTarget = db.DefaultLocalTargetID
	}
	created, err := s.db.CreateThread(ctx, protocol.Thread{
		WorkspaceID:        wsID,
		ProjectID:          strings.TrimSpace(in.ProjectID),
		TargetID:           rowTarget,
		CreatedByUserID:    callerUserID,
		Visibility:         visibility,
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
	})
	if err != nil {
		handleDBError(w, err, "create thread failed")
		return
	}
	if runOnCloud {
		sandbox, err := s.createThreadSandbox(ctx, created, in.MachineSize, in.MachineProvider, callerUserID)
		if err != nil {
			// No half-made cloud thread: drop the row and report why the sandbox failed.
			_ = s.db.DeleteThread(context.WithoutCancel(ctx), created.ID)
			writeMachineError(w, err)
			return
		}
		if err := s.db.MoveThreadToSandbox(ctx, created.ID, sandbox.TargetID, sandbox.ID); err != nil {
			_ = s.db.DeleteThread(context.WithoutCancel(ctx), created.ID)
			s.machines.DeleteThreadSandbox(ctx, created.ID)
			handleDBError(w, err, "bind thread to its sandbox failed")
			return
		}
		if refreshed, err := s.db.GetThread(ctx, created.ID); err == nil {
			created = refreshed
		}
	}

	// Link and transition the requested issue before launching any initial turn so the agent sees it immediately.
	// UpdateIssue upserts the assignee's thread link in its transaction and records one
	// assignee_changed event (no separate linked event); the explicit link is only a fallback.
	if linkedIssue != nil {
		issueCtx := s.issueActorContext(r)
		linkedIssue.AssignedThreadID = created.ID
		if linkedIssue.Status == protocol.IssueStatusTodo {
			linkedIssue.Status = protocol.IssueStatusInProgress
		}
		if updatedIss, issErr := s.db.UpdateIssue(issueCtx, *linkedIssue); issErr == nil {
			s.broadcastIssueEvent("issue.updated", updatedIss.ID, &updatedIss)
		} else {
			_, _ = s.db.AddIssueLink(issueCtx, protocol.IssueLink{
				IssueID:  linkedIssue.ID,
				Kind:     protocol.IssueLinkThread,
				ThreadID: created.ID,
			})
		}
	}

	if s.realtimeHub != nil {
		cp := created
		ev := protocol.WorkspaceEvent{
			WorkspaceID: created.WorkspaceID,
			Type:        "thread.created",
			ThreadID:    created.ID,
			Thread:      &cp,
		}
		if created.Visibility == "private" {
			ev.OnlyUserID = created.CreatedByUserID
		}
		s.realtimeHub.BroadcastWorkspaceEvent(ev)
	}

	// If initialMessage (or attachments) was supplied, immediately launch the first turn and return the updated thread.
	if (strings.TrimSpace(in.InitialMessage) != "" || len(in.Attachments) > 0) && s.coordinator != nil {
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

func (s *Server) handleGetThread(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(chi.URLParam(r, "id"))
	if _, ok := s.loadAccessibleThread(w, r, id); !ok {
		return
	}
	detail, err := s.db.GetThreadDetail(r.Context(), id)
	if err != nil {
		handleDBError(w, err, "thread not found")
		return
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
	writeJSON(w, http.StatusOK, detail)
}

func (s *Server) handleUpdateThread(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(chi.URLParam(r, "id"))
	existing, ok := s.loadAccessibleThread(w, r, id)
	if !ok {
		return
	}

	var in struct {
		Title              *string                 `json:"title"`
		Visibility         *string                 `json:"visibility"`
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
		// Switch the thread's execution runtime: local / SSH devbox (targetId), or its own cloud
		// sandbox (runOn "cloud", created on first use and reused). machineId may only name the
		// thread's own sandbox.
		TargetID  *string `json:"targetId"`
		MachineID *string `json:"machineId"`
		RunOn     *string `json:"runOn"`
	}
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}

	var switchedRuntime bool
	var nextMachineID string
	toCloud := in.RunOn != nil && strings.EqualFold(strings.TrimSpace(*in.RunOn), "cloud")
	if in.RunOn != nil && !toCloud && strings.TrimSpace(*in.RunOn) != "" && !strings.EqualFold(strings.TrimSpace(*in.RunOn), "target") {
		writeError(w, http.StatusBadRequest, "validation_error", `runOn must be "cloud" or "target"`)
		return
	}
	if in.TargetID != nil || in.MachineID != nil || toCloud {
		if s.coordinator != nil && s.coordinator.IsTurnActive(id) {
			writeError(w, http.StatusConflict, "thread_running", "wait for the current turn to finish before switching runtime")
			return
		}
		var newTargetID string
		if toCloud || (in.MachineID != nil && strings.TrimSpace(*in.MachineID) != "") {
			if s.machines == nil {
				writeError(w, http.StatusServiceUnavailable, "machines_disabled", "cloud machines are not enabled on this server")
				return
			}
			if in.MachineID != nil && strings.TrimSpace(*in.MachineID) != "" {
				// Only the thread's own sandbox: a machine of another thread is never shared.
				mid := strings.TrimSpace(*in.MachineID)
				md, err := s.machines.Detail(r.Context(), mid, false)
				if err != nil {
					writeMachineError(w, err)
					return
				}
				if ws, _ := s.machineWorkspace(r); md.WorkspaceID != "" && md.WorkspaceID != ws {
					writeError(w, http.StatusNotFound, "not_found", "machine not found")
					return
				}
				if md.ThreadID != existing.ID {
					writeError(w, http.StatusConflict, "machine_in_use",
						`this machine is another thread's sandbox; every cloud thread gets its own (use runOn: "cloud")`)
					return
				}
			}
			sandbox, err := s.createThreadSandbox(r.Context(), existing, "", "", s.callerUserID(r))
			if err != nil {
				writeMachineError(w, err)
				return
			}
			if in.TargetID != nil && strings.TrimSpace(*in.TargetID) != "" && strings.TrimSpace(*in.TargetID) != sandbox.TargetID {
				writeError(w, http.StatusBadRequest, "validation_error", "targetId does not belong to this thread's sandbox")
				return
			}
			newTargetID = sandbox.TargetID
			nextMachineID = sandbox.ID
		} else if in.TargetID != nil && strings.TrimSpace(*in.TargetID) != "" {
			tid := strings.TrimSpace(*in.TargetID)
			tgt, err := s.db.GetTarget(r.Context(), tid)
			if err != nil {
				handleDBError(w, err, "target not found")
				return
			}
			ws, _ := s.machineWorkspace(r)
			if tgt.WorkspaceID != "" && tgt.WorkspaceID != ws {
				writeError(w, http.StatusNotFound, "not_found", "target not found")
				return
			}
			if tgt.MachineID != "" {
				var own machines.Machine
				has := false
				var err error
				if s.machines != nil {
					own, has, err = s.machines.ThreadSandbox(r.Context(), existing.ID)
				}
				if err != nil || !has || own.ID != tgt.MachineID {
					writeError(w, http.StatusConflict, "machine_in_use",
						`this target is another thread's sandbox; every cloud thread gets its own (use runOn: "cloud")`)
					return
				}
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
			if in.Cwd == nil {
				existing.Cwd = ""
				if existing.ProjectID != "" {
					if proj, err := s.db.GetProject(r.Context(), existing.ProjectID); err == nil && proj.TargetID == newTargetID {
						existing.Cwd = proj.Cwd
					}
				}
			}
		}
	}

	if in.Cwd != nil || in.Branch != nil || in.WorktreePath != nil {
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
		v := strings.TrimSpace(*in.Visibility)
		if v == "workspace" || v == "private" {
			// Only the thread creator can toggle privacy.
			if existing.CreatedByUserID == "" || existing.CreatedByUserID == s.callerUserID(r) {
				existing.Visibility = v
			}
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
		existing.RouteID = strings.TrimSpace(*in.RouteID)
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
	if in.IsCaptain != nil {
		existing.IsCaptain = *in.IsCaptain
		if *in.IsCaptain {
			existing.CaptainID = ""
		}
	}
	if in.CaptainID != nil {
		existing.CaptainID = strings.TrimSpace(*in.CaptainID)
	}
	if in.CaptainDescription != nil {
		existing.CaptainDescription = strings.TrimSpace(*in.CaptainDescription)
	}
	if in.CaptainAvatar != nil {
		existing.CaptainAvatar = in.CaptainAvatar
	}
	if in.Archived != nil {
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

	updated, err := s.db.UpdateThread(r.Context(), existing)
	if err != nil {
		handleDBError(w, err, "thread not found")
		return
	}
	if switchedRuntime {
		if err := s.db.SetThreadMachineID(r.Context(), updated.ID, nextMachineID); err != nil {
			handleDBError(w, err, "bind thread to runtime failed")
			return
		}
	}
	if in.Archived != nil && *in.Archived && updated.Archived {
		// Archiving a thread deletes its sandbox; its checkpoint is kept (retention).
		s.deleteThreadSandbox(r.Context(), updated.ID)
	}
	if s.realtimeHub != nil {
		cp := updated
		ev := protocol.WorkspaceEvent{
			WorkspaceID: updated.WorkspaceID,
			Type:        "thread.updated",
			ThreadID:    updated.ID,
			Thread:      &cp,
		}
		if updated.Visibility == "private" {
			ev.OnlyUserID = updated.CreatedByUserID
		}
		s.realtimeHub.BroadcastWorkspaceEvent(ev)
	}
	writeJSON(w, http.StatusOK, updated)
}

func (s *Server) handleDeleteThread(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(chi.URLParam(r, "id"))
	existing, ok := s.loadAccessibleThread(w, r, id)
	if !ok {
		return
	}
	if s.coordinator != nil && s.coordinator.IsTurnActive(id) {
		_ = s.coordinator.CancelTurn(r.Context(), id)
	}
	if err := s.db.DeleteThread(r.Context(), id); err != nil {
		handleDBError(w, err, "thread not found")
		return
	}
	// Deleting a thread deletes its sandbox; its checkpoint is kept until retention expires it.
	s.deleteThreadSandbox(r.Context(), id)
	if s.realtimeHub != nil {
		ev := protocol.WorkspaceEvent{
			WorkspaceID: existing.WorkspaceID,
			Type:        "thread.deleted",
			ThreadID:    id,
		}
		if existing.Visibility == "private" {
			ev.OnlyUserID = existing.CreatedByUserID
		}
		s.realtimeHub.BroadcastWorkspaceEvent(ev)
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleSendTurn(w http.ResponseWriter, r *http.Request) {
	threadID := strings.TrimSpace(chi.URLParam(r, "id"))
	if _, ok := s.loadAccessibleThread(w, r, threadID); !ok {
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
	}
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	if strings.TrimSpace(in.Message) == "" && len(in.Attachments) == 0 {
		writeError(w, http.StatusBadRequest, "validation_error", "message or attachments is required")
		return
	}
	if err := harness.ValidateAttachments(in.Attachments); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_attachment", err.Error())
		return
	}
	if !s.turnKeepsPermissionMode(w, r, threadID, in.PermissionMode) {
		return
	}

	_, callerUserID := s.machineWorkspace(r)
	res, err := s.coordinator.SendOrSteer(r.Context(), threadID, turn.StartTurnInput{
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
	})
	if err != nil {
		switch {
		case errors.Is(err, db.ErrNotFound):
			writeError(w, http.StatusNotFound, "not_found", "thread not found")
		case errors.Is(err, turn.ErrTurnAlreadyActive):
			writeError(w, http.StatusConflict, "turn_already_active", err.Error())
		default:
			writeError(w, http.StatusInternalServerError, "start_turn_failed", err.Error())
		}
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
	writeJSON(w, http.StatusCreated, res.Turn)
}

func (s *Server) handleEditTurn(w http.ResponseWriter, r *http.Request) {
	threadID := strings.TrimSpace(chi.URLParam(r, "id"))
	if _, ok := s.loadAccessibleThread(w, r, threadID); !ok {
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

	_, callerUserID := s.machineWorkspace(r)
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
	})
	if err != nil {
		switch {
		case errors.Is(err, db.ErrNotFound), errors.Is(err, turn.ErrTurnNotFound):
			writeError(w, http.StatusNotFound, "not_found", err.Error())
		case errors.Is(err, turn.ErrTurnAlreadyActive):
			writeError(w, http.StatusConflict, "turn_already_active", err.Error())
		default:
			writeError(w, http.StatusInternalServerError, "edit_turn_failed", err.Error())
		}
		return
	}
	writeJSON(w, http.StatusCreated, rec)
}

func (s *Server) handleCancelTurn(w http.ResponseWriter, r *http.Request) {
	threadID := strings.TrimSpace(chi.URLParam(r, "id"))
	if _, ok := s.loadAccessibleThread(w, r, threadID); !ok {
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
	if _, ok := s.loadAccessibleThread(w, r, threadID); !ok {
		return
	}
	var in struct {
		Text        string                    `json:"text"`
		Attachments []protocol.TurnAttachment `json:"attachments"`
	}
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	if strings.TrimSpace(in.Text) == "" && len(in.Attachments) == 0 {
		writeError(w, http.StatusBadRequest, "validation_error", "text or attachments is required")
		return
	}
	if err := harness.ValidateAttachments(in.Attachments); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_attachment", err.Error())
		return
	}
	receipt, err := s.coordinator.SteerTurnWithAttachments(r.Context(), threadID, in.Text, in.Attachments)
	if err != nil {
		if errors.Is(err, turn.ErrNoActiveTurn) {
			writeError(w, http.StatusConflict, "no_active_turn", err.Error())
			return
		}
		writeError(w, http.StatusInternalServerError, "steer_failed", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, receipt)
}

func (s *Server) handleCancelSteer(w http.ResponseWriter, r *http.Request) {
	threadID := strings.TrimSpace(chi.URLParam(r, "id"))
	if _, ok := s.loadAccessibleThread(w, r, threadID); !ok {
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
	if _, ok := s.loadAccessibleThread(w, r, threadID); !ok {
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
	res, err := s.coordinator.RewindTurn(r.Context(), threadID, turnID, in.RestoreFiles)
	if err != nil {
		switch {
		case errors.Is(err, db.ErrNotFound), errors.Is(err, turn.ErrTurnNotFound):
			writeError(w, http.StatusNotFound, "not_found", err.Error())
		case errors.Is(err, turn.ErrTurnAlreadyActive):
			writeError(w, http.StatusConflict, "turn_already_active", err.Error())
		default:
			writeError(w, http.StatusInternalServerError, "rewind_failed", err.Error())
		}
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleAskBtw(w http.ResponseWriter, r *http.Request) {
	threadID := strings.TrimSpace(chi.URLParam(r, "id"))
	if _, ok := s.loadAccessibleThread(w, r, threadID); !ok {
		return
	}
	var in struct {
		Question string `json:"question"`
	}
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	if strings.TrimSpace(in.Question) == "" {
		writeError(w, http.StatusBadRequest, "validation_error", "question is required")
		return
	}
	ans, err := s.coordinator.AskBtw(r.Context(), threadID, in.Question)
	if err != nil {
		switch {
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
	if _, ok := s.loadAccessibleThread(w, r, threadID); !ok {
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
	if _, ok := s.loadAccessibleThread(w, r, threadID); !ok {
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
	if _, ok := s.loadAccessibleThread(w, r, threadID); !ok {
		return
	}
	if err := s.coordinator.CompactThread(r.Context(), threadID); err != nil {
		switch {
		case errors.Is(err, db.ErrNotFound):
			writeError(w, http.StatusNotFound, "not_found", "thread not found")
		case errors.Is(err, turn.ErrTurnAlreadyActive):
			writeError(w, http.StatusConflict, "turn_already_active", err.Error())
		default:
			writeError(w, http.StatusInternalServerError, "compact_failed", err.Error())
		}
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleDecidePlan(w http.ResponseWriter, r *http.Request) {
	threadID := strings.TrimSpace(chi.URLParam(r, "id"))
	if _, ok := s.loadAccessibleThread(w, r, threadID); !ok {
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
	isApprove := in.Decision == protocol.PlanDecisionApprove || in.Decision == protocol.PlanDecisionEditAndApprove
	if pm := strings.TrimSpace(in.PermissionMode); pm != "" {
		if thr, err := s.db.GetThread(r.Context(), threadID); err == nil {
			thr.PermissionMode = harness.NormalizePermissionMode(pm)
			if isApprove {
				thr.PlanMode = false
			}
			_, _ = s.db.UpdateThread(r.Context(), thr)
		}
	} else if isApprove {
		if thr, err := s.db.GetThread(r.Context(), threadID); err == nil {
			isCloud := false
			if thr.TargetID != "" {
				if tgt, terr := s.db.GetTarget(r.Context(), thr.TargetID); terr == nil {
					isCloud = tgt.MachineID != "" || tgt.Kind == protocol.TargetKindDocker
				}
			}
			changed := false
			if thr.PlanMode {
				thr.PlanMode = false
				changed = true
			}
			if thr.PermissionMode == "" || thr.PermissionMode == "plan" || isCloud {
				thr.PermissionMode = "bypassPermissions"
				changed = true
			}
			if changed {
				_, _ = s.db.UpdateThread(r.Context(), thr)
			}
		}
	}
	if err := s.coordinator.DecidePlan(r.Context(), threadID, planID, in.Decision, in.Markdown, in.Feedback); err != nil {
		switch {
		case errors.Is(err, db.ErrNotFound), errors.Is(err, turn.ErrPlanNotFound):
			writeError(w, http.StatusNotFound, "not_found", err.Error())
		case errors.Is(err, turn.ErrInvalidPlanDecision):
			writeError(w, http.StatusBadRequest, "invalid_decision", err.Error())
		case errors.Is(err, turn.ErrTurnAlreadyActive):
			writeError(w, http.StatusConflict, "turn_already_active", err.Error())
		default:
			writeError(w, http.StatusInternalServerError, "plan_decide_failed", err.Error())
		}
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleDecideApproval(w http.ResponseWriter, r *http.Request) {
	threadID := strings.TrimSpace(chi.URLParam(r, "id"))
	if _, ok := s.loadAccessibleThread(w, r, threadID); !ok {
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
	if _, ok := s.loadAccessibleThread(w, r, threadID); !ok {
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
	if _, ok := s.loadAccessibleThread(w, r, threadID); !ok {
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
		case errors.Is(err, turn.ErrTurnAlreadyActive):
			writeError(w, http.StatusConflict, "turn_already_active", err.Error())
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
	if _, ok := s.loadAccessibleThread(w, r, threadID); !ok {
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

// turnAllowedTarget reports whether a turn token's thread may spawn a crew thread on targetID:
// always on its own target, and for a Bot (captain) also on its owner-configured BotConfig
// crew target or legacy crew machine (verified within the same workspace). When targetID is a
// cloud sandbox, the crew thread gets a sandbox of its own instead (handleCreateThread).
func (s *Server) turnAllowedTarget(ctx context.Context, own protocol.Thread, targetID string) bool {
	if targetID == own.TargetID {
		return true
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

// sandboxCrewTarget reports whether a new thread asked for on a cloud sandbox's target is a
// crew thread that may get a sandbox of its own instead: the target is its bot's own sandbox or
// crew target, or (turn tokens) the caller's own sandbox.
func (s *Server) sandboxCrewTarget(r *http.Request, owningBot *protocol.Thread, targetID string) bool {
	if owningBot != nil && (owningBot.TargetID == targetID ||
		(owningBot.BotConfig != nil && strings.TrimSpace(owningBot.BotConfig.CrewTargetID) == targetID)) {
		return true
	}
	p := auth.FromContext(r.Context())
	if p.Kind != auth.PrincipalTurn || s.db == nil || p.ThreadID == "" {
		return false
	}
	own, err := s.db.GetThread(r.Context(), p.ThreadID)
	if err != nil || (p.WorkspaceID != "" && own.WorkspaceID != p.WorkspaceID) {
		return false
	}
	return s.turnAllowedTarget(r.Context(), own, targetID)
}

// turnMayUseCloud reports whether a turn token's thread may start crew threads on new cloud
// sandboxes: it runs on a cloud sandbox itself, or it is a bot whose crew runs on cloud.
func (s *Server) turnMayUseCloud(ctx context.Context, own protocol.Thread) bool {
	if own.IsCaptain && own.BotConfig.CrewOnCloud() {
		return true
	}
	if s.db == nil || own.TargetID == "" {
		return false
	}
	m, err := s.db.GetMachineByTarget(ctx, own.TargetID)
	return err == nil && m.TargetID == own.TargetID && (m.WorkspaceID == "" || m.WorkspaceID == own.WorkspaceID) &&
		m.State != machines.StateDeleted && m.State != machines.StateDeleting
}

// turnThreadCreate applies the turn-token rules of POST /api/threads (other callers pass):
// an agent may only start subtask threads on the target it already runs on (or, for a Bot, its
// owner-configured crew target/machine within the same workspace), in its own permission mode (no
// escalation to bypassPermissions), never as a captain, and in its own crew (captainId defaults
// to its thread, so it can drive them) or its captain's. Writes 403 and returns false on refusal;
// on success it rewrites permissionMode and captainID.
func (s *Server) turnThreadCreate(w http.ResponseWriter, r *http.Request, targetID string, runOnCloud bool, permissionMode, captainID *string, isCaptain *bool) bool {
	p := auth.FromContext(r.Context())
	if p.Kind != auth.PrincipalTurn {
		return true
	}
	own, ok := s.turnOwnThread(w, r, p)
	if !ok {
		return false
	}
	switch {
	case runOnCloud && !s.turnMayUseCloud(r.Context(), own):
		s.auditDenied(r, p, "turn token cloud thread off cloud")
		writeError(w, http.StatusForbidden, "forbidden", "turn tokens can only create cloud threads from a cloud thread (or a bot with crew on cloud)")
		return false
	case !runOnCloud && !s.turnAllowedTarget(r.Context(), own, targetID):
		s.auditDenied(r, p, "turn token thread on another target")
		writeError(w, http.StatusForbidden, "forbidden", "turn tokens can only create threads on their own target")
		return false
	case strings.TrimSpace(*permissionMode) != "" && harness.NormalizePermissionMode(*permissionMode) != own.PermissionMode:
		s.auditDenied(r, p, "turn token permission mode escalation")
		writeError(w, http.StatusForbidden, "forbidden", "turn tokens can only create threads in their own permission mode ("+own.PermissionMode+")")
		return false
	case *isCaptain:
		s.auditDenied(r, p, "turn token captain thread")
		writeError(w, http.StatusForbidden, "forbidden", "turn tokens cannot create captains")
		return false
	}
	switch c := strings.TrimSpace(*captainID); {
	case c == "":
		*captainID = own.ID // recorded as its crew, so the agent may drive it
	case c == own.ID || (own.CaptainID != "" && c == own.CaptainID):
		// Its own crew, or (`ton threads create --crew` from a crew thread) its captain's.
	default:
		s.auditDenied(r, p, "turn token crew for another captain")
		writeError(w, http.StatusForbidden, "forbidden", "turn tokens can only create threads in their own crew")
		return false
	}
	*permissionMode = own.PermissionMode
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
	if harness.NormalizePermissionMode(mode) != th.PermissionMode {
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
