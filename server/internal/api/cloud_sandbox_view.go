package api

import (
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/sandbox"
)

// sandboxView is a sandbox as p may see it. An admin sees that one of somebody's own project runs
// and can stop it, but not which project or thread it is.
func (s *Server) sandboxView(p auth.Principal, row db.CloudSandboxRow, full bool) protocol.CloudSandbox {
	v := s.cloud.View(row)
	switch {
	case !s.maySeeOnly(p, row.ProjectOnlyUserID):
		return hiddenSandbox(v)
	case !full:
		return stateOnly(v)
	}
	return v
}

// hiddenSandbox is all that others learn about a sandbox of somebody's own project: that it runs, how
// big it is and since when. Its id is what stops it.
func hiddenSandbox(v protocol.CloudSandbox) protocol.CloudSandbox {
	return protocol.CloudSandbox{ID: v.ID, Kind: v.Kind, State: v.State, Display: v.Display, Busy: v.Busy, Size: v.Size, ProviderLabel: v.ProviderLabel,
		ServiceName: v.ServiceName, Unavailable: v.Unavailable, RequestedAt: v.RequestedAt, StartedAt: v.StartedAt, PausedAt: v.PausedAt,
		ExpiresAt: v.ExpiresAt, EndedAt: v.EndedAt, EndReason: v.EndReason}
}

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

// POST /api/cloud/sandboxes/{id}/warned: the app shows its person that work in their sandbox is not saved. Only after
// that, and three days, may such work end at its date (TON-362). Somebody else's look is no warning.
func (s *Server) handleCloudWarned(w http.ResponseWriter, r *http.Request) {
	row, c, ok, _, _ := s.loadCloudSandbox(w, r)
	if !ok {
		return
	}
	if c.p.Kind == auth.PrincipalTurn || (row.OwnerUserID != "" && row.OwnerUserID != c.userID) {
		writeError(w, http.StatusForbidden, "forbidden", "only the sandbox's owner can confirm that")
		return
	}
	if err := s.cloud.PersonWarned(r.Context(), row.ID); err != nil {
		handleDBError(w, err, "could not record it")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// GET /api/admin/cloud/kept: sandboxes that need an operator.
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

// POST /api/admin/cloud/sandboxes/{id}/end {ref, use}: an operator ends a disk that no thread uses any more. Like
// everybody, they decide about exactly the disk and use they saw.
func (s *Server) handleAdminCloudEnd(w http.ResponseWriter, r *http.Request) {
	if !s.requireCloudOperator(w, r) {
		return
	}
	var seen protocol.CloudDiskUse
	if err := decodeJSON(r, &seen); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	id := strings.TrimSpace(chi.URLParam(r, "id"))
	row, err := s.db.GetCloudSandbox(r.Context(), id)
	if err != nil || !row.Spare {
		writeError(w, http.StatusNotFound, "not_found", "no such sandbox without a thread")
		return
	}
	out, err := s.cloud.Kill(r.Context(), id, sandbox.Seen{Disk: db.CloudDiskUse{Ref: seen.Ref, Use: seen.Use}, NoSave: true},
		sandbox.Actor{Kind: protocol.CloudActorUser, ID: s.callerUserID(r)}, protocol.CloudEndAdmin)
	if err != nil {
		writeCloudActionError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, s.cloud.View(out))
}
