package api

import (
	"net/http"
	"os"
	"time"

	"github.com/SnowingFox/ton618/server/internal/auth"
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
	storageRes, hasStorage := s.checkStorageHealth(r.Context(), false)
	if hasStorage && !storageRes.OK {
		status = "degraded"
		ok = false
	}
	payload := map[string]any{
		"ok":      ok,
		"status":  status,
		"version": ServerVersion,
		"pid":     os.Getpid(),
		"time":    time.Now().UTC().Format(time.RFC3339Nano),
	}
	if hasStorage {
		payload["storage"] = sanitizePublicStorageHealth(storageRes)
	}
	if ServerRevision != "" {
		payload["revision"] = ServerRevision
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
	wsID := s.callerWorkspaceID(r)
	uid := s.callerUserID(r)

	ws, err := s.db.GetWorkspace(ctx, wsID)
	if err != nil {
		handleDBError(w, err, "workspace not found")
		return
	}
	user, err := s.db.GetUser(ctx, uid)
	if err != nil {
		handleDBError(w, err, "user not found")
		return
	}
	prefs, err := s.db.GetUserPreferences(ctx, uid)
	if err != nil {
		handleDBError(w, err, "preferences not found")
		return
	}

	nodes := s.mergedNodesForRequest(r)
	targets, err := s.db.ListTargets(ctx, wsID)
	if err != nil {
		handleDBError(w, err, "list targets failed")
		return
	}
	projects, err := s.db.ListProjects(ctx, wsID, false)
	if err != nil {
		handleDBError(w, err, "list projects failed")
		return
	}
	// The sidebar and composer read projects from bootstrap first: same per-caller locations.
	projects = s.withProjectLocations(r, s.visibleProjects(auth.FromContext(ctx), projects))
	providers, err := s.db.ListProviderConfigsForUser(ctx, wsID, uid)
	if err != nil {
		handleDBError(w, err, "list providers failed")
		return
	}

	models := []protocol.ModelCatalogEntry{}
	if disc := s.getOrDiscoverForCaller(ctx, wsID, uid, "", "", false); disc != nil && disc.Models != nil {
		models = disc.Models
	}

	quotas, err := s.db.ListQuotas(ctx, wsID)
	if err != nil {
		quotas = []protocol.QuotaStatus{}
	}

	captains := []protocol.CaptainCard{}
	if summary, err := s.BuildFleetSummaryForViewer(ctx, wsID, uid); err == nil && summary != nil && summary.Captains != nil {
		captains = summary.Captains
	}

	var gwStatus *protocol.GatewayRelayStatus
	if s.gateway != nil {
		st := s.gateway.StatusFor(ctx, wsID, uid)
		gwStatus = &st
	} else {
		gwStatus = &protocol.GatewayRelayStatus{
			Mode:              "relay",
			DaemonOnline:      false,
			MagpieReachable:   false,
			OfficialAvailable: false,
		}
	}
	s.fillOfficialStatus(gwStatus)

	writeJSON(w, http.StatusOK, protocol.BootstrapResponse{
		Version:       ServerVersion,
		AuthMode:      s.cfg.AuthMode,
		User:          user,
		Workspace:     ws,
		Nodes:         nodes,
		Targets:       s.visibleTargets(ctx, auth.FromContext(ctx), targets),
		Projects:      projects,
		Providers:     providers,
		Models:        models,
		Quotas:        s.filterQuotasForCaller(ctx, wsID, uid, quotas),
		Preferences:   s.preferencesWithoutOfficial(prefs),
		Captains:      captains,
		Jobs:          s.visibleJobs(r),
		GatewayStatus: gwStatus,
		CodeProvider:  s.codeProvider(),
		Billing:       s.billingMode(ctx, wsID),
	})
}
