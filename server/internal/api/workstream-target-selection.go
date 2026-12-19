package api

import (
	"context"
	"net/http"
	"strings"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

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
	Harness       protocol.HarnessID      `json:"harness"`
	ModelKey      string                  `json:"modelKey"`
	RouteID       string                  `json:"routeId"`
	Effort        protocol.EffortLevel    `json:"effort"`
	// AgentModel is the crew's model; nil = the same as the orchestrator.
	AgentModel *workstreamAgentModel `json:"agentModel"`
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
		if runOn == "target" && isCloudTargetID(targetID) {
			writeError(w, http.StatusBadRequest, "validation_error", "runOn target requires a device target")
			return "", "", false
		}
		if !s.callerMayAccessTarget(r, targetID) {
			writeError(w, http.StatusNotFound, "not_found", "target not found")
			return "", "", false
		}
		return targetID, machineID, true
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
