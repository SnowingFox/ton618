package api

import (
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

func (s *Server) handleGetPreferences(w http.ResponseWriter, r *http.Request) {
	prefs, err := s.db.GetUserPreferences(r.Context(), s.callerUserID(r))
	if err != nil {
		handleDBError(w, err, "preferences not found")
		return
	}
	writeJSON(w, http.StatusOK, s.preferencesWithoutOfficial(prefs))
}

func (s *Server) handleUpdatePreferences(w http.ResponseWriter, r *http.Request) {
	var patch db.UserPreferencesPatch
	if err := decodeJSON(r, &patch); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	if patch.DefaultRouteID != nil || patch.DefaultModelKey != nil {
		var rid, mk string
		if patch.DefaultRouteID != nil {
			rid = *patch.DefaultRouteID
		}
		if patch.DefaultModelKey != nil {
			mk = *patch.DefaultModelKey
		}
		if !s.refuseForeignPersonalRoute(w, r, s.callerWorkspaceID(r), rid) || !s.refuseOfficialOff(w, rid, mk) {
			return
		}
	}
	updated, err := s.db.PatchUserPreferences(r.Context(), s.callerUserID(r), patch)
	if err != nil {
		handleDBError(w, err, "preferences not found")
		return
	}
	writeJSON(w, http.StatusOK, s.preferencesWithoutOfficial(updated))
}

func (s *Server) handleListMCPServers(w http.ResponseWriter, r *http.Request) {
	projectID := strings.TrimSpace(r.URL.Query().Get("projectId"))
	items, err := s.db.ListMCPServersForUser(r.Context(), s.callerWorkspaceID(r), s.callerUserID(r), projectID)
	if err != nil {
		handleDBError(w, err, "list mcp servers failed")
		return
	}
	writeJSON(w, http.StatusOK, items)
}

func (s *Server) handleCreateMCPServer(w http.ResponseWriter, r *http.Request) {
	var in struct {
		ProjectID string            `json:"projectId"`
		Name      string            `json:"name"`
		Transport string            `json:"transport"`
		Scope     string            `json:"scope"`
		Command   string            `json:"command"`
		Args      []string          `json:"args"`
		Env       map[string]string `json:"env"`
		URL       string            `json:"url"`
		Headers   map[string]string `json:"headers"`
		Enabled   *bool             `json:"enabled"`
	}
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	if strings.TrimSpace(in.Name) == "" {
		writeError(w, http.StatusBadRequest, "validation_error", "name is required")
		return
	}
	if protocol.HasMaskedSecret(in.Env) || protocol.HasMaskedSecret(in.Headers) {
		writeError(w, http.StatusBadRequest, "validation_error", "env and header values are hidden once saved; type each value again")
		return
	}
	enabled := true
	if in.Enabled != nil {
		enabled = *in.Enabled
	}
	if !s.projectAccessibleBy(r, in.ProjectID) {
		writeError(w, http.StatusNotFound, "not_found", "project not found")
		return
	}
	// TON-126: a workspace or project server runs its command in every member's turns, so only
	// admins add one. A member's request without a scope gets a personal server.
	scope, owner, ok := s.mcpScopeForCaller(w, r, in.Scope, in.ProjectID)
	if !ok {
		return
	}

	created, err := s.db.CreateMCPServer(r.Context(), protocol.MCPServer{
		WorkspaceID: s.callerWorkspaceID(r),
		OwnerUserID: owner,
		ProjectID:   strings.TrimSpace(in.ProjectID),
		Name:        strings.TrimSpace(in.Name),
		Transport:   strings.TrimSpace(in.Transport),
		Scope:       scope,
		Command:     strings.TrimSpace(in.Command),
		Args:        in.Args,
		Env:         in.Env,
		URL:         strings.TrimSpace(in.URL),
		Headers:     in.Headers,
		Enabled:     enabled,
	})
	if err != nil {
		handleDBError(w, err, "create mcp server failed")
		return
	}
	writeJSON(w, http.StatusCreated, created)
}

func (s *Server) handleDeleteMCPServer(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(chi.URLParam(r, "id"))
	existing, err := s.db.GetMCPServer(r.Context(), id)
	if err != nil || existing.WorkspaceID != s.callerWorkspaceID(r) || !s.projectAccessibleBy(r, existing.ProjectID) {
		writeError(w, http.StatusNotFound, "not_found", "mcp server not found")
		return
	}
	if isPersonalMCPServer(existing) {
		if existing.OwnerUserID != s.callerUserID(r) {
			writeError(w, http.StatusNotFound, "not_found", "mcp server not found")
			return
		}
	} else if !s.requireWorkspaceConfigAdmin(w, r) {
		return
	}
	if err := s.db.DeleteMCPServer(r.Context(), id); err != nil {
		handleDBError(w, err, "mcp server not found")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// isPersonalMCPServer reports whether m runs only in its owner's turns (ListMCPServersForUser
// shows a personal row without an owner to everyone, so that one counts as shared).
func isPersonalMCPServer(m protocol.MCPServer) bool {
	return (m.Scope == "personal" || m.Scope == "user") && m.OwnerUserID != ""
}

// mcpScopeForCaller normalizes the scope of a new MCP server: "personal"/"user" is the caller's
// own; "workspace"/"project" (shared with every member) needs an admin, 403 otherwise. An empty
// scope means shared for admins (project when projectID is set, as before) and personal for
// everyone else, so older clients keep working for members without creating shared config.
func (s *Server) mcpScopeForCaller(w http.ResponseWriter, r *http.Request, rawScope, projectID string) (scope, owner string, ok bool) {
	scope = strings.ToLower(strings.TrimSpace(rawScope))
	switch scope {
	case "personal", "user":
		return scope, s.callerUserID(r), true
	case "":
		if !s.canChangeWorkspaceConfig(auth.FromContext(r.Context())) {
			return "personal", s.callerUserID(r), true
		}
		if strings.TrimSpace(projectID) != "" {
			return "project", "", true
		}
		return "workspace", "", true
	case "workspace", "project":
		if !s.requireWorkspaceConfigAdmin(w, r) {
			return "", "", false
		}
		return scope, "", true
	}
	writeError(w, http.StatusBadRequest, "validation_error", "scope must be personal, workspace or project")
	return "", "", false
}

func (s *Server) handleGetUsage(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	rangeParam := strings.ToLower(strings.TrimSpace(q.Get("range")))
	rawFrom := strings.TrimSpace(q.Get("from"))
	rawTo := strings.TrimSpace(q.Get("to"))
	harnessFilter := strings.TrimSpace(q.Get("harness"))
	if strings.EqualFold(harnessFilter, "all") {
		harnessFilter = ""
	}

	limit := 50
	if rawLimit := strings.TrimSpace(q.Get("limit")); rawLimit != "" {
		if n, err := strconv.Atoi(rawLimit); err == nil && n > 0 {
			limit = n
		}
	}

	var fromTime, toTime *time.Time
	now := time.Now().UTC()

	if rawFrom != "" {
		t, err := parseUsageQueryTime(rawFrom, false)
		if err != nil {
			writeError(w, http.StatusBadRequest, "invalid_from", "from must be RFC3339 or YYYY-MM-DD")
			return
		}
		fromTime = &t
	}
	if rawTo != "" {
		t, err := parseUsageQueryTime(rawTo, true)
		if err != nil {
			writeError(w, http.StatusBadRequest, "invalid_to", "to must be RFC3339 or YYYY-MM-DD")
			return
		}
		toTime = &t
	}

	if fromTime == nil && toTime == nil {
		switch rangeParam {
		case "24h":
			t := now.Add(-24 * time.Hour)
			fromTime = &t
			toTime = &now
		case "7d":
			t := now.Add(-7 * 24 * time.Hour)
			fromTime = &t
			toTime = &now
		case "90d":
			t := now.Add(-90 * 24 * time.Hour)
			fromTime = &t
			toTime = &now
		case "all":
			// unbounded
		case "", "30d":
			rangeParam = "30d"
			t := now.Add(-30 * 24 * time.Hour)
			fromTime = &t
			toTime = &now
		default:
			rangeParam = "30d"
			t := now.Add(-30 * 24 * time.Hour)
			fromTime = &t
			toTime = &now
		}
	} else if rangeParam == "" {
		rangeParam = "custom"
	}

	analytics, err := s.db.QueryUsageAnalyticsForUser(r.Context(), s.callerWorkspaceID(r), s.callerUserID(r), fromTime, toTime, harnessFilter, strings.TrimSpace(q.Get("member")), limit)
	if err != nil {
		handleDBError(w, err, "query usage analytics failed")
		return
	}
	// All of them, also when only the turns of one are asked for: it is what a reader chooses from.
	if analytics.ByMember, err = s.db.UsageByMember(r.Context(), s.callerWorkspaceID(r), s.callerUserID(r), fromTime, toTime, harnessFilter); err != nil {
		handleDBError(w, err, "query usage analytics failed")
		return
	}
	if analytics.Turns, err = s.turnsForReader(r, analytics.Turns); err != nil {
		handleDBError(w, err, "query usage analytics failed")
		return
	}
	analytics.Range = rangeParam
	writeJSON(w, http.StatusOK, analytics)
}

func parseUsageQueryTime(raw string, endOfDay bool) (time.Time, error) {
	if t, err := time.Parse(time.RFC3339Nano, raw); err == nil {
		return t.UTC(), nil
	}
	if t, err := time.Parse(time.RFC3339, raw); err == nil {
		return t.UTC(), nil
	}
	if t, err := time.Parse("2006-01-02", raw); err == nil {
		t = t.UTC()
		if endOfDay {
			t = t.Add(24 * time.Hour) // the end itself is not counted
		}
		return t, nil
	}
	return time.Time{}, strconv.ErrSyntax
}
