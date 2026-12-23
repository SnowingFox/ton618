package api

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/gorilla/websocket"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/config"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/realtime"
	"github.com/SnowingFox/ton618/server/internal/sandbox"
)

// Shared WebSocket bridge and wake helpers for interactive cloud sandbox sessions
// (TON-224 Shell, TON-225 Desktop). Mounted behind s.wsAuthMiddleware so browser
// `?token=` / Bearer / cookie auth, listener checks, workspace resolution, rate limits,
// origin checks, and TON-124 credential revocation all behave identically to /ws/threads.

const (
	cloudWSReadLimit       = 256 << 10 // 256 KiB per frame (generous for pastes / VNC)
	cloudWSReadBufferSize  = 64 * 1024
	cloudWSWriteBufferSize = 64 * 1024
	cloudWSReadDeadline    = 60 * time.Second
	cloudWSWriteDeadline   = 15 * time.Second
	cloudWSPingPeriod      = 25 * time.Second
	cloudWSRecheckTimeout  = 10 * time.Second
	cloudWSRecheckMaxErr   = 3
)

// sessionCredentialPrefix matches realtime.SessionCredential ("session:").
const cloudWSSessionCredentialPrefix = "session:"

type cloudWSEntry struct {
	workspaceID string
	userID      string
	threadID    string
	nodeID      string
	credential  string
	recheck     func(context.Context) error
	revoke      func()
}

// cloudWSRegistry tracks active interactive cloud WebSocket sessions so API key revocation,
// sign-out, password change, role demotion, member removal, and thread sharing changes close
// them immediately (matching realtime.Hub).
type cloudWSRegistry struct {
	mu      sync.Mutex
	entries map[*cloudWSEntry]struct{}
}

func (r *cloudWSRegistry) add(e *cloudWSEntry) func() {
	e.workspaceID = strings.TrimSpace(e.workspaceID)
	e.userID = strings.TrimSpace(e.userID)
	e.threadID = strings.TrimSpace(e.threadID)
	e.nodeID = strings.TrimSpace(e.nodeID)
	e.credential = strings.TrimSpace(e.credential)
	r.mu.Lock()
	if r.entries == nil {
		r.entries = map[*cloudWSEntry]struct{}{}
	}
	r.entries[e] = struct{}{}
	r.mu.Unlock()
	return func() {
		r.mu.Lock()
		delete(r.entries, e)
		r.mu.Unlock()
	}
}

func (r *cloudWSRegistry) register(
	workspaceID, userID, credential, threadID string,
	recheck func(ctx context.Context) error,
	revoke func(),
) func() {
	return r.add(&cloudWSEntry{
		workspaceID: workspaceID,
		userID:      userID,
		credential:  credential,
		threadID:    threadID,
		recheck:     recheck,
		revoke:      revoke,
	})
}

func (r *cloudWSRegistry) disconnectCredential(credential string) int {
	credential = strings.TrimSpace(credential)
	if credential == "" {
		return 0
	}
	r.mu.Lock()
	var targets []*cloudWSEntry
	for e := range r.entries {
		if e.credential == credential {
			targets = append(targets, e)
			delete(r.entries, e)
		}
	}
	r.mu.Unlock()
	for _, e := range targets {
		if e.revoke != nil {
			e.revoke()
		}
	}
	return len(targets)
}

func (r *cloudWSRegistry) disconnectUser(workspaceID, userID string) int {
	workspaceID, userID = strings.TrimSpace(workspaceID), strings.TrimSpace(userID)
	if workspaceID == "" || userID == "" {
		return 0
	}
	r.mu.Lock()
	var targets []*cloudWSEntry
	for e := range r.entries {
		if e.workspaceID == workspaceID && e.userID == userID {
			targets = append(targets, e)
			delete(r.entries, e)
		}
	}
	r.mu.Unlock()
	for _, e := range targets {
		if e.revoke != nil {
			e.revoke()
		}
	}
	return len(targets)
}

// disconnectUserSessions closes every session-authenticated interactive socket of userID except
// keepCredential (used on password change and "sign out all other sessions").
func (r *cloudWSRegistry) disconnectUserSessions(userID, keepCredential string) int {
	userID, keepCredential = strings.TrimSpace(userID), strings.TrimSpace(keepCredential)
	if userID == "" {
		return 0
	}
	r.mu.Lock()
	var targets []*cloudWSEntry
	for e := range r.entries {
		if e.userID == userID && strings.HasPrefix(e.credential, cloudWSSessionCredentialPrefix) && e.credential != keepCredential {
			targets = append(targets, e)
			delete(r.entries, e)
		}
	}
	r.mu.Unlock()
	for _, e := range targets {
		if e.revoke != nil {
			e.revoke()
		}
	}
	return len(targets)
}

// recheckThread re-runs each open socket's thread access check (used when visibility, editor list,
// or thread existence changes) and closes sockets whose access or edit rights were revoked.
func (r *cloudWSRegistry) recheckThread(ctx context.Context, threadID string) int {
	threadID = strings.TrimSpace(threadID)
	if threadID == "" {
		return 0
	}
	r.mu.Lock()
	var targets []*cloudWSEntry
	for e := range r.entries {
		if e.threadID == threadID && e.recheck != nil {
			targets = append(targets, e)
		}
	}
	r.mu.Unlock()
	closed := 0
	for _, e := range targets {
		rctx, cancel := context.WithTimeout(ctx, 5*time.Second)
		err := e.recheck(rctx)
		cancel()
		if errors.Is(err, realtime.ErrAccessRevoked) {
			r.mu.Lock()
			delete(r.entries, e)
			r.mu.Unlock()
			if e.revoke != nil {
				e.revoke()
			}
			closed++
		}
	}
	return closed
}

// mountCloudWSRoutes mounts interactive sandbox & device shell WebSocket endpoints behind wsAuthMiddleware.
func (s *Server) mountCloudWSRoutes(ws chi.Router) {
	ws.Get("/ws/cloud/sandboxes/{id}/shell", s.handleCloudSandboxShellWS)
	ws.Get("/ws/cloud/sandboxes/{id}/desktop", s.handleCloudDesktopWS)
	ws.Get("/ws/threads/{id}/shell", s.handleDeviceThreadShellWS)
}

// cloudWSUpgrader returns a gorilla/websocket Upgrader using the server's WebSocket origin policy.
func (s *Server) cloudWSUpgrader(subprotocols ...string) websocket.Upgrader {
	var clean []string
	for _, p := range subprotocols {
		if p = strings.TrimSpace(p); p != "" {
			clean = append(clean, p)
		}
	}
	return websocket.Upgrader{
		ReadBufferSize:  cloudWSReadBufferSize,
		WriteBufferSize: cloudWSWriteBufferSize,
		Subprotocols:    clean,
		CheckOrigin: config.WebSocketOriginChecker(func() string {
			if s.cfg.AllowedOrigins == "" {
				return s.cfg.PublicURL
			}
			if s.cfg.PublicURL == "" {
				return s.cfg.AllowedOrigins
			}
			return s.cfg.PublicURL + "," + s.cfg.AllowedOrigins
		}),
	}
}

// authorizeCloudSandboxWS verifies the caller may open an interactive session on sandboxID.
// Returns (row, caller, canEdit, ok).
//   - Turn tokens are always rejected (403).
//   - Unknown sandboxes or cross-workspace access return 404.
//   - Thread sandboxes require thread read access (404 otherwise); canEdit follows thread can_edit
//     (canWriteThread) AND requires the WebSocket token itself not to be view-only.
//   - Non-thread sandboxes (e.g. prebuild) are restricted to the sandbox owner or workspace admins.
func (s *Server) authorizeCloudSandboxWS(w http.ResponseWriter, r *http.Request, sandboxID string) (db.CloudSandboxRow, cloudCaller, bool, bool) {
	c := s.cloudCallerOf(r)
	if c.p.Kind == auth.PrincipalTurn || c.turnThread != "" {
		writeError(w, http.StatusForbidden, "forbidden", "agents can't open interactive sandbox sessions")
		return db.CloudSandboxRow{}, c, false, false
	}
	if s.cloudFor(r.Context()) == nil || s.db == nil {
		writeError(w, http.StatusNotFound, "not_found", "sandbox not found")
		return db.CloudSandboxRow{}, c, false, false
	}
	row, err := s.db.GetCloudSandbox(r.Context(), strings.TrimSpace(sandboxID))
	if err != nil || row.WorkspaceID != c.workspaceID {
		writeError(w, http.StatusNotFound, "not_found", "sandbox not found")
		return db.CloudSandboxRow{}, c, false, false
	}
	viewOnly := realtime.IsViewOnly(r.Context())
	if row.ThreadID != "" {
		th, err := s.db.GetThread(r.Context(), row.ThreadID)
		if err == nil {
			if !s.canAccessThread(c.p, th) {
				writeError(w, http.StatusNotFound, "not_found", "sandbox not found")
				return db.CloudSandboxRow{}, c, false, false
			}
			canEdit := !viewOnly && s.canWriteThread(r.Context(), writerPrincipal(r), th)
			return row, c, canEdit, true
		}
		if !errors.Is(err, db.ErrNotFound) {
			handleDBError(w, err, "could not verify thread access")
			return db.CloudSandboxRow{}, c, false, false
		}
		// Deleted thread: fall back to owner / workspace admin only.
	}
	if c.admin || (c.userID != "" && row.OwnerUserID == c.userID) {
		return row, c, !viewOnly, true
	}
	writeError(w, http.StatusNotFound, "not_found", "sandbox not found")
	return db.CloudSandboxRow{}, c, false, false
}

// cloudWSThreadRevalidator returns a Revalidator that verifies the caller still has access to
// row's thread (and still has write access when the socket was opened with canEdit).
func (s *Server) cloudWSThreadRevalidator(r *http.Request, row db.CloudSandboxRow, c cloudCaller, canEdit bool) realtime.Revalidator {
	if row.ThreadID == "" || s.db == nil {
		return nil
	}
	writerP := writerPrincipal(r)
	return func(ctx context.Context) error {
		th, err := s.db.GetThread(ctx, row.ThreadID)
		if err != nil {
			if errors.Is(err, db.ErrNotFound) {
				return realtime.ErrAccessRevoked
			}
			return err
		}
		if !s.canAccessThread(c.p, th) {
			return realtime.ErrAccessRevoked
		}
		if canEdit && !s.canWriteThread(ctx, writerP, th) {
			return realtime.ErrAccessRevoked
		}
		return nil
	}
}

// recheckCloudSandboxAccess verifies that the caller still holds at least the access level they
// opened the interactive cloud socket with (read access to the thread/sandbox, plus write access
// if the socket opened with openedCanEdit=true). Returns realtime.ErrAccessRevoked when access
// was removed or downgraded from editor to read-only viewer.
func (s *Server) recheckCloudSandboxAccess(ctx context.Context, r *http.Request, sandboxID string, openedCanEdit bool) error {
	if s.db == nil {
		return nil
	}
	c := s.cloudCallerOf(r)
	row, err := s.db.GetCloudSandbox(ctx, sandboxID)
	if err != nil {
		if errors.Is(err, db.ErrNotFound) {
			return realtime.ErrAccessRevoked
		}
		return err
	}
	if row.WorkspaceID != c.workspaceID {
		return realtime.ErrAccessRevoked
	}
	if row.ThreadID != "" {
		th, err := s.db.GetThread(ctx, row.ThreadID)
		if err != nil {
			if errors.Is(err, db.ErrNotFound) {
				return realtime.ErrAccessRevoked
			}
			return err
		}
		if !s.canAccessThread(c.p, th) {
			return realtime.ErrAccessRevoked
		}
		if openedCanEdit && !s.canWriteThread(ctx, writerPrincipal(r), th) {
			return realtime.ErrAccessRevoked
		}
		return nil
	}
	if !(c.admin || (c.userID != "" && row.OwnerUserID == c.userID)) {
		return realtime.ErrAccessRevoked
	}
	return nil
}

// registerCloudWS tracks an active interactive socket so revoking its credential, removing the
// user from the workspace, or revoking thread access/edit closes it immediately (TON-124).
func (s *Server) registerCloudWS(r *http.Request, c cloudCaller, threadID string, recheck realtime.Revalidator, revoke func()) func() {
	return s.cloudWS.add(&cloudWSEntry{
		workspaceID: c.workspaceID,
		userID:      c.userID,
		threadID:    threadID,
		credential:  realtime.CredentialFromContext(r.Context()),
		recheck:     recheck,
		revoke:      revoke,
	})
}

func (s *Server) disconnectCloudWSCredential(credential string) int {
	return s.cloudWS.disconnectCredential(credential)
}

func (s *Server) disconnectCloudWSUser(workspaceID, userID string) int {
	return s.cloudWS.disconnectUser(workspaceID, userID)
}

func (s *Server) disconnectCloudWSUserSessions(userID, keepCredential string) int {
	return s.cloudWS.disconnectUserSessions(userID, keepCredential)
}

func (s *Server) recheckCloudWSThread(threadID string) int {
	return s.cloudWS.recheckThread(context.Background(), threadID)
}

// startCloudWSRevalidator runs wsAuthMiddleware's periodic credential check AND optional extra
// access check (every 30s) until ctx ends. On ErrAccessRevoked (or repeated transient failures),
// it invokes onRevoked and cancel.
func startCloudWSRevalidator(ctx context.Context, r *http.Request, extra realtime.Revalidator, cancel context.CancelFunc, onRevoked func()) {
	credCheck := realtime.RevalidatorFromContext(r.Context())
	if credCheck == nil && extra == nil {
		return
	}
	go func() {
		t := time.NewTicker(realtime.DefaultRecheckInterval)
		defer t.Stop()
		failures := 0
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				rctx, rcancel := context.WithTimeout(ctx, cloudWSRecheckTimeout)
				var err error
				if credCheck != nil {
					err = credCheck(rctx)
				}
				if err == nil && extra != nil {
					err = extra(rctx)
				}
				rcancel()
				if err == nil {
					failures = 0
					continue
				}
				if errors.Is(err, realtime.ErrAccessRevoked) {
					if onRevoked != nil {
						onRevoked()
					}
					cancel()
					return
				}
				failures++
				if failures >= cloudWSRecheckMaxErr {
					if onRevoked != nil {
						onRevoked()
					}
					cancel()
					return
				}
			}
		}
	}()
}

// startCloudWSRevalidatorFor re-checks both the socket's auth credential AND the caller's current
// sandbox/thread read/write access every realtime.DefaultRecheckInterval (30s).
func (s *Server) startCloudWSRevalidatorFor(ctx context.Context, r *http.Request, sandboxID string, openedCanEdit bool, cancel context.CancelFunc, onRevoked func()) {
	var extra realtime.Revalidator
	if sandboxID != "" {
		extra = func(rctx context.Context) error {
			return s.recheckCloudSandboxAccess(rctx, r, sandboxID, openedCanEdit)
		}
	}
	startCloudWSRevalidator(ctx, r, extra, cancel, onRevoked)
}

func cloudWSKeepaliveInterval(idleAfter time.Duration) time.Duration {
	if idleAfter <= 0 {
		return 30 * time.Second
	}
	interval := idleAfter / 2
	if interval > 2*time.Minute {
		interval = 2 * time.Minute
	}
	if interval < time.Second {
		if idleAfter >= 2*time.Second {
			interval = time.Second
		} else if interval < 100*time.Millisecond {
			interval = 100 * time.Millisecond
		}
	}
	return interval
}

// startCloudWSKeepalive refreshes the sandbox's idle timer immediately on connect and periodically
// while an interactive Shell or Desktop WebSocket stays open, preventing idle-reclaim mid-session
// (still bounded by MaxRun). Until ctx ends, the sandbox makes no room for the person's other threads.
func (s *Server) startCloudWSKeepalive(ctx context.Context, sandboxID string) {
	if s.cloud == nil || strings.TrimSpace(sandboxID) == "" {
		return
	}
	interval := cloudWSKeepaliveInterval(s.cloud.Config().IdleAfter)
	touchTimeout := 20 * time.Second
	if interval < touchTimeout {
		touchTimeout = interval
	}
	if touchTimeout < time.Second {
		touchTimeout = time.Second
	}
	touch := func() {
		if ctx.Err() != nil {
			return
		}
		tctx, cancel := context.WithTimeout(ctx, touchTimeout)
		_ = s.cloud.TouchInteractive(tctx, sandboxID)
		cancel()
	}
	closed := s.cloud.Using(sandboxID, time.Duration(shellDetachGraceNS.Load()))
	go func() {
		defer closed()
		touch()
		t := time.NewTicker(interval)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				touch()
			}
		}
	}()
}

// POST /api/threads/{id}/sandbox/wake: wakes a cloud thread's sleeping sandbox or starts a fresh
// one for interactive Shell / Desktop use. Requires thread edit access; never allowed for turn tokens.
// For side threads, resolves and verifies write access on the parent sandbox owner thread so a
// side-thread wake never creates a second billed machine.
func (s *Server) handleWakeThreadSandbox(w http.ResponseWriter, r *http.Request) {
	if auth.FromContext(r.Context()).Kind == auth.PrincipalTurn {
		writeError(w, http.StatusForbidden, "forbidden", "agents can't wake cloud sandboxes interactively")
		return
	}
	th, ok := s.loadWritableThread(w, r, strings.TrimSpace(chi.URLParam(r, "id")))
	if !ok {
		return
	}
	owner := th
	if parentID := strings.TrimSpace(th.ParentThreadID); parentID != "" {
		if parentID == th.ID {
			writeError(w, http.StatusConflict, "parent_thread_unavailable", "side thread parent is invalid")
			return
		}
		parent, ok := s.loadWritableThread(w, r, parentID)
		if !ok {
			return
		}
		if parent.WorkspaceID != th.WorkspaceID {
			writeError(w, http.StatusNotFound, "not_found", "parent thread not found")
			return
		}
		if strings.TrimSpace(parent.ParentThreadID) != "" {
			writeError(w, http.StatusConflict, "parent_thread_unavailable", "nested side threads are not supported")
			return
		}
		owner = parent
	}
	if !isCloudTargetID(owner.TargetID) && owner.RunOn != "cloud" {
		writeError(w, http.StatusBadRequest, "not_cloud_thread", "this thread does not run in the cloud")
		return
	}
	if !s.cloudOn(r.Context()) {
		writeError(w, http.StatusServiceUnavailable, protocol.CloudErrUnavailable, "Cloud is not enabled on this server")
		return
	}
	var in struct {
		Source string `json:"source"` // manual = a click. Pages from before it send nothing
	}
	_ = json.NewDecoder(io.LimitReader(r.Body, 1<<10)).Decode(&in)
	if !s.cloud.CanOpen(in.Source == "manual") {
		writeError(w, http.StatusConflict, "nothing_to_open", "send a message to start this thread's cloud sandbox")
		return
	}
	if live, err := s.db.GetLiveThreadSandbox(r.Context(), owner.ID); err == nil {
		if err := s.cloud.TerminalProblem(live); err != nil {
			writeError(w, http.StatusConflict, "no_terminal", err.Error())
			return
		}
	}
	if s.refusePlace(r.Context(), w, owner.ProjectID, newSandbox) {
		return
	}
	c := s.cloudCallerOf(r)
	req := sandbox.StartRequest{
		WorkspaceID: owner.WorkspaceID,
		OwnerUserID: c.userID,
		ThreadID:    owner.ID,
		ProjectID:   owner.ProjectID,
		Kind:        protocol.CloudSandboxKindThread,
		Branch:      strings.TrimSpace(owner.Branch),
	}
	if owner.ProjectID != "" && s.db != nil {
		if proj, err := s.db.GetProject(r.Context(), owner.ProjectID); err == nil {
			repo := s.CloudRepoInfo(r.Context(), proj)
			req.Repo = repo.Repo
			req.DefaultBranch = repo.DefaultBranch
			if !repo.Enabled {
				req.NoSnapshot = true
			}
		}
		if env, err := s.db.GetEnvironmentByProject(r.Context(), owner.ProjectID); err == nil && strings.TrimSpace(env.Spec.Size) != "" {
			req.Size = strings.TrimSpace(env.Spec.Size)
		}
	}
	if req.Size == "" {
		req.Size = s.cloud.WorkspaceDefaultSize(r.Context(), owner.WorkspaceID)
	}
	row, err := s.cloud.WakeForThread(r.Context(), req, sandbox.Actor{Kind: protocol.CloudActorUser, ID: c.userID})
	if err != nil {
		status := http.StatusBadGateway
		code := "cloud_wake_failed"
		var ge *sandbox.GateError
		if errors.As(err, &ge) {
			code = ge.Code
			switch ge.Code {
			case protocol.CloudErrOutOfCredits:
				status = http.StatusPaymentRequired
			case protocol.CloudErrLimitReached, protocol.CloudErrKeptLimitReached:
				status = http.StatusTooManyRequests
			case protocol.CloudErrUnavailable, protocol.CloudErrFull:
				status = http.StatusServiceUnavailable
			}
		} else if errors.Is(err, db.ErrConflict) {
			status = http.StatusConflict
		}
		writeError(w, status, code, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, s.cloud.View(row))
}
