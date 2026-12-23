package api

import (
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/billing"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/sandbox"
)

// What the server's operator reads about sandboxes (/api/admin/cloud, TON-446). They run the service, so they get its ids,
// sizes, states, costs and what went wrong there. Which thread it is they read only when they can open that thread.

// operatorSees says for each of the rows whether the caller sees all of it.
func (s *Server) operatorSees(r *http.Request, rows ...db.CloudSandboxRow) (func(db.CloudSandboxRow) bool, error) {
	var named map[string]billing.ReportThread
	if threads := s.threadsForReader(r); threads != nil {
		ids := make([]string, 0, len(rows))
		for _, row := range rows {
			if row.ThreadID != "" {
				ids = append(ids, row.ThreadID)
			}
		}
		var err error
		if named, err = threads(r.Context(), ids); err != nil {
			return nil, err
		}
	}
	p := auth.FromContext(r.Context())
	return func(row db.CloudSandboxRow) bool {
		_, opens := named[row.ThreadID]
		return s.maySeeOnly(p, row.ProjectOnlyUserID) && (row.ThreadID == "" || opens)
	}, nil
}

// operatorView is a sandbox as an operator sees it. all is operatorSees.
func (s *Server) operatorView(p auth.Principal, row db.CloudSandboxRow, all bool) protocol.CloudSandbox {
	v := s.cloud.View(row)
	switch {
	case !s.maySeeOnly(p, row.ProjectOnlyUserID):
		return hiddenSandbox(v)
	case all:
		return v
	}
	out := managedSandbox(v)
	out.ProjectName = ""
	out.Provider, out.ProviderRef, out.ServiceID, out.ServiceProblem, out.Region = v.Provider, v.ProviderRef, v.ServiceID, v.ServiceProblem, v.Region
	out.RequestID, out.Template, out.StartedFrom, out.Attempts = v.RequestID, v.Template, v.StartedFrom, v.Attempts
	out.PauseMode, out.PauseError, out.AgentConnected = v.PauseMode, v.PauseError, v.AgentConnected
	if v.State == protocol.CloudSandboxFailed {
		out.Error = v.Error // why it never started. Later errors are about the work, and can name files
	}
	return out
}

// aboutTheService are the events whose data comes from the provider or this server, never from the work in the sandbox.
var aboutTheService = map[string]bool{
	protocol.CloudEventRequested: true, protocol.CloudEventAdmissionRefused: true, protocol.CloudEventCreating: true, protocol.CloudEventCreated: true,
	protocol.CloudEventCreateFailed: true, protocol.CloudEventCreateAttemptFailed: true, protocol.CloudEventAgentConnected: true,
	protocol.CloudEventAgentDisconnected: true, protocol.CloudEventPaused: true, protocol.CloudEventPauseRefused: true, protocol.CloudEventResumed: true,
	protocol.CloudEventKilling: true, protocol.CloudEventKilled: true, protocol.CloudEventExtended: true,
	protocol.CloudEventUnavailable: true, protocol.CloudEventAvailable: true,
}

// operatorEvent is an event of a sandbox whose thread the operator can't open.
func operatorEvent(e db.CloudEventRow) protocol.CloudSandboxEvent {
	out := sandbox.EventView(e)
	out.TurnID = ""
	if !aboutTheService[e.Type] {
		out.Data = nil
	}
	return out
}

// GET /api/admin/cloud/sandboxes: of every workspace, or of ?workspaceId=.
func (s *Server) handleAdminCloudSandboxes(w http.ResponseWriter, r *http.Request) {
	if !s.requireCloudOperator(w, r) {
		return
	}
	f, ok := cloudFilterFrom(w, r)
	if !ok {
		return
	}
	f.WorkspaceID = strings.TrimSpace(r.URL.Query().Get("workspaceId")) // "" = every workspace
	rows, next, err := s.db.ListCloudSandboxes(r.Context(), f)
	if err != nil {
		handleDBError(w, err, "could not list sandboxes")
		return
	}
	all, err := s.operatorSees(r, rows...)
	if err != nil {
		handleDBError(w, err, "could not list sandboxes")
		return
	}
	p := auth.FromContext(r.Context())
	out := protocol.CloudSandboxPage{Sandboxes: make([]protocol.CloudSandbox, 0, len(rows)), Next: next}
	for _, row := range rows {
		if !matchTells(f, row, s.maySeeOnly(p, row.ProjectOnlyUserID), all(row)) {
			out.Sandboxes = append(out.Sandboxes, s.operatorView(p, row, all(row)))
		}
	}
	if len(out.Sandboxes) == 0 {
		out.Next = ""
	}
	writeJSON(w, http.StatusOK, out)
}

// GET /api/admin/cloud/sandboxes/{id}
func (s *Server) handleAdminCloudSandbox(w http.ResponseWriter, r *http.Request) {
	if !s.requireCloudOperator(w, r) {
		return
	}
	row, err := s.db.GetCloudSandbox(r.Context(), strings.TrimSpace(chi.URLParam(r, "id")))
	if err != nil {
		writeError(w, http.StatusNotFound, "not_found", "sandbox not found")
		return
	}
	all, err := s.operatorSees(r, row)
	if err != nil {
		handleDBError(w, err, "could not read the sandbox")
		return
	}
	p := auth.FromContext(r.Context())
	out := protocol.CloudSandboxDetail{Sandbox: s.operatorView(p, row, all(row)), Events: []protocol.CloudSandboxEvent{}, CanManage: true,
		Provider: s.cloud.ProviderInfoFor(row.ServiceID)}
	if !s.maySeeOnly(p, row.ProjectOnlyUserID) {
		writeJSON(w, http.StatusOK, out)
		return
	}
	out.Sandbox.SetupSteps = s.cloud.PrebuildSteps(r.Context(), row)
	view := sandbox.EventView
	if !all(row) {
		view = operatorEvent
	}
	if events, err := s.db.ListCloudSandboxEvents(r.Context(), row.ID, 0, 200); err == nil {
		for _, e := range events {
			out.Events = append(out.Events, view(e))
		}
	}
	writeJSON(w, http.StatusOK, out)
}
