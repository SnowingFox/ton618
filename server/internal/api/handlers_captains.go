package api

import (
	"context"
	"log"
	"net/http"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/drive"
	"github.com/SnowingFox/ton618/server/internal/errkind"
	"github.com/SnowingFox/ton618/server/internal/harness"
	"github.com/SnowingFox/ton618/server/internal/hiddentoken"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/provider"
	"github.com/SnowingFox/ton618/server/internal/turn"
)

const staleTaskGraceWindow = 10 * time.Minute

// threadNeedsAttention reports whether a thread is actively waiting on a person.
// Errored threads are not counted so old failures do not stay marked "Needs you"
// or "Crew needs you" indefinitely (TON-591).
func threadNeedsAttention(st protocol.ThreadStatus) bool {
	return threadIsWaiting(st)
}

func threadIsWaiting(st protocol.ThreadStatus) bool {
	switch st {
	case protocol.ThreadStatusAwaitingApproval,
		protocol.ThreadStatusAwaitingQuestion,
		protocol.ThreadStatusAwaitingPlan:
		return true
	default:
		return false
	}
}

func truncatePreview(s string, maxLen int) string {
	cleaned := strings.Join(strings.Fields(strings.TrimSpace(s)), " ")
	runes := []rune(cleaned)
	if len(runes) <= maxLen {
		return cleaned
	}
	return strings.TrimSpace(string(runes[:maxLen])) + "..."
}

// BuildFleetSummary is the coordinator's fleet snapshot for a captain or integration turn
// (turn.FleetSnapshotProvider), built for the person the turn acts for (TON-134).
func (s *Server) BuildFleetSummary(ctx context.Context, workspaceID, viewerUserID string) (*protocol.FleetSummary, error) {
	return s.BuildFleetSummaryForViewer(ctx, workspaceID, viewerUserID)
}

// BuildFleetSummaryForViewer computes a live FleetSummary for viewerUserID: other users'
// private threads are left out, and with an empty viewer every private thread is.
func (s *Server) BuildFleetSummaryForViewer(ctx context.Context, workspaceID, viewerUserID string) (*protocol.FleetSummary, error) {
	if s.db == nil {
		return &protocol.FleetSummary{
			ActiveTasks: []protocol.BackgroundTask{},
			Threads:     []protocol.FleetThreadStatus{},
			Captains:    []protocol.CaptainCard{},
		}, nil
	}
	if workspaceID == "" {
		workspaceID = s.workspaceID
	}

	allThreads, err := s.db.ListThreads(ctx, db.ThreadFilter{
		WorkspaceID:     workspaceID,
		ViewerUserID:    viewerUserID,
		IncludeArchived: false,
		Limit:           500,
	})
	if err != nil {
		return nil, err
	}

	if s.coordinator != nil {
		for i := range allThreads {
			if allThreads[i].Status == protocol.ThreadStatusIdle && s.coordinator.IsTurnActive(allThreads[i].ID) {
				allThreads[i].Status = protocol.ThreadStatusRunning
			}
		}
	}

	s.hidePersonalRoutes(ctx, viewerUserID, allThreads, nil, nil)
	targets, _ := s.db.ListTargets(ctx, workspaceID)
	targetNames := make(map[string]string, len(targets))
	for _, tgt := range s.visibleTargets(ctx, auth.Principal{WorkspaceID: workspaceID, UserID: viewerUserID}, targets) {
		targetNames[tgt.ID] = tgt.Name
	}

	taskRows, err := s.db.ListActiveTaskBlocksForViewer(ctx, workspaceID, viewerUserID)
	activeTasks := make([]protocol.BackgroundTask, 0, len(taskRows))
	if err == nil {
		threadByID := make(map[string]protocol.Thread, len(allThreads))
		for _, t := range allThreads {
			threadByID[t.ID] = t
		}
		now := time.Now().UTC()
		nowStr := now.Format(time.RFC3339Nano)
		for _, row := range taskRows {
			task := row.Block.Task
			if task == nil {
				continue
			}
			liveTurn := s.coordinator != nil && s.coordinator.IsTurnActive(task.ThreadID)
			if liveTurn {
				activeTasks = append(activeTasks, *task)
				continue
			}
			// No live turn on this thread in this server process.
			// Check whether a warm session is still alive for this thread (e.g. a background shell outliving a turn).
			thr := threadByID[task.ThreadID]
			warmAlive := false
			if s.warmPool != nil && thr.HarnessSessionID != "" {
				warmAlive = s.warmPool.HasAlive(harness.WarmSessionKey{
					Harness:   thr.Harness,
					SessionID: thr.HarnessSessionID,
					TargetID:  thr.TargetID,
				})
			}
			// Subagents can never outlive their turn; shells/monitors only survive if their warm process is alive
			// AND they have been updated within staleTaskGraceWindow (10 min).
			if task.Kind != protocol.BackgroundTaskSubagent && warmAlive && now.Sub(row.UpdatedAt) < staleTaskGraceWindow {
				activeTasks = append(activeTasks, *task)
				continue
			}
			// Safety reconcile: finalize stale task to stopped and emit task_completed so open UIs update.
			if s.coordinator != nil {
				blk := row.Block
				blk.Task.Status = protocol.BackgroundTaskStopped
				blk.Task.LiveActivity = ""
				blk.Task.CompletedAt = nowStr
				blk.Status = string(protocol.BackgroundTaskStopped)
				blk.CompletedAt = nowStr
				blk.UpdatedAt = nowStr
				_, _ = s.db.UpsertBlock(ctx, blk)
				ev := protocol.StreamEvent{
					Type:        "task_completed",
					TurnID:      blk.TurnID,
					BlockID:     blk.ID,
					TaskID:      blk.Task.ID,
					CallID:      blk.Task.CallID,
					Status:      string(protocol.BackgroundTaskStopped),
					CompletedAt: nowStr,
				}
				if rec, appErr := s.db.AppendEvent(ctx, blk.ThreadID, blk.TurnID, ev.Type, ev); appErr == nil && s.realtimeHub != nil {
					s.realtimeHub.BroadcastThreadEvent(rec)
				}
			}
		}
	}
	tasksPerThread := make(map[string]int, len(activeTasks))
	for _, task := range activeTasks {
		tasksPerThread[task.ThreadID]++
	}

	// Safety reconcile any thread stuck in `running` without a live turn in this coordinator.
	// While older generations still drain live turns (hot reload), their turns may be mid-handoff:
	// never cancel them as stale.
	if s.coordinator != nil && !s.coordinator.HasDrainingTurns() {
		for i := range allThreads {
			if allThreads[i].Status == protocol.ThreadStatusRunning && !s.coordinator.IsTurnActive(allThreads[i].ID) {
				if err := s.coordinator.ReconcileStaleRunningThread(ctx, allThreads[i].ID); err == nil {
					allThreads[i].Status = protocol.ThreadStatusIdle
				}
			}
		}
	}

	previews, _ := s.db.ListLatestThreadPreviews(ctx, workspaceID)
	owners := s.workspaceOwnerProfiles(ctx, workspaceID)

	// Aggregate crew telemetry per captainID.
	type crewStats struct {
		total    int
		open     int
		needsYou bool
	}
	crewByCaptain := make(map[string]*crewStats)
	for _, t := range allThreads {
		if t.CaptainID == "" {
			continue
		}
		st := crewByCaptain[t.CaptainID]
		if st == nil {
			st = &crewStats{}
			crewByCaptain[t.CaptainID] = st
		}
		st.total++
		if t.Status != protocol.ThreadStatusIdle && t.Status != protocol.ThreadStatusArchived {
			st.open++
		}
		if threadNeedsAttention(t.Status) {
			st.needsYou = true
		}
	}

	summary := &protocol.FleetSummary{
		TotalThreads: len(allThreads),
		ActiveTasks:  activeTasks,
		Threads:      make([]protocol.FleetThreadStatus, 0, len(allThreads)),
		Captains:     make([]protocol.CaptainCard, 0),
	}

	for _, t := range allThreads {
		needsAtt := threadNeedsAttention(t.Status)
		switch {
		case t.Status == protocol.ThreadStatusRunning:
			summary.WorkingCount++
		case threadIsWaiting(t.Status):
			summary.WaitingCount++
		case t.Status == protocol.ThreadStatusIdle:
			summary.IdleCount++
		}
		if needsAtt {
			summary.NeedsAttentionCount++
		}

		preview := truncatePreview(previews[t.ID], 140)
		liveActive := s.coordinator != nil && s.coordinator.IsTurnActive(t.ID)
		summary.Threads = append(summary.Threads, protocol.FleetThreadStatus{
			ThreadID:         t.ID,
			Code:             t.Code,
			Title:            t.Title,
			Status:           t.Status,
			Harness:          t.Harness,
			ModelKey:         t.ModelKey,
			TargetName:       targetNames[t.TargetID],
			TargetID:         t.TargetID,
			ProjectID:        t.ProjectID,
			Cwd:              t.Cwd,
			WorktreePath:     t.WorktreePath,
			Branch:           t.Branch,
			CaptainID:        t.CaptainID,
			ActiveTasksCount: tasksPerThread[t.ID],
			NeedsAttention:   needsAtt,
			LiveActive:       liveActive,
			LastPreview:      preview,
			LastActivityAt:   t.LastActivityAt,
			TotalCostUSD:     t.TotalCostUSD,
		})

		if t.IsCaptain && !protocol.IsConnectorAgent(t) {
			cs := crewByCaptain[t.ID]
			cardPreview := preview
			if cardPreview == "" {
				cardPreview = truncatePreview(t.CaptainDescription, 140)
			}
			tName := strings.TrimSpace(targetNames[t.TargetID])
			if tName == "" && (isCloudTargetID(t.TargetID) || t.RunOn == "cloud") {
				tName = "Cloud"
			}
			card := protocol.CaptainCard{
				Thread:     t,
				TargetName: tName,
				NeedsYou:   needsAtt,
				Preview:    cardPreview,
			}
			if cs != nil {
				card.CrewCount = cs.total
				card.OpenCrewCount = cs.open
				if cs.needsYou {
					card.NeedsYou = true
				}
			}
			applyCaptainOwnerProfile(&card, owners)
			summary.Captains = append(summary.Captains, card)
		}
	}

	return summary, nil
}

func (s *Server) buildCaptainCard(ctx context.Context, captain protocol.Thread, viewerUserID string) protocol.CaptainCard {
	if protocol.IsConnectorAgent(captain) {
		if cards, err := s.listConnectorAgentCards(ctx, captain.WorkspaceID, viewerUserID); err == nil {
			for _, c := range cards {
				if c.ID == captain.ID {
					return c
				}
			}
		}
	} else if summary, err := s.BuildFleetSummaryForViewer(ctx, captain.WorkspaceID, viewerUserID); err == nil && summary != nil {
		for _, c := range summary.Captains {
			if c.ID == captain.ID {
				return c
			}
		}
	}
	tName := ""
	if isCloudTargetID(captain.TargetID) || captain.RunOn == "cloud" {
		tName = "Cloud"
	} else if s.db != nil && strings.TrimSpace(captain.TargetID) != "" {
		if tgt, err := s.db.GetTarget(ctx, captain.TargetID); err == nil {
			tName = strings.TrimSpace(tgt.Name)
		}
	}
	card := protocol.CaptainCard{
		Thread:     s.db.PersonalRouteOwners(ctx, captain.AppendRouteIDs(nil)).ThreadFor(viewerUserID, captain),
		TargetName: tName,
		NeedsYou:   threadNeedsAttention(captain.Status),
		Preview:    truncatePreview(captain.CaptainDescription, 140),
	}
	applyCaptainOwnerProfile(&card, s.workspaceOwnerProfiles(ctx, captain.WorkspaceID))
	return card
}

func (s *Server) handleCreateCaptain(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Title              string                    `json:"title"`
		Name               string                    `json:"name"`
		CaptainDescription string                    `json:"captainDescription"`
		Description        string                    `json:"description"`
		CaptainAvatar      *protocol.CaptainAvatar   `json:"captainAvatar"`
		Avatar             *protocol.CaptainAvatar   `json:"avatar"`
		CaptainKind        string                    `json:"captainKind"`
		Visibility         string                    `json:"visibility"`
		RunOn              string                    `json:"runOn"`
		ProjectID          string                    `json:"projectId"`
		TargetID           string                    `json:"targetId"`
		MachineID          string                    `json:"machineId"`
		Cwd                string                    `json:"cwd"`
		Branch             string                    `json:"branch"`
		Harness            protocol.HarnessID        `json:"harness"`
		ModelKey           string                    `json:"modelKey"`
		RouteID            string                    `json:"routeId"`
		Effort             protocol.EffortLevel      `json:"effort"`
		FastMode           bool                      `json:"fastMode"`
		PermissionMode     string                    `json:"permissionMode"`
		Pinned             bool                      `json:"pinned"`
		InitialMessage     string                    `json:"initialMessage"`
		Attachments        []protocol.TurnAttachment `json:"attachments"`
		Soul               string                    `json:"soul"`
		BotConfig          *protocol.BotConfig       `json:"botConfig"`
		CrewRules          string                    `json:"crewRules"`
		Notes              string                    `json:"notes"`
	}
	if err := decodeText(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}

	ctx := r.Context()
	title := hiddentoken.Hide(strings.TrimSpace(in.Title))
	if title == "" {
		title = hiddentoken.Hide(strings.TrimSpace(in.Name))
	}
	if title == "" {
		title = "New Bot"
	}
	desc := strings.TrimSpace(in.CaptainDescription)
	if desc == "" {
		desc = strings.TrimSpace(in.Description)
	}
	avatar := in.CaptainAvatar
	if avatar == nil {
		avatar = in.Avatar
	}

	captainKind, err := parseCreateCaptainKind(in.CaptainKind)
	if err != nil {
		writeError(w, http.StatusBadRequest, "validation_error", err.Error())
		return
	}
	wsID := s.callerWorkspaceID(r)
	if !s.projectAccessibleBy(r, in.ProjectID) {
		writeError(w, http.StatusNotFound, "not_found", "project not found")
		return
	}
	if !s.botConfigTargetsUsable(w, r, in.BotConfig) {
		return
	}
	visibility, ok := s.resolveCreateCaptainVisibility(ctx, w, r, wsID, in.Visibility, in.ProjectID)
	if !ok {
		return
	}
	targetID, machineID, resolvedRunOn, ok := s.resolveCreateCaptainRuntime(
		ctx, w, r, wsID, captainKind, in.RunOn, in.TargetID, in.MachineID, in.ProjectID,
	)
	if !ok {
		return
	}
	cwd := strings.TrimSpace(in.Cwd)
	branch := strings.TrimSpace(in.Branch)
	harnessID := in.Harness
	modelKey := strings.TrimSpace(in.ModelKey)
	routeID := strings.TrimSpace(in.RouteID)

	if strings.TrimSpace(in.ProjectID) != "" {
		if proj, err := s.db.GetProject(ctx, in.ProjectID); err == nil {
			cwd = s.storedProjectFolder(ctx, protocol.Thread{ProjectID: proj.ID, TargetID: targetID, Cwd: cwd, IsCaptain: true})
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
	if s.refusePlace(ctx, w, in.ProjectID, targetID) || s.refuseCrewPlace(ctx, w, in.ProjectID, in.BotConfig) {
		return
	}
	if harnessID == "" {
		harnessID = protocol.HarnessID(s.cfg.DefaultHarness)
		if harnessID == "" {
			harnessID = protocol.HarnessClaudeCode
		}
	}
	if in.Effort == "" {
		in.Effort = protocol.EffortHigh
	}
	if !s.allowCaptainRoutes(w, r, routeID, in.BotConfig) || !s.refuseOfficialOff(w, in.RouteID, in.ModelKey) {
		return
	}
	modelKey, routeID = s.dropOfficialDefault(modelKey, routeID) // TON-200: inherited from a project
	if !s.refuseIncompatibleModel(w, r, harnessID, routeID, modelKey) {
		return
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

	permMode := harness.NormalizePermissionMode(in.PermissionMode)

	// A bot's home (SOUL.md, CREW.md, MEMORY.md, NOTES.md, memory/, reports/, renders/) lives on its
	// target; new bots run there unless a cwd was asked for. Best effort: when the target is
	// unreachable the first turn creates it.
	botID := uuid.NewString()
	var botHome string
	if isCloudTargetID(targetID) {
		if branch == "" && strings.TrimSpace(in.ProjectID) != "" {
			branch = s.cloudThreadBranch(ctx, strings.TrimSpace(in.ProjectID), "", title)
		}
	} else {
		var homeErr error
		botHome, homeErr = s.prepareNewBotHome(ctx, botID, title, desc, in.Soul, in.CrewRules, in.Notes, targetID)
		if homeErr != nil {
			log.Printf("bots: home for new bot %s not created yet (first turn retries): %s", botID, errkind.Of(homeErr))
		} else if strings.TrimSpace(in.Cwd) == "" {
			cwd = botHome
		}
	}

	uid := s.callerUserID(r)
	created, err := s.db.CreateThread(ctx, protocol.Thread{
		ID:                 botID,
		WorkspaceID:        wsID,
		ProjectID:          strings.TrimSpace(in.ProjectID),
		TargetID:           targetID,
		RunOn:              resolvedRunOn,
		CreatedByUserID:    uid,
		Visibility:         visibility,
		Cwd:                cwd,
		Branch:             branch,
		Title:              title,
		Harness:            harnessID,
		ModelKey:           modelKey,
		RouteID:            routeID,
		Effort:             in.Effort,
		FastMode:           in.FastMode,
		PermissionMode:     permMode,
		Status:             protocol.ThreadStatusIdle,
		Pinned:             in.Pinned,
		IsCaptain:          true,
		CaptainKind:        captainKind,
		CaptainDescription: desc,
		CaptainAvatar:      avatar,
		BotHome:            botHome,
		BotConfig:          in.BotConfig,
	})
	if err != nil {
		handleDBError(w, err, "create captain failed")
		return
	}
	if machineID != "" {
		if err := s.db.SetThreadMachineID(ctx, created.ID, machineID); err != nil {
			handleDBError(w, err, "bind bot to machine failed")
			return
		}
	}

	if s.realtimeHub != nil {
		cp := created
		s.realtimeHub.BroadcastWorkspaceEvent(protocol.WorkspaceEvent{
			Type:     "thread.created",
			ThreadID: created.ID,
			Thread:   &cp,
		})
	}

	var first *protocol.FirstMessage
	if (strings.TrimSpace(in.InitialMessage) != "" || len(in.Attachments) > 0) && s.coordinator != nil {
		var ok bool
		created, first, ok = s.sendFirstMessage(w, r, created, nil, nil, in.Attachments, func(bound []protocol.TurnAttachment) turn.StartTurnInput {
			return turn.StartTurnInput{Message: in.InitialMessage, Attachments: s.saveOwnerAttachmentsToDrive(ctx, r, created, bound), UserID: uid}.CausedAs(s.cause(r))
		})
		if !ok {
			return
		}
	}

	writeJSON(w, http.StatusCreated, struct {
		protocol.CaptainCard
		FirstMessage *protocol.FirstMessage `json:"firstMessage,omitempty"`
	}{s.buildCaptainCard(ctx, created, s.callerUserID(r)), first})
}

func (s *Server) handleUpdateCaptain(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	existing, ok := s.loadAccessibleBot(w, r, chi.URLParam(r, "id"))
	if !ok {
		return
	}

	var in struct {
		Title              *string                 `json:"title"`
		Name               *string                 `json:"name"`
		CaptainDescription *string                 `json:"captainDescription"`
		Description        *string                 `json:"description"`
		CaptainAvatar      *protocol.CaptainAvatar `json:"captainAvatar"`
		Avatar             *protocol.CaptainAvatar `json:"avatar"`
		TargetID           *string                 `json:"targetId"`
		MachineID          *string                 `json:"machineId"`
		RunOn              *string                 `json:"runOn"`
		ProjectID          *string                 `json:"projectId"`
		Harness            *protocol.HarnessID     `json:"harness"`
		ModelKey           *string                 `json:"modelKey"`
		RouteID            *string                 `json:"routeId"`
		Effort             *protocol.EffortLevel   `json:"effort"`
		PermissionMode     *string                 `json:"permissionMode"`
		Pinned             *bool                   `json:"pinned"`
		Archived           *bool                   `json:"archived"`
		BotConfig          *protocol.BotConfig     `json:"botConfig"`
		IsCaptain          *bool                   `json:"isCaptain"`
	}
	if err := decodeText(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	// TON-116: a bot's settings are its content — the creator and editors change them. Owners
	// and admins may still archive (moderation), as on PATCH /threads/{id}.
	p := writerPrincipal(r)
	onlyArchive := in.Archived != nil && in.Title == nil && in.Name == nil && in.CaptainDescription == nil &&
		in.Description == nil && in.CaptainAvatar == nil && in.Avatar == nil && in.TargetID == nil &&
		in.MachineID == nil && in.RunOn == nil && in.ProjectID == nil && in.Harness == nil && in.ModelKey == nil &&
		in.RouteID == nil && in.Effort == nil && in.PermissionMode == nil && in.Pinned == nil &&
		in.BotConfig == nil && in.IsCaptain == nil
	if !s.canWriteThread(ctx, p, existing) && !(onlyArchive && isWorkspaceAdmin(p)) {
		s.auditDenied(r, auth.FromContext(ctx), "read-only bot "+existing.ID)
		writeReadOnly(w)
		return
	}
	// A captain's own turn token (TON-140) changes only how it presents itself: name,
	// description, avatar and pin. Its runtime, model, route, permission mode, project, crew
	// config (env vars, crew placement), archive and captain flag stay its owner's call.
	if auth.FromContext(ctx).Kind == auth.PrincipalTurn &&
		(in.TargetID != nil || in.MachineID != nil || in.RunOn != nil || in.ProjectID != nil || in.Harness != nil ||
			in.ModelKey != nil || in.RouteID != nil || in.Effort != nil || in.PermissionMode != nil ||
			in.Archived != nil || in.BotConfig != nil || in.IsCaptain != nil) {
		s.auditDenied(r, auth.FromContext(ctx), "agent changing its own runtime settings "+existing.ID)
		writeError(w, http.StatusForbidden, "forbidden", "an agent may change only its own name, description, avatar and pin; ask your owner to change runtime, model, permissions, project or crew settings")
		return
	}

	if raisesCrewLimit(existing, in.BotConfig) && !s.requirePerson(w, r, appAction{"raise the crew limit", "Raise it", captainPage(existing.ID)}) {
		return
	}
	if in.IsCaptain != nil && !*in.IsCaptain && !s.requirePerson(w, r, demoteCaptain(existing.ID)) {
		return
	}

	if protocol.IsConnectorAgent(existing) && in.IsCaptain != nil && !*in.IsCaptain {
		writeError(w, http.StatusBadRequest, "validation_error", "a managed connector agent is always a captain; delete or archive it instead")
		return
	}
	if protocol.IsWorkstream(existing) {
		// Workstreams can run on Cloud or on a device (switchable like a captain, TON-242);
		// they stay a captain (members are their people).
		if in.IsCaptain != nil && !*in.IsCaptain {
			writeError(w, http.StatusBadRequest, "validation_error", "a workstream is always a captain; archive it instead")
			return
		}
		if in.BotConfig != nil && in.BotConfig.Workstream == nil && existing.BotConfig != nil {
			// A settings save that doesn't name the goal keeps it.
			in.BotConfig.Workstream = existing.BotConfig.Workstream
		}
	}

	before := existing
	if in.ProjectID != nil {
		if !s.projectAccessibleBy(r, *in.ProjectID) {
			writeError(w, http.StatusNotFound, "not_found", "project not found")
			return
		}
		if s.refuseSharedReader(ctx, w, *in.ProjectID, existing.ID) {
			return
		}
		existing.ProjectID = strings.TrimSpace(*in.ProjectID)
	}
	switchedRuntime, nextMachineID, ok := s.applyCaptainRuntimeSwitch(ctx, w, r, &existing, existing.ProjectID, in.RunOn, in.TargetID, in.MachineID)
	if !ok {
		return
	}
	if (switchedRuntime || in.ProjectID != nil) && s.refuseMove(ctx, w, existing, existing.TargetID) {
		return
	}
	if switchedRuntime && in.BotConfig == nil {
		s.pruneIncompatibleCrewPlacement(ctx, &existing)
	}
	if in.Title != nil {
		trimmed := hiddentoken.Hide(strings.TrimSpace(*in.Title))
		if trimmed != "" {
			existing.Title = trimmed
			existing.TitleSource = "user"
		}
	} else if in.Name != nil {
		trimmed := hiddentoken.Hide(strings.TrimSpace(*in.Name))
		if trimmed != "" {
			existing.Title = trimmed
			existing.TitleSource = "user"
		}
	}
	if in.CaptainDescription != nil {
		existing.CaptainDescription = strings.TrimSpace(*in.CaptainDescription)
	} else if in.Description != nil {
		existing.CaptainDescription = strings.TrimSpace(*in.Description)
	}
	if in.CaptainAvatar != nil {
		existing.CaptainAvatar = in.CaptainAvatar
	} else if in.Avatar != nil {
		existing.CaptainAvatar = in.Avatar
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
	if (in.RouteID != nil || in.BotConfig != nil) && !s.allowCaptainRoutes(w, r, existing.RouteID, in.BotConfig) {
		return
	}
	if in.Effort != nil {
		existing.Effort = *in.Effort
	}
	if in.PermissionMode != nil {
		existing.PermissionMode = harness.NormalizePermissionMode(*in.PermissionMode)
	}
	if in.Pinned != nil {
		existing.Pinned = *in.Pinned
	}
	if (in.Harness != nil || in.ModelKey != nil || in.RouteID != nil) &&
		!s.refuseIncompatibleModel(w, r, existing.Harness, existing.RouteID, existing.ModelKey) {
		return
	}
	crewPlaceSet := in.ProjectID != nil && existing.ProjectID != before.ProjectID
	if in.BotConfig != nil {
		prevTarget, prevMachine := "", ""
		if existing.BotConfig != nil {
			prevTarget = strings.TrimSpace(existing.BotConfig.CrewTargetID)
			prevMachine = strings.TrimSpace(existing.BotConfig.CrewMachineID)
		}
		crewChanged := strings.TrimSpace(in.BotConfig.CrewTargetID) != prevTarget || strings.TrimSpace(in.BotConfig.CrewMachineID) != prevMachine
		if crewChanged && !s.botConfigTargetsUsable(w, r, in.BotConfig) {
			return
		}
		crewPlaceSet = crewPlaceSet || crewChanged
		existing.BotConfig = in.BotConfig
	}
	if crewPlaceSet && s.refuseCrewPlace(ctx, w, existing.ProjectID, existing.BotConfig) {
		return
	}
	if in.Archived != nil {
		if *in.Archived && !before.Archived && isCloudTargetID(existing.TargetID) && s.hasActiveTurnOrSideTurn(ctx, existing) {
			writeError(w, http.StatusConflict, "thread_running", "wait for the current turn to finish before archiving")
			return
		}
		existing.Archived = *in.Archived
		if *in.Archived {
			existing.Status = protocol.ThreadStatusArchived
		} else if existing.Status == protocol.ThreadStatusArchived {
			existing.Status = protocol.ThreadStatusIdle
		}
	}
	demoted := in.IsCaptain != nil && !*in.IsCaptain
	if demoted {
		releaseRetire := s.requireRetireThreadDriveMirror(w, ctx, before, "")
		if releaseRetire == nil {
			return
		}
		defer releaseRetire()
		existing.IsCaptain = false
	}

	updated, err := s.db.UpdateThread(ctx, existing)
	if err != nil {
		handleDBError(w, err, "captain not found")
		return
	}
	if in.Archived != nil && *in.Archived && !before.Archived && isCloudTargetID(updated.TargetID) {
		s.endCloudSandbox(ctx, updated.ID, protocol.CloudEndRequest)
	}
	if switchedRuntime {
		if err := s.db.SetThreadMachineID(ctx, updated.ID, nextMachineID); err != nil {
			handleDBError(w, err, "bind bot to runtime failed")
			return
		}
		_ = s.db.SetThreadBotHome(ctx, updated.ID, "")
		updated.BotHome = ""
		if isCloudTargetID(before.TargetID) && !isCloudTargetID(updated.TargetID) {
			updated = s.returnCloudThreadToDevice(ctx, r, before, updated)
		}
		if sides, err := s.db.SyncSideThreadRuntime(ctx, updated, nextMachineID); err != nil {
			log.Printf("captain %s: sync side thread runtime: %s", updated.ID, errkind.Of(err))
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
	if demoted {
		s.releaseBotCrew(ctx, updated.WorkspaceID, updated.ID)
		s.disableBotConnectors(ctx, updated.WorkspaceID, updated.ID)
	}
	if s.realtimeHub != nil {
		cp := updated
		s.realtimeHub.BroadcastWorkspaceEvent(protocol.WorkspaceEvent{
			Type:     "thread.updated",
			ThreadID: updated.ID,
			Thread:   &cp,
		})
	}
	if in.Archived != nil && *in.Archived != before.Archived {
		s.syncWorkstreamIssueFor(updated)
	}
	writeJSON(w, http.StatusOK, s.buildCaptainCard(ctx, updated, s.callerUserID(r)))
}

func (s *Server) handleListCaptainCrew(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(chi.URLParam(r, "id"))
	captain, ok := s.loadAccessibleThread(w, r, id)
	if !ok {
		return
	}
	if !captain.IsCaptain {
		writeError(w, http.StatusNotFound, "not_found", "captain not found")
		return
	}

	crew, err := s.db.ListThreads(r.Context(), db.ThreadFilter{
		WorkspaceID:     s.callerWorkspaceID(r),
		ViewerUserID:    s.callerUserID(r),
		CaptainID:       id,
		IncludeArchived: strings.EqualFold(r.URL.Query().Get("archived"), "true"),
		Limit:           200,
	})
	if err != nil {
		handleDBError(w, err, "list crew failed")
		return
	}
	if s.coordinator != nil {
		for i := range crew {
			if crew[i].Status == protocol.ThreadStatusIdle && s.coordinator.IsTurnActive(crew[i].ID) {
				crew[i].Status = protocol.ThreadStatusRunning
			}
		}
	}
	if strings.EqualFold(r.URL.Query().Get("usage"), "true") && s.db != nil && len(crew) > 0 {
		ids := make([]string, 0, len(crew))
		for i := range crew {
			ids = append(ids, crew[i].ID)
		}
		price := func(modelKey string, c protocol.UsageCounters) (float64, bool) {
			p := provider.PricingForModelKey(modelKey)
			if p == nil {
				return 0, false
			}
			return harness.PriceUsage(c, p)
		}
		summaries, sumErr := s.db.ThreadUsageSummaries(r.Context(), ids, price)
		if sumErr != nil {
			handleDBError(w, sumErr, "list crew usage failed")
			return
		}
		for i := range crew {
			if sum, ok := summaries[crew[i].ID]; ok {
				crew[i].UsageSummary = sum
				// A summary with only time worked (no usage rows) keeps the thread's own cost.
				if sum.TurnCount > 0 || sum.TotalCostUSD > 0 {
					crew[i].TotalCostUSD = sum.TotalCostUSD
				}
			}
		}
	}
	writeJSON(w, http.StatusOK, s.threadsForViewer(r, crew))
}

// handleRecruitCaptainCrew puts an existing thread in a captain's crew. The captain's agent then
// drives that thread, so the caller needs write access to both (TON-116).
func (s *Server) handleRecruitCaptainCrew(w http.ResponseWriter, r *http.Request) {
	captainID := strings.TrimSpace(chi.URLParam(r, "id"))
	captain, ok := s.loadWritableThread(w, r, captainID)
	if !ok {
		return
	}
	if !captain.IsCaptain {
		writeError(w, http.StatusNotFound, "not_found", "captain not found")
		return
	}

	var in struct {
		ThreadID string `json:"threadId"`
	}
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	threadID := strings.TrimSpace(in.ThreadID)
	if threadID == "" {
		writeError(w, http.StatusBadRequest, "validation_error", "threadId is required")
		return
	}
	if threadCodeRe.MatchString(threadID) {
		th, ok := s.lookupThreadCode(r.Context(), auth.FromContext(r.Context()), threadID)
		if !ok {
			threadCodeNotFound(w, threadID)
			return
		}
		threadID = th.ID
	}
	if threadID == captainID {
		writeError(w, http.StatusBadRequest, "validation_error", "captain cannot recruit itself")
		return
	}
	existing, ok := s.loadWritableThread(w, r, threadID)
	if !ok {
		return
	}
	if captain.Visibility == "private" && !drive.CanShareCaptainDrive(existing, captain) {
		writeError(w, http.StatusConflict, "visibility_mismatch", "cannot recruit a thread shared more widely than a private captain; restrict the thread's sharing first")
		return
	}
	if s.refuseSharedReader(r.Context(), w, existing.ProjectID, captainID) {
		return
	}
	releaseRetire := s.requireRetireThreadDriveMirror(w, r.Context(), existing, captainID)
	if releaseRetire == nil {
		return
	}
	defer releaseRetire()

	updated, err := s.db.SetThreadCaptain(r.Context(), threadID, captainID)
	if err != nil {
		handleDBError(w, err, "thread not found")
		return
	}
	recruited := updated
	if protocol.IsWorkstream(captain) {
		if shared, err := s.db.SetThreadEditors(r.Context(), updated.ID, crewEditorsAfter(updated, captain, nil)); err == nil {
			updated = shared
			// The workstream's members replaced the thread's own editors.
			defer s.followSharingChange(r.Context(), recruited, updated)
		}
	}
	if s.realtimeHub != nil {
		cp := updated
		s.realtimeHub.BroadcastWorkspaceEvent(protocol.WorkspaceEvent{
			WorkspaceID: updated.WorkspaceID,
			Type:        "thread.updated",
			ThreadID:    updated.ID,
			Thread:      &cp,
		})
	}
	writeJSON(w, http.StatusOK, s.threadForViewer(r, updated))
}

func (s *Server) handleReleaseCaptainCrew(w http.ResponseWriter, r *http.Request) {
	captainID := strings.TrimSpace(chi.URLParam(r, "id"))
	threadID := strings.TrimSpace(chi.URLParam(r, "threadId"))

	existing, ok := s.loadWritableThread(w, r, threadID)
	if !ok {
		return
	}
	if existing.CaptainID != captainID {
		w.WriteHeader(http.StatusNoContent)
		return
	}

	// If the caller is an agent (the Captain itself or its crew running `ton bots release` to
	// retire finished work), archive the crew thread while keeping its captainId instead of
	// detaching it into the owner's personal sidebar. Only an explicit human owner action
	// (e.g. "Remove from crew" in the UI) detaches a thread back into the user's thread list.
	var updated protocol.Thread
	var err error
	if bot, bErr := s.db.GetThread(r.Context(), captainID); bErr == nil && s.isAgentRequestFor(r, bot) {
		existing.Archived = true
		updated, err = s.db.UpdateThread(r.Context(), existing)
	} else {
		releaseRetire := s.requireRetireThreadDriveMirror(w, r.Context(), existing, "")
		if releaseRetire == nil {
			return
		}
		defer releaseRetire()
		updated, err = s.db.SetThreadCaptain(r.Context(), threadID, "")
	}
	if err != nil {
		handleDBError(w, err, "thread not found")
		return
	}
	if s.realtimeHub != nil {
		cp := updated
		s.realtimeHub.BroadcastWorkspaceEvent(protocol.WorkspaceEvent{
			WorkspaceID: updated.WorkspaceID,
			Type:        "thread.updated",
			ThreadID:    updated.ID,
			Thread:      &cp,
		})
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleFleetSummary(w http.ResponseWriter, r *http.Request) {
	summary, err := s.BuildFleetSummaryForViewer(r.Context(), s.callerWorkspaceID(r), s.callerUserID(r))
	if err != nil {
		handleDBError(w, err, "fleet summary failed")
		return
	}
	writeJSON(w, http.StatusOK, summary)
}
