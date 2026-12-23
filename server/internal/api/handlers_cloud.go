package api

import (
	"context"
	"errors"
	"maps"
	"net/http"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/sandbox"
	"github.com/SnowingFox/ton618/server/internal/selfupdate"
)

// Cloud sandboxes API (TON-203, docs/cloud/CONTRACT.md "Routes").
//
// Members see their own sandboxes and those of threads they can read (state only); workspace
// owners and admins see every sandbox of the workspace. Actions (pause, resume, kill, extend)
// are for the sandbox's owner and workspace admins, never turn tokens. /api/admin/cloud/* is
// for the server operator only (the billing-operator rule).

func (s *Server) mountCloudRoutes(api chi.Router) {
	api.Get("/cloud", s.handleCloudConfig)
	api.Patch("/cloud/default-size", s.handleSetCloudDefaultSize)
	api.Get("/cloud/agent/ton618-daemon", s.handleCloudAgentDownload)
	api.Get("/cloud/sandboxes", s.handleListCloudSandboxes)
	api.Get("/cloud/sandboxes/{id}", s.handleGetCloudSandbox)
	api.Get("/cloud/sandboxes/{id}/events", s.handleCloudSandboxEvents)
	api.Get("/cloud/sandboxes/{id}/metrics", s.handleCloudSandboxMetrics)
	api.Get("/cloud/sandboxes/{id}/logs", s.handleCloudSandboxLogs)
	api.Post("/cloud/sandboxes/{id}/pause", s.handleCloudSandboxAction("pause"))
	api.Post("/cloud/sandboxes/{id}/resume", s.handleCloudSandboxAction("resume"))
	api.Post("/cloud/sandboxes/{id}/kill", s.handleCloudSandboxAction("kill"))
	api.Post("/cloud/sandboxes/{id}/warned", s.handleCloudWarned)
	api.Post("/cloud/sandboxes/{id}/timeout", s.handleCloudSandboxAction("timeout"))
	api.Post("/cloud/sandboxes/{id}/desktop/start", s.handleStartCloudDesktop)
	api.Post("/cloud/sandboxes/{id}/desktop/resize", s.handleResizeCloudDesktop)
	api.Get("/threads/{id}/sandbox", s.handleThreadSandbox)
	api.Post("/threads/{id}/sandbox/wake", s.handleWakeThreadSandbox)
	api.Get("/threads/{id}/cloud-usage", s.handleThreadCloudUsage)
	api.Get("/threads/{id}/cloud-changes", s.handleGetThreadCloudChanges)
	api.Get("/threads/{id}/cloud-changes/download", s.handleDownloadThreadCloudChanges)
	api.Post("/threads/{id}/cloud-changes/apply", s.handleApplyThreadCloudChanges)
	api.Get("/projects/{id}/cloud-folder-copy", s.handleGetProjectCloudFolderCopy)
	api.Get("/projects/{id}/cloud-snapshots", s.handleProjectCloudSnapshots)
	api.Get("/projects/{id}/cloud-snapshots/{snapshotId}/log", s.handleCloudSnapshotLog)
	api.Post("/projects/{id}/cloud-snapshots/rebuild", s.handleRebuildCloudSnapshot)
}

// mountCloudAdminRoutes: inside /api/admin (requireAdmin), each handler also requires the operator.
func (s *Server) mountCloudAdminRoutes(r chi.Router) {
	r.Get("/cloud", s.handleAdminCloud)
	r.Post("/cloud/services", s.handleAdminCloudSaveService)
	r.Patch("/cloud/services/{id}", s.handleAdminCloudSaveService)
	r.Delete("/cloud/services/{id}", s.handleAdminCloudDeleteService)
	r.Post("/cloud/services/reorder", s.handleAdminCloudReorder)
	r.Post("/cloud/services/{id}/test", s.handleAdminCloudTestService)
	r.Get("/cloud/sandboxes", s.handleAdminCloudSandboxes)
	r.Get("/cloud/sandboxes/{id}", s.handleAdminCloudSandbox)
	r.Get("/cloud/kept", s.handleAdminCloudKept)
	r.Post("/cloud/sandboxes/{id}/end", s.handleAdminCloudEnd)
}

// --- access ---

// cloudCaller is who is asking: workspace, user, admin, turn-token thread.
type cloudCaller struct {
	p           auth.Principal
	workspaceID string
	userID      string
	admin       bool
	turnThread  string // a turn token's own thread ("" otherwise)
}

func (s *Server) cloudCallerOf(r *http.Request) cloudCaller {
	p := auth.FromContext(r.Context())
	c := cloudCaller{p: p, workspaceID: s.callerWorkspaceID(r), userID: s.callerUserID(r), admin: isWorkspaceAdmin(p)}
	if p.Kind == auth.PrincipalTurn {
		c.admin = false
		c.turnThread = p.ThreadID
	}
	return c
}

// cloudSandboxOwnerThread resolves which thread owns the cloud sandbox for th (TON-217):
// for an ordinary thread it is th itself; for a side thread it is the verified parent/root
// thread in the same workspace, provided caller p may see it. Missing/deleted or inaccessible
// parents return ok=false (fail closed).
func (s *Server) cloudSandboxOwnerThread(ctx context.Context, p auth.Principal, th protocol.Thread) (protocol.Thread, bool) {
	if strings.TrimSpace(th.ParentThreadID) == "" {
		return th, true
	}
	parent, ok := s.sideThreadParent(ctx, th)
	if !ok {
		return protocol.Thread{}, false
	}
	if p.Kind == auth.PrincipalTurn && p.ThreadID == th.ID {
		return parent, true
	}
	if !s.canAccessThread(p, parent) {
		return protocol.Thread{}, false
	}
	return parent, true
}

// sandboxAccess is what the caller may do with a sandbox row: see it (state), see it in full
// (events, metrics, logs), manage it (actions).
func (s *Server) sandboxAccess(ctx context.Context, c cloudCaller, r db.CloudSandboxRow) (see, full, manage bool) {
	if r.WorkspaceID != c.workspaceID {
		return false, false, false
	}
	if c.turnThread != "" {
		if r.ThreadID != "" && r.ThreadID == c.turnThread {
			return true, true, false
		}
		// A side thread's turn token may see state-only info of its parent's shared sandbox.
		if r.ThreadID != "" && s.db != nil {
			if th, err := s.db.GetThread(ctx, c.turnThread); err == nil && th.WorkspaceID == c.workspaceID {
				if parent, ok := s.sideThreadParent(ctx, th); ok && parent.ID == r.ThreadID {
					return true, false, false
				}
			}
		}
		return false, false, false
	}
	if c.admin || (c.userID != "" && r.OwnerUserID == c.userID) {
		return true, s.maySeeOnly(c.p, r.ProjectOnlyUserID), true
	}
	if r.ThreadID != "" {
		if th, err := s.db.GetThread(ctx, r.ThreadID); err == nil && s.canAccessThread(c.p, th) {
			return true, false, false
		}
	}
	return false, false, false
}

func (s *Server) loadCloudSandbox(w http.ResponseWriter, r *http.Request) (db.CloudSandboxRow, cloudCaller, bool, bool, bool) {
	c := s.cloudCallerOf(r)
	if s.cloudFor(r.Context()) == nil {
		writeError(w, http.StatusNotFound, "not_found", "sandbox not found")
		return db.CloudSandboxRow{}, c, false, false, false
	}
	row, err := s.db.GetCloudSandbox(r.Context(), strings.TrimSpace(chi.URLParam(r, "id")))
	if err != nil {
		writeError(w, http.StatusNotFound, "not_found", "sandbox not found")
		return db.CloudSandboxRow{}, c, false, false, false
	}
	see, full, manage := s.sandboxAccess(r.Context(), c, row)
	if !see {
		writeError(w, http.StatusNotFound, "not_found", "sandbox not found")
		return db.CloudSandboxRow{}, c, false, false, false
	}
	return row, c, true, full, manage
}

// --- member routes ---

// GET /api/cloud
func (s *Server) handleCloudConfig(w http.ResponseWriter, r *http.Request) {
	if s.cloudFor(r.Context()) == nil {
		writeJSON(w, http.StatusOK, protocol.CloudConfig{Enabled: false, Sizes: []protocol.CloudSize{}})
		return
	}
	out := s.cloud.ConfigView(r.Context(), s.callerWorkspaceID(r))
	c := s.cloudCallerOf(r)
	out.CanSetDefaultSize = c.admin
	writeJSON(w, http.StatusOK, out)
}

// PATCH /api/cloud/default-size {size}: the workspace's default sandbox size (owners and admins;
// "" = back to the deployment default). 422 for a size the deployment's ladder doesn't have.
// It applies to the next sandbox; a running one keeps its size. Project overrides still win.
func (s *Server) handleSetCloudDefaultSize(w http.ResponseWriter, r *http.Request) {
	if s.cloudFor(r.Context()) == nil {
		writeError(w, http.StatusServiceUnavailable, protocol.CloudErrUnavailable, "Cloud is not enabled on this server")
		return
	}
	c := s.cloudCallerOf(r)
	if !c.admin || c.turnThread != "" {
		writeError(w, http.StatusForbidden, "forbidden", "only workspace owners and admins can change the default cloud size")
		return
	}
	var in protocol.CloudDefaultSizeInput
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	if err := s.cloud.SetWorkspaceDefaultSize(r.Context(), c.workspaceID, in.Size); err != nil {
		if errors.Is(err, sandbox.ErrUnknownSize) {
			writeError(w, http.StatusUnprocessableEntity, "unknown_size", err.Error())
			return
		}
		handleDBError(w, err, "could not save the default size")
		return
	}
	out := s.cloud.ConfigView(r.Context(), c.workspaceID)
	out.CanSetDefaultSize = true
	writeJSON(w, http.StatusOK, out)
}

// GET /api/cloud/agent/ton618-daemon?arch=amd64|arm64 (public): the linux agent a sandbox
// downloads when its template has none. The server's own build when it hosts one, else a
// redirect to the release; X-Checksum-Sha256 carries the expected digest when known.
func (s *Server) handleCloudAgentDownload(w http.ResponseWriter, r *http.Request) {
	arch := strings.TrimSpace(r.URL.Query().Get("arch"))
	if arch == "" {
		arch = "amd64"
	}
	if !selfupdate.SupportedPlatform("linux", arch) {
		writeError(w, http.StatusBadRequest, "validation_error", "arch must be amd64 or arm64")
		return
	}
	if ddir := s.cfg.SandboxAgentDir(); ddir != "" {
		if rel, ok := selfupdate.FromDir(ddir, "", "linux", arch); ok && rel.AssetName != "" {
			if rel.SHA256 != "" {
				w.Header().Set("X-Checksum-Sha256", rel.SHA256)
			}
			w.Header().Set("Content-Type", "application/octet-stream")
			http.ServeFile(w, r, filepath.Join(ddir, rel.AssetName))
			return
		}
	}
	rel, err := s.daemonRelease(r.Context(), s.serverURL(r), "linux", arch)
	if err != nil || rel.URL == "" {
		writeError(w, http.StatusNotFound, "no_agent_build", "this server has no linux agent build to offer")
		return
	}
	if rel.SHA256 != "" {
		w.Header().Set("X-Checksum-Sha256", rel.SHA256)
	}
	http.Redirect(w, r, rel.URL, http.StatusFound)
}

// GET /api/cloud/sandboxes
func (s *Server) handleListCloudSandboxes(w http.ResponseWriter, r *http.Request) {
	c := s.cloudCallerOf(r)
	if s.cloudFor(r.Context()) == nil {
		writeJSON(w, http.StatusOK, protocol.CloudSandboxPage{Sandboxes: []protocol.CloudSandbox{}})
		return
	}
	f, ok := cloudFilterFrom(w, r)
	if !ok {
		return
	}
	f.WorkspaceID = c.workspaceID
	switch {
	case c.turnThread != "":
		// A turn token sees only its own (or, for a side thread, its parent's shared) sandboxes.
		ownerID := c.turnThread
		if th, err := s.db.GetThread(r.Context(), c.turnThread); err == nil && strings.TrimSpace(th.ParentThreadID) != "" {
			if parent, ok := s.sideThreadParent(r.Context(), th); ok {
				ownerID = parent.ID
			} else {
				writeJSON(w, http.StatusOK, protocol.CloudSandboxPage{Sandboxes: []protocol.CloudSandbox{}})
				return
			}
		}
		if f.ThreadID != "" && f.ThreadID != c.turnThread && f.ThreadID != ownerID {
			writeJSON(w, http.StatusOK, protocol.CloudSandboxPage{Sandboxes: []protocol.CloudSandbox{}})
			return
		}
		f.ThreadID = ownerID
	case c.admin:
		f.OwnerUserID = strings.TrimSpace(r.URL.Query().Get("ownerId"))
		if f.ThreadID != "" {
			if th, err := s.db.GetThread(r.Context(), f.ThreadID); err == nil && th.WorkspaceID == c.workspaceID && strings.TrimSpace(th.ParentThreadID) != "" {
				if parent, ok := s.sideThreadParent(r.Context(), th); ok {
					f.ThreadID = parent.ID
				} else {
					writeJSON(w, http.StatusOK, protocol.CloudSandboxPage{Sandboxes: []protocol.CloudSandbox{}})
					return
				}
			}
		}
	case f.ThreadID != "":
		// A thread's sandboxes for whoever can read the thread (state only unless their own).
		th, err := s.db.GetThread(r.Context(), f.ThreadID)
		if err != nil || !s.canAccessThread(c.p, th) {
			writeJSON(w, http.StatusOK, protocol.CloudSandboxPage{Sandboxes: []protocol.CloudSandbox{}})
			return
		}
		owner, ok := s.cloudSandboxOwnerThread(r.Context(), c.p, th)
		if !ok {
			writeJSON(w, http.StatusOK, protocol.CloudSandboxPage{Sandboxes: []protocol.CloudSandbox{}})
			return
		}
		f.ThreadID = owner.ID
	default:
		f.OwnerUserID = c.userID
	}
	rows, next, err := s.db.ListCloudSandboxes(r.Context(), f)
	if err != nil {
		handleDBError(w, err, "could not list sandboxes")
		return
	}
	out := protocol.CloudSandboxPage{Sandboxes: make([]protocol.CloudSandbox, 0, len(rows)), Next: next}
	for _, row := range rows {
		if f.ThreadID+f.ProjectID+f.Query != "" && !s.maySeeOnly(c.p, row.ProjectOnlyUserID) {
			continue // the match alone would say what it is for
		}
		_, full, _ := s.sandboxAccess(r.Context(), c, row)
		out.Sandboxes = append(out.Sandboxes, s.sandboxView(c.p, row, full))
	}
	writeJSON(w, http.StatusOK, out)
}

func cloudFilterFrom(w http.ResponseWriter, r *http.Request) (db.CloudSandboxFilter, bool) {
	q := r.URL.Query()
	f := db.CloudSandboxFilter{
		ThreadID: strings.TrimSpace(q.Get("threadId")), ProjectID: strings.TrimSpace(q.Get("projectId")),
		Kind: strings.TrimSpace(q.Get("kind")), Query: strings.TrimSpace(q.Get("q")), Cursor: strings.TrimSpace(q.Get("cursor")),
		ServiceID: strings.TrimSpace(q.Get("serviceId")),
	}
	for _, st := range strings.Split(q.Get("state"), ",") {
		if st = strings.TrimSpace(st); st == "" {
			continue
		}
		switch st {
		case "ended":
			f.States = append(f.States, string(protocol.CloudSandboxKilled))
		case "unavailable":
			t := true
			f.Unavailable = &t
		default:
			if !protocol.CloudSandboxState(st).Valid() {
				writeError(w, http.StatusBadRequest, "validation_error", "unknown state "+strconv.Quote(st))
				return f, false
			}
			f.States = append(f.States, st)
		}
	}
	for key, dst := range map[string]**time.Time{"from": &f.From, "to": &f.To} {
		if v := strings.TrimSpace(q.Get(key)); v != "" {
			t, err := time.Parse(time.RFC3339, v)
			if err != nil {
				writeError(w, http.StatusBadRequest, "validation_error", key+" must be an RFC 3339 time")
				return f, false
			}
			*dst = &t
		}
	}
	if v := strings.TrimSpace(q.Get("limit")); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > 200 {
			writeError(w, http.StatusBadRequest, "validation_error", "limit must be 1..200")
			return f, false
		}
		f.Limit = n
	}
	return f, true
}

// GET /api/cloud/sandboxes/{id}
func (s *Server) handleGetCloudSandbox(w http.ResponseWriter, r *http.Request) {
	row, c, ok, full, manage := s.loadCloudSandbox(w, r)
	if !ok {
		return
	}
	out := protocol.CloudSandboxDetail{
		Sandbox:   s.sandboxView(c.p, row, full),
		Events:    []protocol.CloudSandboxEvent{},
		CanManage: manage,
		Provider:  s.cloud.ProviderInfoFor(row.ServiceID),
	}
	if !full {
		writeJSON(w, http.StatusOK, out)
		return
	}
	events, err := s.db.ListCloudSandboxEvents(r.Context(), row.ID, 0, 50)
	if err == nil {
		for _, e := range events {
			out.Events = append(out.Events, sandbox.EventView(e))
		}
	}
	out.Sandbox.SetupSteps = s.cloud.PrebuildSteps(r.Context(), row)
	writeJSON(w, http.StatusOK, out)
}

// GET /api/cloud/sandboxes/{id}/events?cursor=&limit=
func (s *Server) handleCloudSandboxEvents(w http.ResponseWriter, r *http.Request) {
	row, _, ok, full, _ := s.loadCloudSandbox(w, r)
	if !ok {
		return
	}
	if !full {
		writeError(w, http.StatusNotFound, "not_found", "sandbox not found")
		return
	}
	after, _ := strconv.ParseInt(strings.TrimSpace(r.URL.Query().Get("cursor")), 10, 64)
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	if limit <= 0 || limit > 200 {
		limit = 100
	}
	events, err := s.db.ListCloudSandboxEvents(r.Context(), row.ID, after, limit+1)
	if err != nil {
		handleDBError(w, err, "could not list events")
		return
	}
	out := struct {
		Events []protocol.CloudSandboxEvent `json:"events"`
		Next   string                       `json:"next,omitempty"`
	}{Events: []protocol.CloudSandboxEvent{}}
	if len(events) > limit {
		events = events[:limit]
		out.Next = strconv.FormatInt(events[len(events)-1].ID, 10)
	}
	for _, e := range events {
		out.Events = append(out.Events, sandbox.EventView(e))
	}
	writeJSON(w, http.StatusOK, out)
}

// GET /api/cloud/sandboxes/{id}/metrics?range=
func (s *Server) handleCloudSandboxMetrics(w http.ResponseWriter, r *http.Request) {
	row, c, ok, full, _ := s.loadCloudSandbox(w, r)
	if !ok {
		return
	}
	if !full || c.turnThread != "" {
		writeError(w, http.StatusNotFound, "not_found", "sandbox not found")
		return
	}
	rng := map[string]time.Duration{"15m": 15 * time.Minute, "1h": time.Hour, "6h": 6 * time.Hour, "24h": 24 * time.Hour}[r.URL.Query().Get("range")]
	if rng == 0 {
		rng = time.Hour
	}
	ms, err := s.cloud.Metrics(r.Context(), row, rng)
	if errors.Is(err, sandbox.ErrNoMetrics) {
		writeJSON(w, http.StatusOK, []protocol.CloudSandboxMetric{})
		return
	}
	if err != nil {
		writeError(w, http.StatusBadGateway, "provider_error", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, ms)
}

// GET /api/cloud/sandboxes/{id}/logs?cursor=&level=&limit=
func (s *Server) handleCloudSandboxLogs(w http.ResponseWriter, r *http.Request) {
	row, c, ok, full, _ := s.loadCloudSandbox(w, r)
	if !ok {
		return
	}
	if !full || c.turnThread != "" {
		writeError(w, http.StatusNotFound, "not_found", "sandbox not found")
		return
	}
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	if limit <= 0 || limit > 500 {
		limit = 200
	}
	pg, err := s.cloud.Logs(r.Context(), row, strings.TrimSpace(r.URL.Query().Get("cursor")), strings.TrimSpace(r.URL.Query().Get("level")), limit)
	if errors.Is(err, sandbox.ErrNoLogs) {
		writeJSON(w, http.StatusOK, protocol.CloudSandboxLogPage{Lines: []protocol.CloudSandboxLogLine{}})
		return
	}
	if err != nil {
		writeError(w, http.StatusBadGateway, "provider_error", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, pg)
}

// POST /api/cloud/sandboxes/{id}/{pause|resume|kill|timeout}
func (s *Server) handleCloudSandboxAction(action string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if auth.FromContext(r.Context()).Kind == auth.PrincipalTurn {
			writeError(w, http.StatusForbidden, "forbidden", "agents can't change cloud sandboxes")
			return
		}
		row, c, ok, full, manage := s.loadCloudSandbox(w, r)
		if !ok {
			return
		}
		if !manage {
			writeError(w, http.StatusForbidden, "forbidden", "only the sandbox's owner or a workspace admin can do this")
			return
		}
		actor := sandbox.Actor{Kind: protocol.CloudActorUser, ID: c.userID}
		ctx := r.Context()
		var out db.CloudSandboxRow
		var err error
		switch action {
		case "pause":
			out, err = s.cloud.Pause(ctx, row.ID, actor, "user")
			if err == nil {
				s.flushSandboxShellSessions(row.ID, "paused")
			}
		case "resume":
			out, err = s.cloud.Resume(ctx, row.ID, actor)
		case "kill":
			out, err = s.endSandboxOnRequest(r, row.ID, actor)
		case "timeout":
			var in struct {
				Minutes int `json:"minutes"`
			}
			if err := decodeJSON(r, &in); err != nil {
				writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
				return
			}
			if in.Minutes < 1 || in.Minutes > 240 {
				writeError(w, http.StatusBadRequest, "validation_error", "minutes must be 1..240")
				return
			}
			out, err = s.cloud.Extend(ctx, row.ID, in.Minutes, actor)
		}
		if err != nil {
			writeCloudActionError(w, err, full)
			return
		}
		writeJSON(w, http.StatusOK, s.sandboxView(c.p, out, full))
	}
}

// GET /api/threads/{id}/sandbox: the thread's live sandbox (for side threads, its parent's
// shared sandbox), or 204.
func (s *Server) handleThreadSandbox(w http.ResponseWriter, r *http.Request) {
	th, ok := s.loadAccessibleThread(w, r, strings.TrimSpace(chi.URLParam(r, "id")))
	if !ok {
		return
	}
	if s.cloudFor(r.Context()) == nil {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	owner, ok := s.cloudSandboxOwnerThread(r.Context(), auth.FromContext(r.Context()), th)
	if !ok {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	row, err := s.db.GetLiveThreadSandbox(r.Context(), owner.ID)
	if err != nil {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	c := s.cloudCallerOf(r)
	_, full, _ := s.sandboxAccess(r.Context(), c, row)
	writeJSON(w, http.StatusOK, s.sandboxView(c.p, row, full))
}

// GET /api/threads/{id}/cloud-usage: every sandbox the thread used (count, runs, time, cost)
// and its newest one, live or ended (TON-209: the footer says "Ended · idle timeout" after an
// idle kill and switches to the next sandbox when it starts). For side threads, resolves to the
// parent thread's sandboxes (TON-217). Costs only for full viewers.
func (s *Server) handleThreadCloudUsage(w http.ResponseWriter, r *http.Request) {
	th, ok := s.loadAccessibleThread(w, r, strings.TrimSpace(chi.URLParam(r, "id")))
	if !ok {
		return
	}
	out := protocol.CloudThreadUsage{}
	if s.cloudFor(r.Context()) == nil {
		writeJSON(w, http.StatusOK, out)
		return
	}
	owner, ok := s.cloudSandboxOwnerThread(r.Context(), auth.FromContext(r.Context()), th)
	if !ok {
		writeJSON(w, http.StatusOK, out)
		return
	}
	rows, _, err := s.db.ListCloudSandboxes(r.Context(), db.CloudSandboxFilter{WorkspaceID: owner.WorkspaceID, ThreadID: owner.ID,
		Kind: string(protocol.CloudSandboxKindThread), Limit: 200})
	if err != nil {
		handleDBError(w, err, "could not list sandboxes")
		return
	}
	c := s.cloudCallerOf(r)
	out.ShowsCost = true
	for i, row := range rows {
		_, full, _ := s.sandboxAccess(r.Context(), c, row)
		if !full {
			out.ShowsCost = false
		}
		if row.State == protocol.CloudSandboxFailed && row.StartedAt == nil {
			continue // never ran
		}
		out.Sandboxes++
		out.Runs += row.ExecutionSeq
		out.RunSeconds += row.RunSeconds
		out.CostMicros += row.CostMicros
		if i == 0 {
			v := s.sandboxView(c.p, row, full)
			out.Latest = &v
		}
	}
	if out.Latest == nil && len(rows) > 0 {
		v := stateOnly(s.cloud.View(rows[0]))
		out.Latest = &v
	}
	if !out.ShowsCost {
		out.CostMicros, out.RunSeconds = 0, 0
	}
	writeJSON(w, http.StatusOK, out)
}

// GET /api/projects/{id}/cloud-snapshots
func (s *Server) handleProjectCloudSnapshots(w http.ResponseWriter, r *http.Request) {
	proj, ok := s.loadAccessibleProject(w, r, chi.URLParam(r, "id"))
	if !ok {
		return
	}
	repo := s.CloudRepoInfo(r.Context(), proj)
	if s.cloudFor(r.Context()) == nil {
		writeJSON(w, http.StatusOK, protocol.CloudProjectSnapshots{ProjectID: proj.ID, Repo: repo.Repo, DefaultBranch: repo.DefaultBranch,
			Enabled: repo.Enabled, Snapshots: []protocol.CloudSnapshot{}})
		return
	}
	out, err := s.cloud.ProjectSnapshots(r.Context(), proj.ID, proj.WorkspaceID, repo)
	if err != nil {
		handleDBError(w, err, "could not list snapshots")
		return
	}
	writeJSON(w, http.StatusOK, out)
}

// GET /api/projects/{id}/cloud-snapshots/{snapshotId}/log
func (s *Server) handleCloudSnapshotLog(w http.ResponseWriter, r *http.Request) {
	proj, ok := s.loadAccessibleProject(w, r, chi.URLParam(r, "id"))
	if !ok {
		return
	}
	snap, err := s.db.GetCloudSnapshot(r.Context(), strings.TrimSpace(chi.URLParam(r, "snapshotId")))
	if err != nil || snap.WorkspaceID != proj.WorkspaceID || snap.Repo != protocol.NormalizeRepoRemote(proj.RepoURL) {
		writeError(w, http.StatusNotFound, "not_found", "snapshot not found")
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"log": snap.BuildLog})
}

// POST /api/projects/{id}/cloud-snapshots/rebuild {branch?}
func (s *Server) handleRebuildCloudSnapshot(w http.ResponseWriter, r *http.Request) {
	if auth.FromContext(r.Context()).Kind == auth.PrincipalTurn {
		writeError(w, http.StatusForbidden, "forbidden", "agents can't rebuild cloud snapshots")
		return
	}
	proj, ok := s.loadAccessibleProject(w, r, chi.URLParam(r, "id"))
	if !ok {
		return
	}
	if !s.cloudOn(r.Context()) {
		writeError(w, http.StatusServiceUnavailable, protocol.CloudErrUnavailable, "Cloud is not enabled on this server")
		return
	}
	var in struct {
		Branch string `json:"branch"`
	}
	if r.ContentLength != 0 {
		if err := decodeJSON(r, &in); err != nil {
			writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
			return
		}
	}
	snap, err := s.cloud.RebuildSnapshot(s.withGitPerson(r), proj.ID, proj.WorkspaceID, s.CloudRepoInfo(r.Context(), proj), strings.TrimSpace(in.Branch))
	if err != nil {
		writeError(w, http.StatusConflict, "rebuild_failed", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, s.cloud.SnapshotView(snap))
}

// --- operator routes (/api/admin/cloud/*) ---

func (s *Server) requireCloudOperator(w http.ResponseWriter, r *http.Request) bool {
	if auth.FromContext(r.Context()).Kind == auth.PrincipalTurn {
		writeError(w, http.StatusForbidden, "operator_only", "Only the server operator can do this")
		return false
	}
	if !s.requireBillingOperator(w, r) {
		return false
	}
	if s.cloud == nil {
		writeError(w, http.StatusServiceUnavailable, protocol.CloudErrUnavailable, "Cloud is off on this server (no TON618_CLOUD_PROVIDER)")
		return false
	}
	return true
}

func (s *Server) handleAdminCloud(w http.ResponseWriter, r *http.Request) {
	if !s.requireCloudOperator(w, r) {
		return
	}
	out, err := s.cloud.AdminOverview(r.Context())
	if err != nil {
		handleDBError(w, err, "could not load services")
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleAdminCloudSaveService(w http.ResponseWriter, r *http.Request) {
	if !s.requireCloudOperator(w, r) {
		return
	}
	var in protocol.CloudServiceInput
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	id := strings.TrimSpace(chi.URLParam(r, "id"))
	out, err := s.cloud.SaveService(r.Context(), id, in)
	switch {
	case errors.Is(err, db.ErrNotFound):
		writeError(w, http.StatusNotFound, "not_found", "service not found")
		return
	case errors.Is(err, sandbox.ErrServiceReadOnly):
		writeError(w, http.StatusConflict, "service_read_only", err.Error())
		return
	case err != nil:
		writeError(w, http.StatusBadRequest, "validation_error", err.Error())
		return
	}
	status := http.StatusOK
	if id == "" {
		status = http.StatusCreated
	}
	writeJSON(w, status, out)
}

func (s *Server) handleAdminCloudDeleteService(w http.ResponseWriter, r *http.Request) {
	if !s.requireCloudOperator(w, r) {
		return
	}
	err := s.cloud.DeleteService(r.Context(), strings.TrimSpace(chi.URLParam(r, "id")))
	switch {
	case errors.Is(err, db.ErrNotFound):
		writeError(w, http.StatusNotFound, "not_found", "service not found")
	case errors.Is(err, sandbox.ErrServiceReadOnly):
		writeError(w, http.StatusConflict, "service_read_only", err.Error())
	case err != nil:
		writeError(w, http.StatusConflict, "service_in_use", err.Error())
	default:
		w.WriteHeader(http.StatusNoContent)
	}
}

func (s *Server) handleAdminCloudReorder(w http.ResponseWriter, r *http.Request) {
	if !s.requireCloudOperator(w, r) {
		return
	}
	var in protocol.CloudServiceReorderInput
	if err := decodeJSON(r, &in); err != nil || len(in.IDs) == 0 {
		writeError(w, http.StatusBadRequest, "validation_error", "ids is required")
		return
	}
	out, err := s.cloud.ReorderServices(r.Context(), in.IDs)
	if err != nil {
		writeError(w, http.StatusBadRequest, "validation_error", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleAdminCloudTestService(w http.ResponseWriter, r *http.Request) {
	if !s.requireCloudOperator(w, r) {
		return
	}
	out, err := s.cloud.TestService(r.Context(), strings.TrimSpace(chi.URLParam(r, "id")))
	if errors.Is(err, db.ErrNotFound) {
		writeError(w, http.StatusNotFound, "not_found", "service not found")
		return
	}
	if err != nil {
		writeError(w, http.StatusBadGateway, "test_failed", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, out)
}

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
	out := protocol.CloudSandboxPage{Sandboxes: make([]protocol.CloudSandbox, 0, len(rows)), Next: next}
	for _, row := range rows {
		out.Sandboxes = append(out.Sandboxes, s.sandboxView(auth.FromContext(r.Context()), row, true))
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleAdminCloudSandbox(w http.ResponseWriter, r *http.Request) {
	if !s.requireCloudOperator(w, r) {
		return
	}
	row, err := s.db.GetCloudSandbox(r.Context(), strings.TrimSpace(chi.URLParam(r, "id")))
	if err != nil {
		writeError(w, http.StatusNotFound, "not_found", "sandbox not found")
		return
	}
	out := protocol.CloudSandboxDetail{Sandbox: s.sandboxView(auth.FromContext(r.Context()), row, true), Events: []protocol.CloudSandboxEvent{}, CanManage: true,
		Provider: s.cloud.ProviderInfoFor(row.ServiceID)}
	if !s.maySeeOnly(auth.FromContext(r.Context()), row.ProjectOnlyUserID) {
		writeJSON(w, http.StatusOK, out)
		return
	}
	out.Sandbox.SetupSteps = s.cloud.PrebuildSteps(r.Context(), row)
	if events, err := s.db.ListCloudSandboxEvents(r.Context(), row.ID, 0, 200); err == nil {
		for _, e := range events {
			out.Events = append(out.Events, sandbox.EventView(e))
		}
	}
	writeJSON(w, http.StatusOK, out)
}

// --- realtime ---

// BroadcastCloudSandbox sends cloud_sandbox.updated: the full view to the sandbox's owner and
// the workspace's owners and admins; the state-only view to the other readers of its thread. A
// sandbox whose thread is gone (deleted) goes to the owner and admins only.
func (s *Server) BroadcastCloudSandbox(sb protocol.CloudSandbox) {
	if s.realtimeHub == nil || sb.WorkspaceID == "" {
		return
	}
	ctx := context.Background()
	managers := map[string]bool{}
	if sb.OwnerUserID != "" {
		managers[sb.OwnerUserID] = true
	}
	if s.db != nil {
		if members, err := s.db.ListWorkspaceMembers(ctx, sb.WorkspaceID); err == nil {
			for _, m := range members {
				if auth.Role(m.Role).AtLeast(auth.RoleAdmin) {
					managers[m.UserID] = true
				}
			}
		}
	}
	if s.cfg.AuthMode != "jwt" && s.userID != "" {
		managers[s.userID] = true // the local owner
	}
	maps.DeleteFunc(managers, func(id string, _ bool) bool { return !s.cloud.Allows(id) })
	full := sb
	send := func(v *protocol.CloudSandbox, ids []string) {
		if len(ids) > 0 {
			s.realtimeHub.BroadcastWorkspaceEvent(protocol.WorkspaceEvent{WorkspaceID: sb.WorkspaceID, Type: protocol.CloudSandboxUpdatedEvent,
				ThreadID: v.ThreadID, Sandbox: v, OnlyUserIDs: ids})
		}
	}
	if only, ok := s.onlyUserOf(ctx, sb.ProjectID); ok && only == "" {
		send(&full, keysOf(managers))
	} else {
		// Somebody's own project: the admins learn that a sandbox runs, not what for.
		hidden := hiddenSandbox(sb)
		if managers[only] {
			send(&full, []string{only})
		}
		rest := maps.Clone(managers)
		delete(rest, only)
		send(&hidden, keysOf(rest))
	}
	if sb.ThreadID == "" || s.db == nil {
		return
	}
	th, err := s.db.GetThread(ctx, sb.ThreadID)
	if err != nil {
		return // deleted thread: managers only
	}
	st := stateOnly(sb)
	ev := protocol.WorkspaceEvent{WorkspaceID: sb.WorkspaceID, Type: protocol.CloudSandboxUpdatedEvent, ThreadID: sb.ThreadID, Sandbox: &st}
	if !ev.ScopeToThread(th) {
		return
	}
	if ev.OnlyUserIDs == nil && !s.cloud.AllowsEverybody() {
		ev.OnlyUserIDs = s.cloudMembers(ctx, sb.WorkspaceID)
	}
	// Thread readers besides the managers (who already have the full view).
	if ev.OnlyUserIDs != nil {
		var rest []string
		for _, id := range ev.OnlyUserIDs {
			if !managers[id] && s.cloud.Allows(id) {
				rest = append(rest, id)
			}
		}
		if len(rest) == 0 {
			return
		}
		ev.OnlyUserIDs = rest
	} else {
		ev.ExceptUserIDs = keysOf(managers)
	}
	s.realtimeHub.BroadcastWorkspaceEvent(ev)
}

// cloudMembers are the people of a workspace who may use Cloud, when not everybody may.
func (s *Server) cloudMembers(ctx context.Context, workspaceID string) []string {
	out := []string{}
	members, _ := s.db.ListWorkspaceMembers(ctx, workspaceID)
	for _, m := range members {
		if s.cloud.Allows(m.UserID) {
			out = append(out, m.UserID)
		}
	}
	return out
}

func keysOf(m map[string]bool) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	return out
}

// BroadcastCloudSnapshot sends cloud_snapshot.updated to the people who see its projects: each
// project of one person goes to that person, the others to the workspace.
func (s *Server) BroadcastCloudSnapshot(snap protocol.CloudSnapshot, projectIDs []string, deleted bool) {
	if s.realtimeHub == nil || len(projectIDs) == 0 || s.db == nil {
		return
	}
	workspaceID, seenBy := "", map[string][]string{}
	for _, id := range projectIDs {
		if proj, err := s.db.GetProject(context.Background(), id); err == nil && proj.WorkspaceID != "" {
			workspaceID = proj.WorkspaceID
			seenBy[proj.OnlyUserID] = append(seenBy[proj.OnlyUserID], id)
		}
	}
	for person, ids := range seenBy {
		cp := snap
		ev := protocol.WorkspaceEvent{WorkspaceID: workspaceID, OnlyUserID: person, Type: protocol.CloudSnapshotUpdatedEvent,
			CloudSnapshot: &cp, ProjectIDs: ids, Deleted: deleted}
		if person != "" && !s.cloud.Allows(person) {
			continue
		}
		if person == "" && !s.cloud.AllowsEverybody() {
			if ev.OnlyUserIDs = s.cloudMembers(context.Background(), workspaceID); len(ev.OnlyUserIDs) == 0 {
				continue
			}
		}
		s.realtimeHub.BroadcastWorkspaceEvent(ev)
	}
}

// BroadcastCloudServiceChange tells the operator a service changed (health, config).
func (s *Server) BroadcastCloudServiceChange() {
	if s.realtimeHub == nil {
		return
	}
	op := s.cfg.BillingOperatorUserID()
	if op == "" {
		op = s.userID
	}
	if op == "" {
		return
	}
	s.realtimeHub.BroadcastWorkspaceEvent(protocol.WorkspaceEvent{Type: protocol.CloudServiceUpdatedEvent, OnlyUserID: op})
}
