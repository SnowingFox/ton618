package api

import (
	"net/http"
	"strings"

	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/go-chi/chi/v5"
)

// GET /api/projects/{id}/cloud-snapshots/{snapshotId}/log
func (s *Server) handleCloudSnapshotLog(w http.ResponseWriter, r *http.Request) {
	proj, ok := s.loadAccessibleProject(w, r, chi.URLParam(r, "id"))
	if !ok {
		return
	}
	snap, err := s.db.GetCloudSnapshot(r.Context(), strings.TrimSpace(chi.URLParam(r, "snapshotId")))
	if err != nil || snap.ProjectID != proj.ID || snap.Repo != protocol.NormalizeRepoRemote(proj.RepoURL) {
		writeError(w, http.StatusNotFound, "not_found", "snapshot not found")
		return
	}
	if !s.readsRepository(w, r, proj) {
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"log": snap.BuildLog})
}
