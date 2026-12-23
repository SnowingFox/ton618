package api

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/drive"
	"github.com/SnowingFox/ton618/server/internal/errkind"
	"github.com/SnowingFox/ton618/server/internal/harness"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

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
	if s.refuseOnlyYouSharing(r.Context(), w, existing.ProjectID, (in.Visibility != nil && strings.TrimSpace(*in.Visibility) == "workspace") ||
		(in.EditorUserIDs != nil && len(*in.EditorUserIDs) > 0)) {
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
			if s.refusePlace(r.Context(), w, existing.ProjectID, newTargetID) {
				return
			}
			switchedRuntime = true
			existing.TargetID = newTargetID
			if isCloudTargetID(newTargetID) {
				existing.RunOn = "cloud"
			} else {
				existing.RunOn = "target"
			}
			// Target-local paths and harness sessions live on the old machine's filesystem.
			existing.WorktreePath = ""
			existing.HarnessSessionID = ""
			existing.ResumeSessionAt = ""
			if existing.IsCaptain {
				existing.BotHome = ""
				s.pruneIncompatibleCrewPlacement(r.Context(), &existing)
			}
			if isCloudTargetID(newTargetID) && in.Branch == nil {
				existing.Branch = s.cloudThreadBranch(r.Context(), existing.ProjectID, existing.Branch, existing.Title)
			}
			if in.Cwd == nil {
				existing.Cwd = ""
				existing.Cwd = s.storedProjectFolder(r.Context(), existing)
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
		if s.refuseSharedReader(r.Context(), w, existing.ProjectID, capRef) {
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

	if in.Visibility != nil || in.EditorUserIDs != nil || in.CaptainID != nil {
		if capID := threadEffectiveDriveCaptain(existing); capID != "" && capID != existing.ID {
			if capThread, cErr := s.db.GetThread(r.Context(), capID); cErr == nil && capThread.IsCaptain && capThread.Visibility == "private" {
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
	}
	if nextCap := threadEffectiveDriveCaptain(existing); nextCap != threadEffectiveDriveCaptain(before) {
		releaseRetire := s.requireRetireThreadDriveMirror(w, r.Context(), before, nextCap)
		if releaseRetire == nil {
			return
		}
		defer releaseRetire()
	}

	var affectedCrew []protocol.Thread
	if before.IsCaptain && existing.IsCaptain && changesSharing && existing.Visibility == "private" {
		candidateCap := existing
		if in.EditorUserIDs != nil {
			candidateCap.EditorUserIDs = nextEditors
		}
		releaseCrew, crewList, ok := s.acquireDisallowedCrewDriveLocks(w, r.Context(), candidateCap)
		if !ok {
			return
		}
		defer releaseCrew()
		affectedCrew = crewList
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
	if len(affectedCrew) > 0 {
		s.retireDisallowedCrewDriveMirrors(r.Context(), before, updated, affectedCrew)
	}
	if updated.TargetID != before.TargetID || updated.RouteID != before.RouteID || updated.ModelKey != before.ModelKey || updated.Harness != before.Harness {
		s.InvalidateThreadContextCache(updated.ID)
	}
	if changesSharing || updated.TargetID != before.TargetID {
		// TON-224/225/246: immediately disconnect interactive cloud/device sockets whose thread
		// access was revoked/downgraded or whose thread moved to another target.
		s.cloudWS.recheckThread(r.Context(), updated.ID)
	}
	if in.Archived != nil && *in.Archived && !before.Archived && strings.TrimSpace(updated.ParentThreadID) == "" && isCloudTargetID(updated.TargetID) {
		s.endCloudSandbox(r.Context(), updated.ID, protocol.CloudEndRequest) // archived: nothing will run there
	}
	if in.Archived != nil && *in.Archived != before.Archived {
		s.syncWorkstreamIssueFor(updated) // TON-342: archive/restore moves the tracking issue
	}
	if switchedRuntime {
		if err := s.db.SetThreadMachineID(r.Context(), updated.ID, nextMachineID); err != nil {
			handleDBError(w, err, "bind thread to runtime failed")
			return
		}
		if updated.IsCaptain {
			_ = s.db.SetThreadBotHome(r.Context(), updated.ID, "")
			updated.BotHome = ""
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
				log.Printf("thread %s: sync side thread runtime: %s", updated.ID, errkind.Of(err))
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
			log.Printf("thread %s: sync side thread sharing: %s", updated.ID, errkind.Of(err))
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
