package api

import (
	"net/http"
	"os"
	"time"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	status := "ok"
	ok := true
	if s.db != nil {
		if err := s.db.Ping(r.Context()); err != nil {
			status = "degraded"
			ok = false
		}
	}
	payload := map[string]any{
		"ok":      ok,
		"status":  status,
		"version": ServerVersion,
		"pid":     os.Getpid(),
		"time":    time.Now().UTC().Format(time.RFC3339Nano),
	}
	if s.healthMetaFn != nil {
		for k, v := range s.healthMetaFn() {
			payload[k] = v
		}
	}
	writeJSON(w, http.StatusOK, payload)
}

func (s *Server) handleReload(w http.ResponseWriter, r *http.Request) {
	if s.cfg.AuthMode != "" && s.cfg.AuthMode != "local" {
		writeError(w, http.StatusForbidden, "forbidden", "hot reload endpoint is only enabled in local mode")
		return
	}
	if s.reloadFn == nil {
		writeError(w, http.StatusNotImplemented, "reload_unavailable", "hot reload is not configured for this server instance")
		return
	}
	res, err := s.reloadFn(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "reload_failed", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":            true,
		"oldPid":        res.OldPID,
		"newPid":        res.NewPID,
		"drainingTurns": res.DrainingTurns,
	})
}

func (s *Server) handleBootstrap(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()

	ws, err := s.db.GetWorkspace(ctx, s.workspaceID)
	if err != nil {
		handleDBError(w, err, "workspace not found")
		return
	}
	user, err := s.db.GetUser(ctx, s.userID)
	if err != nil {
		handleDBError(w, err, "user not found")
		return
	}
	prefs, err := s.db.GetUserPreferences(ctx, s.userID)
	if err != nil {
		handleDBError(w, err, "preferences not found")
		return
	}

	nodes := s.mergedNodes(ctx)
	targets, err := s.db.ListTargets(ctx, s.workspaceID)
	if err != nil {
		handleDBError(w, err, "list targets failed")
		return
	}
	projects, err := s.db.ListProjects(ctx, s.workspaceID, false)
	if err != nil {
		handleDBError(w, err, "list projects failed")
		return
	}
	providers, err := s.db.ListProviderConfigs(ctx, s.workspaceID)
	if err != nil {
		handleDBError(w, err, "list providers failed")
		return
	}

	models := []protocol.ModelCatalogEntry{}
	if disc := s.getOrDiscover(ctx, "", "", false); disc != nil && disc.Models != nil {
		models = disc.Models
	}

	quotas, err := s.db.ListQuotas(ctx, s.workspaceID)
	if err != nil {
		quotas = []protocol.QuotaStatus{}
	}

	captains := []protocol.CaptainCard{}
	if summary, err := s.BuildFleetSummary(ctx, s.workspaceID); err == nil && summary != nil && summary.Captains != nil {
		captains = summary.Captains
	}

	jobList := []protocol.BackgroundJob{}
	if s.jobs != nil {
		jobList = s.jobs.List()
	}

	var gwStatus *protocol.GatewayRelayStatus
	if s.gateway != nil {
		st := s.gateway.Status(ctx)
		st.OfficialAvailable = s.officialAvailable()
		gwStatus = &st
	} else {
		gwStatus = &protocol.GatewayRelayStatus{
			Mode:              "relay",
			DaemonOnline:      false,
			MagpieReachable:   false,
			OfficialAvailable: false,
		}
	}

	writeJSON(w, http.StatusOK, protocol.BootstrapResponse{
		Version:       ServerVersion,
		AuthMode:      s.cfg.AuthMode,
		User:          user,
		Workspace:     ws,
		Nodes:         nodes,
		Targets:       targets,
		Projects:      projects,
		Providers:     providers,
		Models:        models,
		Quotas:        quotas,
		Preferences:   prefs,
		Captains:      captains,
		Jobs:          jobList,
		GatewayStatus: gwStatus,
	})
}
