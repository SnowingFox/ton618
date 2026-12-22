package api

import (
	"net/http"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// stateOnly strips what a thread viewer who is not the owner may not see. That the work is not saved, and until
// when it is kept, matters to everybody who writes in the thread. The reason can name files.
func stateOnly(v protocol.CloudSandbox) protocol.CloudSandbox {
	out := protocol.CloudSandbox{ID: v.ID, Kind: v.Kind, ThreadID: v.ThreadID, Thread: v.Thread, State: v.State, Display: v.Display,
		Busy: v.Busy, StartedFrom: v.StartedFrom, ProviderLabel: v.ProviderLabel, ServiceName: v.ServiceName, Size: v.Size,
		RequestID: v.RequestID, Unavailable: v.Unavailable, RequestedAt: v.RequestedAt, StartedAt: v.StartedAt, EndedAt: v.EndedAt,
		EndReason: v.EndReason, ExpiresAt: v.ExpiresAt, PausedAt: v.PausedAt,
		Used: v.Used, KeepUntil: v.KeepUntil, WorkLost: v.WorkLost, SavedAt: v.SavedAt}
	if v.StateReason == protocol.CloudStateNotPushed {
		out.StateReason = v.StateReason
	}
	return out
}

// GET /api/admin/cloud/kept: sandboxes that can't be paused, and those without a live record.
func (s *Server) handleAdminCloudKept(w http.ResponseWriter, r *http.Request) {
	if !s.requireCloudOperator(w, r) {
		return
	}
	out, err := s.cloud.KeptOverview(r.Context())
	if err != nil {
		handleDBError(w, err, "could not list sandboxes")
		return
	}
	writeJSON(w, http.StatusOK, out)
}
