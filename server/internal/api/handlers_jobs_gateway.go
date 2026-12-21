package api

import (
	"errors"
	"github.com/SnowingFox/ton618/server/internal/gateway"
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

func (s *Server) handleListJobs(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.visibleJobs(r))
}

func (s *Server) visibleJobs(r *http.Request) []protocol.BackgroundJob {
	if s.jobs == nil {
		return []protocol.BackgroundJob{}
	}
	// Jobs run on targets; list only those on targets the caller may use (TON-104).
	all := s.jobs.List()
	out := make([]protocol.BackgroundJob, 0, len(all))
	allowed := map[string]bool{}
	for _, j := range all {
		tid := strings.TrimSpace(j.TargetID)
		ok, seen := allowed[tid]
		if !seen {
			ok = false
			if tid != "" && s.db != nil {
				if tgt, err := s.db.GetTarget(r.Context(), tid); err == nil {
					ok = s.canAccessTarget(r.Context(), auth.FromContext(r.Context()), tgt)
				}
			} else if s.db == nil {
				ok = true
			}
			allowed[tid] = ok
		}
		if ok {
			out = append(out, j)
		}
	}
	return out
}

func (s *Server) handleInstallTargetHarness(w http.ResponseWriter, r *http.Request) {
	if s.jobs == nil {
		writeError(w, http.StatusServiceUnavailable, "jobs_unavailable", "background job manager is not configured")
		return
	}
	targetID := strings.TrimSpace(chi.URLParam(r, "id"))
	harnessID := protocol.HarnessID(strings.TrimSpace(chi.URLParam(r, "harness")))
	if targetID == "" || harnessID == "" {
		writeError(w, http.StatusBadRequest, "validation_error", "target id and harness are required")
		return
	}

	job, err := s.jobs.StartHarnessInstall(r.Context(), targetID, harnessID)
	if err != nil {
		switch {
		case errors.Is(err, db.ErrNotFound):
			writeError(w, http.StatusNotFound, "not_found", "target not found")
		case strings.Contains(err.Error(), "unsupported harness"):
			writeError(w, http.StatusBadRequest, "unsupported_harness", err.Error())
		case strings.Contains(err.Error(), "offline"):
			writeError(w, http.StatusServiceUnavailable, "node_unavailable", err.Error())
		default:
			writeError(w, http.StatusInternalServerError, "install_start_failed", err.Error())
		}
		return
	}
	writeJSON(w, http.StatusAccepted, job)
}

func (s *Server) handleGatewayStatus(w http.ResponseWriter, r *http.Request) {
	st := protocol.GatewayRelayStatus{Mode: "relay"}
	if s.gateway != nil {
		st = s.gateway.StatusFor(r.Context(), s.callerWorkspaceID(r), s.callerUserID(r))
	}
	s.fillOfficialStatus(&st)
	writeJSON(w, http.StatusOK, st)
}

// fillOfficialStatus sets whether the official model gateway (W4) is configured and can serve
// requests, and why not.
func (s *Server) fillOfficialStatus(st *protocol.GatewayRelayStatus) {
	if s.officialOff() {
		st.OfficialAvailable, st.OfficialConfigured, st.OfficialReason, st.OfficialOff = false, false, "", true
		return
	}
	if s.modelGateway == nil {
		st.OfficialAvailable, st.OfficialConfigured, st.OfficialReason = false, false, gateway.OfficialReasonNotConfigured
		return
	}
	ok, reason := s.modelGateway.OfficialStatus("")
	st.OfficialAvailable, st.OfficialConfigured, st.OfficialReason = ok, s.modelGateway.OfficialConfigured(), reason
}

// officialAvailable reports whether the official model gateway (W4) can serve requests.
func (s *Server) officialAvailable() bool {
	return s.modelGateway != nil && s.modelGateway.OfficialAvailable()
}
