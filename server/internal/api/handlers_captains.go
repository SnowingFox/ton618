package api

import (
	"context"
	"log"
	"net/http"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/harness"
	"github.com/SnowingFox/ton618/server/internal/machines"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/turn"
)

const staleTaskGraceWindow = 10 * time.Minute

func threadNeedsAttention(st protocol.ThreadStatus) bool {
	switch st {
	case protocol.ThreadStatusAwaitingApproval,
		protocol.ThreadStatusAwaitingQuestion,
		protocol.ThreadStatusAwaitingPlan,
		protocol.ThreadStatusError:
		return true
	default:
		return false
	}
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

// BuildFleetSummary computes a live FleetSummary across all non-archived workspace threads,
// active background tasks, and Captain cards.
func (s *Server) BuildFleetSummary(ctx context.Context, workspaceID string) (*protocol.FleetSummary, error) {
	return s.BuildFleetSummaryForViewer(ctx, workspaceID, "")
}

// BuildFleetSummaryForViewer computes a live FleetSummary filtered so private threads owned
// by other users are excluded for viewerUserID.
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

	targets, _ := s.db.ListTargets(ctx, workspaceID)
	targetNames := make(map[string]string, len(targets))
	for _, tgt := range targets {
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
	if s.coordinator != nil {
		for i := range allThreads {
			if allThreads[i].Status == protocol.ThreadStatusRunning && !s.coordinator.IsTurnActive(allThreads[i].ID) {
				if err := s.coordinator.ReconcileStaleRunningThread(ctx, allThreads[i].ID); err == nil {
					allThreads[i].Status = protocol.ThreadStatusIdle
				}
			}
		}
	}

	previews, _ := s.db.ListLatestThreadPreviews(ctx, workspaceID)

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

		if t.IsCaptain {
			cs := crewByCaptain[t.ID]
			cardPreview := preview
			if cardPreview == "" {
				cardPreview = truncatePreview(t.CaptainDescription, 140)
			}
			card := protocol.CaptainCard{
				Thread:   t,
				NeedsYou: needsAtt,
				Preview:  cardPreview,
			}
			if cs != nil {
				card.CrewCount = cs.total
				card.OpenCrewCount = cs.open
				if cs.needsYou {
					card.NeedsYou = true
				}
			}
			summary.Captains = append(summary.Captains, card)
		}
	}

	return summary, nil
}

func (s *Server) buildCaptainCard(ctx context.Context, captain protocol.Thread) protocol.CaptainCard {
	summary, err := s.BuildFleetSummary(ctx, captain.WorkspaceID)
	if err == nil && summary != nil {
		for _, c := range summary.Captains {
			if c.ID == captain.ID {
				return c
			}
		}
	}
	return protocol.CaptainCard{
		Thread:   captain,
		NeedsYou: threadNeedsAttention(captain.Status),
		Preview:  truncatePreview(captain.CaptainDescription, 140),
	}
}

func (s *Server) handleListCaptains(w http.ResponseWriter, r *http.Request) {
	summary, err := s.BuildFleetSummaryForViewer(r.Context(), s.callerWorkspaceID(r), s.callerUserID(r))
	if err != nil {
		handleDBError(w, err, "list captains failed")
		return
	}
	writeJSON(w, http.StatusOK, summary.Captains)
}

func (s *Server) handleCreateCaptain(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Title              string                    `json:"title"`
		Name               string                    `json:"name"`
		CaptainDescription string                    `json:"captainDescription"`
		Description        string                    `json:"description"`
		CaptainAvatar      *protocol.CaptainAvatar   `json:"captainAvatar"`
		Avatar             *protocol.CaptainAvatar   `json:"avatar"`
		ProjectID          string                    `json:"projectId"`
		TargetID           string                    `json:"targetId"`
		MachineID          string                    `json:"machineId"` // rejected: a bot on cloud gets its own sandbox
		RunOn              string                    `json:"runOn"`     // "cloud": the bot runs on its own sandbox
		MachineSize        string                    `json:"machineSize"`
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
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}

	ctx := r.Context()
	title := strings.TrimSpace(in.Title)
	if title == "" {
		title = strings.TrimSpace(in.Name)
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

	targetID := strings.TrimSpace(in.TargetID)
	if strings.TrimSpace(in.MachineID) != "" {
		writeError(w, http.StatusBadRequest, "validation_error", errMachineIDOnCreate)
		return
	}
	runOnCloud := strings.EqualFold(strings.TrimSpace(in.RunOn), "cloud")
	if runOnCloud {
		if targetID != "" {
			writeError(w, http.StatusBadRequest, "validation_error", `targetId cannot be combined with runOn: "cloud"`)
			return
		}
		if s.machines == nil {
			writeError(w, http.StatusServiceUnavailable, "machines_disabled", "cloud machines are not enabled on this server")
			return
		}
	} else if targetID != "" {
		if tgt, err := s.db.GetTarget(ctx, targetID); err == nil && tgt.MachineID != "" {
			writeError(w, http.StatusBadRequest, "validation_error", errMachineIDOnCreate)
			return
		}
	}
	cwd := strings.TrimSpace(in.Cwd)
	branch := strings.TrimSpace(in.Branch)
	harnessID := in.Harness
	modelKey := strings.TrimSpace(in.ModelKey)
	routeID := strings.TrimSpace(in.RouteID)

	if strings.TrimSpace(in.ProjectID) != "" {
		if proj, err := s.db.GetProject(ctx, in.ProjectID); err == nil {
			if targetID == "" && !runOnCloud {
				targetID = proj.TargetID
			}
			// proj.Cwd is a path on the project's own target, never on a cloud bot's sandbox.
			if cwd == "" && targetID == proj.TargetID && !runOnCloud {
				cwd = proj.Cwd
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
		// Cloud bots are created on the local target and moved onto their sandbox below.
		targetID = db.DefaultLocalTargetID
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

	permMode := harness.NormalizePermissionMode(in.PermissionMode)

	// A bot's home (SOUL.md, CREW.md, MEMORY.md, NOTES.md, memory/, reports/, renders/) lives on its
	// target; new bots run there unless a cwd was asked for. Best effort: when the target is
	// unreachable the first turn creates it.
	botID := uuid.NewString()
	var botHome string
	if !runOnCloud {
		var homeErr error
		botHome, homeErr = s.prepareNewBotHome(ctx, botID, title, desc, in.Soul, in.CrewRules, in.Notes, targetID)
		if homeErr != nil {
			log.Printf("bots: home for new bot %s not created yet (first turn retries): %v", botID, homeErr)
		} else if strings.TrimSpace(in.Cwd) == "" {
			cwd = botHome
		}
	}

	wsID := s.callerWorkspaceID(r)
	uid := s.callerUserID(r)
	created, err := s.db.CreateThread(ctx, protocol.Thread{
		ID:                 botID,
		WorkspaceID:        wsID,
		ProjectID:          strings.TrimSpace(in.ProjectID),
		TargetID:           targetID,
		CreatedByUserID:    uid,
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
		CaptainDescription: desc,
		CaptainAvatar:      avatar,
		BotHome:            botHome,
		BotConfig:          in.BotConfig,
	})
	if err != nil {
		handleDBError(w, err, "create captain failed")
		return
	}
	if runOnCloud {
		sandbox, err := s.createThreadSandbox(ctx, created, in.MachineSize, "", uid)
		if err != nil {
			_ = s.db.DeleteThread(context.WithoutCancel(ctx), created.ID)
			writeMachineError(w, err)
			return
		}
		if err := s.db.MoveThreadToSandbox(ctx, created.ID, sandbox.TargetID, sandbox.ID); err != nil {
			_ = s.db.DeleteThread(context.WithoutCancel(ctx), created.ID)
			s.machines.DeleteThreadSandbox(ctx, created.ID)
			handleDBError(w, err, "bind bot to its sandbox failed")
			return
		}
		if refreshed, err := s.db.GetThread(ctx, created.ID); err == nil {
			created = refreshed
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

	if strings.TrimSpace(in.InitialMessage) != "" && s.coordinator != nil {
		if _, err := s.coordinator.StartTurn(ctx, created.ID, turn.StartTurnInput{
			Message:     in.InitialMessage,
			Attachments: in.Attachments,
			UserID:      uid,
		}); err == nil {
			if refreshed, err := s.db.GetThread(ctx, created.ID); err == nil {
				created = refreshed
			}
		}
	}

	writeJSON(w, http.StatusCreated, s.buildCaptainCard(ctx, created))
}

func (s *Server) handleUpdateCaptain(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(chi.URLParam(r, "id"))
	ctx := r.Context()
	existing, err := s.db.GetThread(ctx, id)
	if err != nil {
		handleDBError(w, err, "captain not found")
		return
	}
	if !existing.IsCaptain {
		writeError(w, http.StatusNotFound, "not_found", "captain not found")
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
		MachineID          *string                 `json:"machineId"` // only the bot's own sandbox
		RunOn              *string                 `json:"runOn"`     // "cloud": move the bot onto its own sandbox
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
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}

	var switchedRuntime bool
	var nextMachineID string
	toCloud := in.RunOn != nil && strings.EqualFold(strings.TrimSpace(*in.RunOn), "cloud")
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
				md, err := s.machines.Detail(ctx, strings.TrimSpace(*in.MachineID), false)
				if err != nil {
					writeMachineError(w, err)
					return
				}
				if md.ThreadID != existing.ID {
					writeError(w, http.StatusConflict, "machine_in_use",
						`this machine is another thread's sandbox; every cloud thread gets its own (use runOn: "cloud")`)
					return
				}
			}
			sandbox, err := s.createThreadSandbox(ctx, existing, "", "", s.callerUserID(r))
			if err != nil {
				writeMachineError(w, err)
				return
			}
			newTargetID = sandbox.TargetID
			nextMachineID = sandbox.ID
		} else if in.TargetID != nil && strings.TrimSpace(*in.TargetID) != "" {
			tid := strings.TrimSpace(*in.TargetID)
			tgt, tErr := s.db.GetTarget(ctx, tid)
			if tErr != nil {
				handleDBError(w, tErr, "target not found")
				return
			}
			ws := s.callerWorkspaceID(r)
			if tgt.WorkspaceID != "" && tgt.WorkspaceID != ws {
				writeError(w, http.StatusNotFound, "not_found", "target not found")
				return
			}
			if tgt.MachineID != "" {
				var own machines.Machine
				has := false
				if s.machines != nil {
					own, has, _ = s.machines.ThreadSandbox(ctx, existing.ID)
				}
				if !has || own.ID != tgt.MachineID {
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
			existing.WorktreePath = ""
			existing.HarnessSessionID = ""
			existing.ResumeSessionAt = ""
			existing.BotHome = ""
		}
	}

	if in.ProjectID != nil {
		existing.ProjectID = strings.TrimSpace(*in.ProjectID)
	}
	if in.Title != nil {
		trimmed := strings.TrimSpace(*in.Title)
		if trimmed != "" {
			existing.Title = trimmed
			existing.TitleSource = "user"
		}
	} else if in.Name != nil {
		trimmed := strings.TrimSpace(*in.Name)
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
	if in.Effort != nil {
		existing.Effort = *in.Effort
	}
	if in.PermissionMode != nil {
		existing.PermissionMode = harness.NormalizePermissionMode(*in.PermissionMode)
	}
	if in.Pinned != nil {
		existing.Pinned = *in.Pinned
	}
	if in.BotConfig != nil {
		existing.BotConfig = in.BotConfig
	}
	demoted := false
	if in.IsCaptain != nil && !*in.IsCaptain {
		existing.IsCaptain = false
		demoted = true
	}
	if in.Archived != nil {
		existing.Archived = *in.Archived
		if *in.Archived {
			existing.Status = protocol.ThreadStatusArchived
		} else if existing.Status == protocol.ThreadStatusArchived {
			existing.Status = protocol.ThreadStatusIdle
		}
	}

	updated, err := s.db.UpdateThread(ctx, existing)
	if err != nil {
		handleDBError(w, err, "captain not found")
		return
	}
	if switchedRuntime {
		if err := s.db.SetThreadMachineID(ctx, updated.ID, nextMachineID); err != nil {
			handleDBError(w, err, "bind bot to runtime failed")
			return
		}
		_ = s.db.SetThreadBotHome(ctx, updated.ID, "")
		updated.BotHome = ""
	}
	if demoted {
		s.releaseBotCrew(ctx, updated.WorkspaceID, updated.ID)
	}
	if in.Archived != nil && *in.Archived && updated.Archived {
		s.deleteThreadSandbox(ctx, updated.ID)
	}
	if s.realtimeHub != nil {
		cp := updated
		s.realtimeHub.BroadcastWorkspaceEvent(protocol.WorkspaceEvent{
			Type:     "thread.updated",
			ThreadID: updated.ID,
			Thread:   &cp,
		})
	}
	writeJSON(w, http.StatusOK, s.buildCaptainCard(ctx, updated))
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
	writeJSON(w, http.StatusOK, crew)
}

func (s *Server) handleRecruitCaptainCrew(w http.ResponseWriter, r *http.Request) {
	captainID := strings.TrimSpace(chi.URLParam(r, "id"))
	captain, ok := s.loadAccessibleThread(w, r, captainID)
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
	if threadID == captainID {
		writeError(w, http.StatusBadRequest, "validation_error", "captain cannot recruit itself")
		return
	}
	if _, ok := s.loadAccessibleThread(w, r, threadID); !ok {
		return
	}

	updated, err := s.db.SetThreadCaptain(r.Context(), threadID, captainID)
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
	writeJSON(w, http.StatusOK, updated)
}

func (s *Server) handleReleaseCaptainCrew(w http.ResponseWriter, r *http.Request) {
	captainID := strings.TrimSpace(chi.URLParam(r, "id"))
	threadID := strings.TrimSpace(chi.URLParam(r, "threadId"))

	existing, ok := s.loadAccessibleThread(w, r, threadID)
	if !ok {
		return
	}
	if existing.CaptainID != captainID {
		w.WriteHeader(http.StatusNoContent)
		return
	}

	updated, err := s.db.SetThreadCaptain(r.Context(), threadID, "")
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
