package api

import (
	"context"
	"net/http"
	"strings"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/machines"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

const workstreamCloudUnavailableMessage = "Cloud is off on this server. Choose a device target or enable Cloud to create this workstream."

type workstreamAgentModel struct {
	Harness  protocol.HarnessID   `json:"harness"`
	ModelKey string               `json:"modelKey"`
	RouteID  string               `json:"routeId"`
	Effort   protocol.EffortLevel `json:"effort"`
}

type createWorkstreamInput struct {
	Name          string                  `json:"name"`
	Avatar        *protocol.CaptainAvatar `json:"avatar"`
	Goal          string                  `json:"goal"`
	Template      string                  `json:"template"`
	MemberUserIDs []string                `json:"memberUserIds"`
	ProjectID     string                  `json:"projectId"`
	RunOn         string                  `json:"runOn"`
	TargetID      string                  `json:"targetId"`
	MachineID     string                  `json:"machineId"`
	CarryLocal    bool                    `json:"carryLocal"` // as for a thread: bring local work into the cloud (TON-372)
	LocalSource   string                  `json:"localWorkSource"`
	Harness       protocol.HarnessID      `json:"harness"`
	ModelKey      string                  `json:"modelKey"`
	RouteID       string                  `json:"routeId"`
	Effort        protocol.EffortLevel    `json:"effort"`
	// AgentModel is the crew's model; nil = the same as the orchestrator.
	AgentModel *workstreamAgentModel `json:"agentModel"`
}

// workstreamWantsCloud reports whether POST /api/workstreams is selecting Cloud (the default when
// neither targetId nor machineId is given and runOn is empty or "cloud", or when targetId directly
// names a cloud target without runOn="target").
func workstreamWantsCloud(runOn, targetID, machineID string) bool {
	runOn = strings.ToLower(strings.TrimSpace(runOn))
	targetID = strings.TrimSpace(targetID)
	machineID = strings.TrimSpace(machineID)
	if targetID == "" && machineID == "" {
		return runOn == "" || runOn == "cloud"
	}
	return runOn != "target" && targetID != "" && isCloudTargetID(targetID)
}

// workstreamTargetFor resolves the runtime selected by the person creating a workstream.
// Cloud remains the default, while an explicit machine or target is checked against the caller.
func (s *Server) workstreamTargetFor(
	ctx context.Context,
	w http.ResponseWriter,
	r *http.Request,
	workspaceID, runOn, targetID, machineID string,
) (string, string, bool) {
	targetID = strings.TrimSpace(targetID)
	machineID = strings.TrimSpace(machineID)
	runOn = strings.ToLower(strings.TrimSpace(runOn))
	if runOn == "cloud" && (targetID != "" || machineID != "") {
		writeError(w, http.StatusBadRequest, "validation_error", "runOn cloud takes no targetId or machineId")
		return "", "", false
	}
	if machineID != "" {
		resolved, ok := s.machineTargetForThread(ctx, w, r, machineID)
		if !ok {
			return "", "", false
		}
		if targetID != "" && targetID != resolved {
			writeError(w, http.StatusBadRequest, "validation_error", "targetId does not belong to machineId")
			return "", "", false
		}
		targetID = resolved
	}
	if targetID != "" {
		if isCloudTargetID(targetID) {
			if runOn == "target" {
				writeError(w, http.StatusBadRequest, "validation_error", "runOn target requires a device target")
				return "", "", false
			}
			if targetID != db.CloudTargetID(workspaceID) {
				writeError(w, http.StatusNotFound, "not_found", "target not found")
				return "", "", false
			}
			if !s.cloudOn(ctx) {
				writeError(w, http.StatusConflict, protocol.CloudErrUnavailable, workstreamCloudUnavailableMessage)
				return "", "", false
			}
			resolved, ok := s.cloudTargetFor(ctx, w, r, workspaceID)
			return resolved, "", ok
		}
		tgt, err := s.db.GetTarget(ctx, targetID)
		if err != nil {
			handleDBError(w, err, "target not found")
			return "", "", false
		}
		if (tgt.WorkspaceID != "" && tgt.WorkspaceID != workspaceID) || !s.targetUsableBy(ctx, auth.FromContext(ctx), tgt) {
			writeError(w, http.StatusNotFound, "not_found", "target not found")
			return "", "", false
		}
		if machineID == "" {
			machineID = tgt.MachineID
		}
		return tgt.ID, machineID, true
	}
	if runOn == "target" {
		writeError(w, http.StatusBadRequest, "validation_error", "choose a device or machine target")
		return "", "", false
	}
	if runOn != "" && runOn != "cloud" {
		writeError(w, http.StatusBadRequest, "validation_error", "runOn must be cloud or target")
		return "", "", false
	}
	resolved, ok := s.cloudTargetFor(ctx, w, r, workspaceID)
	return resolved, "", ok
}

// applyCaptainRuntimeSwitch resolves and applies a runtime switch requested via PATCH /api/captains/{id}.
// Updates existing.TargetID, existing.RunOn ("cloud" vs "target"), location (Branch/Cwd), and
// resets target-local session state. Returns (switched, nextMachineID, ok).
func (s *Server) applyCaptainRuntimeSwitch(
	ctx context.Context,
	w http.ResponseWriter,
	r *http.Request,
	existing *protocol.Thread,
	projectID string,
	runOnIn, targetIDIn, machineIDIn *string,
) (bool, string, bool) {
	toCloud := runOnIn != nil && strings.EqualFold(strings.TrimSpace(*runOnIn), "cloud")
	toTarget := runOnIn != nil && strings.EqualFold(strings.TrimSpace(*runOnIn), "target")
	if runOnIn != nil && !toCloud && !toTarget && strings.TrimSpace(*runOnIn) != "" {
		writeError(w, http.StatusBadRequest, "validation_error", "runOn must be cloud or target")
		return false, "", false
	}
	hasTarget := targetIDIn != nil && strings.TrimSpace(*targetIDIn) != ""
	hasMachine := machineIDIn != nil && strings.TrimSpace(*machineIDIn) != ""
	if toCloud && (hasTarget || hasMachine) {
		writeError(w, http.StatusBadRequest, "validation_error", "runOn cloud takes no targetId or machineId")
		return false, "", false
	}
	if toTarget && !hasTarget && !hasMachine {
		writeError(w, http.StatusBadRequest, "validation_error", "choose a device or machine target")
		return false, "", false
	}
	if targetIDIn == nil && machineIDIn == nil && !toCloud {
		return false, "", true
	}
	if s.hasActiveTurnOrSideTurn(ctx, *existing) {
		writeError(w, http.StatusConflict, "thread_running", "wait for the current turn to finish before switching runtime")
		return false, "", false
	}
	var newTargetID, nextMachineID string
	ws := s.callerWorkspaceID(r)
	if existing.WorkspaceID != "" {
		ws = existing.WorkspaceID
	}
	switch {
	case toCloud:
		ct, ok := s.cloudTargetFor(ctx, w, r, ws)
		if !ok {
			return false, "", false
		}
		newTargetID = ct
	case hasMachine:
		mid := strings.TrimSpace(*machineIDIn)
		mt, ok := s.machineTargetForThread(ctx, w, r, mid)
		if !ok {
			return false, "", false
		}
		if hasTarget && strings.TrimSpace(*targetIDIn) != mt {
			writeError(w, http.StatusBadRequest, "validation_error", "targetId does not belong to machineId")
			return false, "", false
		}
		newTargetID = mt
		nextMachineID = mid
	case hasTarget:
		tid := strings.TrimSpace(*targetIDIn)
		if toTarget && isCloudTargetID(tid) {
			writeError(w, http.StatusBadRequest, "validation_error", "runOn target requires a device target")
			return false, "", false
		}
		if isCloudTargetID(tid) {
			if tid == existing.TargetID {
				return false, "", true
			}
			if tid != db.CloudTargetID(ws) {
				writeError(w, http.StatusNotFound, "not_found", "target not found")
				return false, "", false
			}
			ct, ok := s.cloudTargetFor(ctx, w, r, ws)
			if !ok {
				return false, "", false
			}
			newTargetID = ct
		} else {
			tgt, tErr := s.db.GetTarget(ctx, tid)
			if tErr != nil {
				handleDBError(w, tErr, "target not found")
				return false, "", false
			}
			if (tgt.WorkspaceID != "" && tgt.WorkspaceID != ws) || !s.targetUsableBy(ctx, auth.FromContext(ctx), tgt) {
				writeError(w, http.StatusNotFound, "not_found", "target not found")
				return false, "", false
			}
			newTargetID = tgt.ID
			nextMachineID = tgt.MachineID
		}
	}
	if newTargetID == "" || newTargetID == existing.TargetID {
		return false, "", true
	}
	existing.TargetID = newTargetID
	if isCloudTargetID(newTargetID) {
		existing.RunOn = "cloud"
	} else {
		existing.RunOn = "target"
	}
	branch, cwd := s.workstreamLocation(ctx, newTargetID, projectID, existing.Title)
	if isCloudTargetID(newTargetID) {
		if projectID != "" {
			existing.Branch = s.cloudThreadBranch(ctx, projectID, existing.Branch, existing.Title)
		} else if existing.Branch == "" {
			existing.Branch = branch
		}
	}
	existing.Cwd = cwd
	existing.WorktreePath = ""
	existing.HarnessSessionID = ""
	existing.ResumeSessionAt = ""
	existing.BotHome = ""
	return true, nextMachineID, true
}

// pruneIncompatibleCrewPlacement clears BotConfig.CrewTargetID / CrewMachineID when they are no
// longer compatible (a Cloud crew target while Cloud is off, a target/machine from another
// workspace, or one that no longer exists/was deleted). Valid explicit overrides are preserved.
func (s *Server) pruneIncompatibleCrewPlacement(ctx context.Context, th *protocol.Thread) {
	if th == nil || th.BotConfig == nil || s.db == nil {
		return
	}
	cfg := *th.BotConfig
	changed := false
	if ct := strings.TrimSpace(cfg.CrewTargetID); ct != "" {
		if isCloudTargetID(ct) {
			if !s.cloudEnabled() || (th.WorkspaceID != "" && ct != db.CloudTargetID(th.WorkspaceID)) {
				cfg.CrewTargetID = ""
				changed = true
			}
		} else if tgt, err := s.db.GetTarget(ctx, ct); err != nil || (tgt.WorkspaceID != "" && th.WorkspaceID != "" && tgt.WorkspaceID != th.WorkspaceID) {
			cfg.CrewTargetID = ""
			changed = true
		}
	}
	if cm := strings.TrimSpace(cfg.CrewMachineID); cm != "" {
		if m, err := s.db.GetMachine(ctx, cm); err != nil ||
			(m.WorkspaceID != "" && th.WorkspaceID != "" && m.WorkspaceID != th.WorkspaceID) ||
			m.State == machines.StateDeleted || m.State == machines.StateDeleting {
			cfg.CrewMachineID = ""
			changed = true
		}
	}
	if changed {
		th.BotConfig = &cfg
	}
}

// workstreamLocation computes the initial (branch, cwd) for a newly created workstream based on
// whether it runs on Cloud (cloud branch, empty cwd) or on a device (project/target cwd).
func (s *Server) workstreamLocation(ctx context.Context, targetID, projectID, name string) (branch, cwd string) {
	if isCloudTargetID(targetID) {
		if projectID != "" {
			branch = s.cloudThreadBranch(ctx, projectID, "", name)
		}
		return branch, ""
	}
	if projectID != "" {
		cwd = s.storedProjectFolder(ctx, protocol.Thread{ProjectID: projectID, TargetID: targetID, IsCaptain: true})
	}
	if cwd == "" {
		if tgt, err := s.db.GetTarget(ctx, targetID); err == nil {
			cwd = tgt.DefaultCwd
		}
	}
	return "", cwd
}
