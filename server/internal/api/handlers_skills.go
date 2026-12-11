package api

import (
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5"

	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/target"
)

func (s *Server) handleListTargetSkills(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(chi.URLParam(r, "id"))
	tgtCfg, err := s.db.GetTarget(r.Context(), id)
	if err != nil {
		handleDBError(w, err, "target not found")
		return
	}
	if tgtCfg.MachineID != "" && s.machineAsleep(r.Context(), tgtCfg.ID) {
		writeMachineAsleep(w)
		return
	}
	rt, ok := s.resolveNodeRuntime(tgtCfg.NodeID)
	if !ok {
		writeError(w, http.StatusServiceUnavailable, "node_offline", "host node is offline")
		return
	}
	execTarget, err := rt.Target(tgtCfg)
	if err != nil {
		writeError(w, http.StatusBadRequest, "target_error", err.Error())
		return
	}

	cwd := strings.TrimSpace(r.URL.Query().Get("cwd"))
	if cwd == "" {
		cwd = tgtCfg.DefaultCwd
	}
	harnessID := protocol.HarnessID(strings.TrimSpace(r.URL.Query().Get("harness")))

	skills, err := target.DiscoverSkills(r.Context(), execTarget, cwd, harnessID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "list_skills_failed", err.Error())
		return
	}
	if skills == nil {
		skills = []protocol.SkillEntry{}
	}

	if q := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("q"))); q != "" {
		filtered := make([]protocol.SkillEntry, 0, len(skills))
		for _, sk := range skills {
			if strings.Contains(strings.ToLower(sk.Name), q) ||
				strings.Contains(strings.ToLower(sk.Description), q) {
				filtered = append(filtered, sk)
			}
		}
		skills = filtered
	}

	writeJSON(w, http.StatusOK, skills)
}
