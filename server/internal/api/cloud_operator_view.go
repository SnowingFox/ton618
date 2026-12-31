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
// sizes, states, costs and what went wrong there. Which thread it is they read only when they can open that thread, and
// which project only as one of its workspace.

// operatorSees says for each of the rows whether the caller sees all of it: as a person who can open its thread or, for a
// build and a disk without a thread, who belongs to its workspace.
func (s *Server) operatorSees(r *http.Request, rows ...db.CloudSandboxRow) (func(db.CloudSandboxRow) bool, error) {
	p := auth.FromContext(r.Context())
	var named map[string]billing.ReportThread
	member := map[string]bool{}
	var others map[string][]db.CloudMember // what is on a shared disk can name files of each of them (TON-430)
	if threads := s.threadsForReader(r); threads != nil {
		ids := make([]string, 0, len(rows))
		var err error
		if others, err = s.db.MembersOfCloudSandboxes(r.Context(), rowIDs(rows)); err != nil {
			return nil, err
		}
		for _, all := range others {
			for _, m := range all {
				ids = append(ids, m.ThreadID)
			}
		}
		for _, row := range rows {
			if row.ThreadID != "" {
				ids = append(ids, row.ThreadID)
				continue
			}
			if _, asked := member[row.WorkspaceID]; !asked && row.WorkspaceID != "" {
				yes, err := s.db.IsWorkspaceMember(r.Context(), row.WorkspaceID, s.principalUserID(p))
				if err != nil {
					return nil, err
				}
				member[row.WorkspaceID] = yes
			}
		}
		if named, err = threads(r.Context(), ids); err != nil {
			return nil, err
		}
	}
	return func(row db.CloudSandboxRow) bool {
		_, sees := named[row.ThreadID]
		if row.ThreadID == "" {
			sees = member[row.WorkspaceID]
		}
		for _, m := range others[row.ID] {
			_, opens := named[m.ThreadID]
			sees = sees && opens
		}
		return sees && s.maySeeOnly(p, row.ProjectOnlyUserID)
	}, nil
}

// withoutSnapshot takes the names of snapshots out of a text: they are made from the repository and the branch.
func withoutSnapshot(text string, refs ...string) string {
	for _, ref := range refs {
		if ref != "" {
			text = strings.ReplaceAll(text, ref, "the snapshot")
		}
	}
	return text
}

// operatorView is a sandbox as an operator sees it. all is operatorSees.
func (s *Server) operatorView(p auth.Principal, row db.CloudSandboxRow, all bool) protocol.CloudSandbox {
	v := s.cloud.View(row)
	switch {
	case !s.maySeeOnly(p, row.ProjectOnlyUserID):
		return hiddenSandbox(v)
	case all && s.ownsSandbox(p, row.OwnerUserID):
		return v
	case all:
		return withoutWork(v)
	}
	out := managedSandbox(v)
	out.ProjectName = ""
	out.Provider, out.ProviderRef, out.ServiceID, out.ServiceProblem, out.Region = v.Provider, v.ProviderRef, v.ServiceID, v.ServiceProblem, v.Region
	out.RequestID, out.Template, out.StartedFrom, out.Attempts = v.RequestID, v.Template, v.StartedFrom, v.Attempts
	if v.StartedFrom == "snapshot" {
		out.Template = "" // the provider calls it by the snapshot's name
	}
	out.PauseMode, out.PauseError, out.AgentConnected = v.PauseMode, v.PauseError, v.AgentConnected
	if v.State == protocol.CloudSandboxFailed {
		out.Error = withoutSnapshot(v.Error, row.SnapshotRef) // why it never started. Later errors are about the work, and can name files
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

// operatorEvent is an event of row for an operator who doesn't see all of it.
func operatorEvent(row db.CloudSandboxRow, e db.CloudEventRow) protocol.CloudSandboxEvent {
	out := sandbox.EventView(e)
	out.TurnID, out.Data = "", nil
	if aboutTheService[e.Type] {
		ref, _ := e.Data["snapshot_ref"].(string) // the row has none any more when that snapshot was missing
		out.Data = map[string]any{}
		for k, v := range e.Data {
			if text, ok := v.(string); ok {
				v = withoutSnapshot(text, row.SnapshotRef, ref)
			}
			if k != "snapshot_ref" {
				out.Data[k] = v
			}
		}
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
	p := auth.FromContext(r.Context())
	s.writeSandboxPage(w, r, f, func(rows []db.CloudSandboxRow) (func(db.CloudSandboxRow) (protocol.CloudSandbox, bool), error) {
		all, err := s.operatorSees(r, rows...)
		if err != nil {
			return nil, err
		}
		shared, err := s.sharedThreads(r.Context(), rows, s.operatorOpens(r))
		return func(row db.CloudSandboxRow) (protocol.CloudSandbox, bool) {
			if matchTells(f, row, s.maySeeOnly(p, row.ProjectOnlyUserID), all(row)) {
				return protocol.CloudSandbox{}, false
			}
			v := s.operatorView(p, row, all(row))
			v.CloudSharedThreads = shared[row.ID]
			return v, true
		}, err
	})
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
	shared, err := s.sharedThreads(r.Context(), []db.CloudSandboxRow{row}, s.operatorOpens(r))
	if err != nil {
		handleDBError(w, err, "could not read the sandbox")
		return
	}
	p := auth.FromContext(r.Context())
	view := s.operatorView(p, row, all(row))
	view.CloudSharedThreads = shared[row.ID]
	out := protocol.CloudSandboxDetail{Sandbox: view, Events: []protocol.CloudSandboxEvent{}, CanManage: true,
		Provider: s.cloud.ProviderInfoFor(row.ServiceID)}
	if !s.maySeeOnly(p, row.ProjectOnlyUserID) {
		writeJSON(w, http.StatusOK, out)
		return
	}
	if all(row) {
		out.Sandbox.SetupSteps = s.cloud.PrebuildSteps(r.Context(), row)
	}
	if events, _, err := s.db.NewestCloudSandboxEvents(r.Context(), row.ID, 0, 200); err == nil {
		for _, e := range events {
			if all(row) {
				out.Events = append(out.Events, eventView(e, s.ownsSandbox(p, row.OwnerUserID)))
			} else {
				out.Events = append(out.Events, operatorEvent(row, e))
			}
		}
		s.numberTurns(r.Context(), out.Events)
	}
	writeJSON(w, http.StatusOK, out)
}
