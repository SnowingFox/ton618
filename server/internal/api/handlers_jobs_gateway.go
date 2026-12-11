package api

import (
	"errors"
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

func (s *Server) handleListJobs(w http.ResponseWriter, r *http.Request) {
	if s.jobs == nil {
		writeJSON(w, http.StatusOK, []protocol.BackgroundJob{})
		return
	}
	writeJSON(w, http.StatusOK, s.jobs.List())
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

func (s *Server) handleProvisionCloudDevbox(w http.ResponseWriter, r *http.Request) {
	if s.jobs == nil {
		writeError(w, http.StatusServiceUnavailable, "jobs_unavailable", "background job manager is not configured")
		return
	}
	var in struct {
		Name    string `json:"name"`
		Image   string `json:"image"`
		RepoURL string `json:"repoUrl"`
		Branch  string `json:"branch"`
	}
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}

	job, err := s.jobs.StartCloudDevboxProvision(r.Context(), in.Name, in.Image, in.RepoURL, in.Branch)
	if err != nil {
		if strings.Contains(err.Error(), "no online host node") {
			writeError(w, http.StatusServiceUnavailable, "node_unavailable", err.Error())
			return
		}
		writeError(w, http.StatusInternalServerError, "provision_failed", err.Error())
		return
	}
	writeJSON(w, http.StatusAccepted, job)
}

func (s *Server) handleGatewayStatus(w http.ResponseWriter, r *http.Request) {
	if s.gateway == nil {
		writeJSON(w, http.StatusOK, protocol.GatewayRelayStatus{
			Mode:              "relay",
			DaemonOnline:      false,
			MagpieReachable:   false,
			RelayBaseURL:      "",
			OfficialAvailable: false,
		})
		return
	}
	writeJSON(w, http.StatusOK, s.gateway.Status(r.Context()))
}
