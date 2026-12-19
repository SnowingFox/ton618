package api

import (
	"context"
	"errors"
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

// Shared WebSocket bridge helpers for interactive cloud sandbox tabs: Shell (TON-224) and Desktop
// (TON-225). Mounted under s.wsAuthMiddleware so upgrades reuse cookie/bearer/?token= auth,
// workspace scoping, rate limiting, and credential revalidation.

const (
	cloudWSReadBufferSize  = 64 * 1024
	cloudWSWriteBufferSize = 64 * 1024
	cloudWSRecheckTimeout  = 10 * time.Second
	cloudWSMaxRecheckFails = 3
)

// cloudWSRegistry tracks active interactive cloud WebSocket sessions so API key revocation,
// sign-out, role demotion, and member removal close them immediately (matching realtime.Hub).
type cloudWSRegistry struct {
	mu    sync.Mutex
	conns map[*cloudWSConn]struct{}
}

type cloudWSConn struct {
	workspaceID string
	userID      string
	credential  string
	threadID    string
	recheck     func(ctx context.Context) error
	revoke      func()
}

func (reg *cloudWSRegistry) register(workspaceID, userID, credential, threadID string, recheck func(ctx context.Context) error, revoke func()) func() {
	c := &cloudWSConn{
		workspaceID: strings.TrimSpace(workspaceID),
		userID:      strings.TrimSpace(userID),
		credential:  strings.TrimSpace(credential),
		threadID:    strings.TrimSpace(threadID),
		recheck:     recheck,
		revoke:      revoke,
	}
	reg.mu.Lock()
	if reg.conns == nil {
		reg.conns = map[*cloudWSConn]struct{}{}
	}
	reg.conns[c] = struct{}{}
	reg.mu.Unlock()
	return func() {
		reg.mu.Lock()
		delete(reg.conns, c)
		reg.mu.Unlock()
	}
}

// recheckThread immediately re-verifies every open cloud WS attached to threadID (e.g. after
// PATCH /api/threads/{id} narrows visibility or removes an editor) and closes revoked sockets.
func (reg *cloudWSRegistry) recheckThread(ctx context.Context, threadID string) int {
	threadID = strings.TrimSpace(threadID)
	if threadID == "" {
		return 0
	}
	var cands []*cloudWSConn
	reg.mu.Lock()
	for c := range reg.conns {
		if c.threadID == threadID && c.recheck != nil {
			cands = append(cands, c)
		}
	}
	reg.mu.Unlock()
	closed := 0
	for _, c := range cands {
		if err := c.recheck(ctx); errors.Is(err, realtime.ErrAccessRevoked) {
			reg.mu.Lock()
			delete(reg.conns, c)
			reg.mu.Unlock()
			c.revoke()
			closed++
		}
	}
	return closed
}

func (reg *cloudWSRegistry) disconnectCredential(credential string) int {
	credential = strings.TrimSpace(credential)
	if credential == "" {
		return 0
	}
	var hit []*cloudWSConn
	reg.mu.Lock()
	for c := range reg.conns {
		if c.credential == credential {
			hit = append(hit, c)
			delete(reg.conns, c)
		}
	}
	reg.mu.Unlock()
	for _, c := range hit {
		c.revoke()
	}
	return len(hit)
}

func (reg *cloudWSRegistry) disconnectUser(workspaceID, userID string) int {
	workspaceID, userID = strings.TrimSpace(workspaceID), strings.TrimSpace(userID)
	if workspaceID == "" || userID == "" {
		return 0
	}
	var hit []*cloudWSConn
	reg.mu.Lock()
	for c := range reg.conns {
		if c.workspaceID == workspaceID && c.userID == userID {
			hit = append(hit, c)
			delete(reg.conns, c)
		}
	}
	reg.mu.Unlock()
	for _, c := range hit {
		c.revoke()
	}
	return len(hit)
}

func (reg *cloudWSRegistry) disconnectUserSessions(userID, keepCredential string) int {
	userID, keepCredential = strings.TrimSpace(userID), strings.TrimSpace(keepCredential)
	if userID == "" {
		return 0
	}
	var hit []*cloudWSConn
	reg.mu.Lock()
	for c := range reg.conns {
		if c.userID == userID && strings.HasPrefix(c.credential, "sess:") && c.credential != keepCredential {
			hit = append(hit, c)
			delete(reg.conns, c)
		}
	}
	reg.mu.Unlock()
	for _, c := range hit {
		c.revoke()
	}
	return len(hit)
}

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

// authorizeCloudSandboxWS verifies the caller may open an interactive session (Shell / Desktop)
// on sandboxID. Turn tokens are always refused (403). Thread sandboxes require thread read access
// (404 otherwise), with canEdit = thread write access && !viewOnly; non-thread sandboxes require
// sandbox owner or workspace admin.
func (s *Server) authorizeCloudSandboxWS(w http.ResponseWriter, r *http.Request, sandboxID string) (db.CloudSandboxRow, cloudCaller, bool, bool) {
	c := s.cloudCallerOf(r)
	if c.p.Kind == auth.PrincipalTurn || c.turnThread != "" {
		writeError(w, http.StatusForbidden, "forbidden", "agents can't open interactive cloud sessions")
		return db.CloudSandboxRow{}, c, false, false
	}
	if s.cloud == nil || s.db == nil {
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
		if err != nil || !s.canAccessThread(c.p, th) {
			writeError(w, http.StatusNotFound, "not_found", "sandbox not found")
			return db.CloudSandboxRow{}, c, false, false
		}
		canEdit := !viewOnly && s.canWriteThread(r.Context(), writerPrincipal(r), th)
		return row, c, canEdit, true
	}
	if c.admin || (c.userID != "" && row.OwnerUserID == c.userID) {
		return row, c, !viewOnly, true
	}
	writeError(w, http.StatusNotFound, "not_found", "sandbox not found")
	return db.CloudSandboxRow{}, c, false, false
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

// startCloudWSRevalidator re-checks both the socket's auth credential AND the caller's current
// thread/sandbox read/write access every realtime.DefaultRecheckInterval (30s), invoking onRevoked
// + cancel on credential revocation, member removal, thread visibility revocation, or editor->viewer
// downgrade.
func (s *Server) startCloudWSRevalidator(ctx context.Context, r *http.Request, cancel context.CancelFunc, onRevoked func()) {
	s.startCloudWSRevalidatorFor(ctx, r, "", false, cancel, onRevoked)
}

func (s *Server) startCloudWSRevalidatorFor(ctx context.Context, r *http.Request, sandboxID string, openedCanEdit bool, cancel context.CancelFunc, onRevoked func()) {
	recheck := realtime.RevalidatorFromContext(r.Context())
	if recheck == nil && sandboxID == "" {
		return
	}
	go func() {
		t := time.NewTicker(realtime.DefaultRecheckInterval)
		defer t.Stop()
		fails := 0
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				rctx, rcancel := context.WithTimeout(ctx, cloudWSRecheckTimeout)
				var err error
				if recheck != nil {
					err = recheck(rctx)
				}
				if err == nil && sandboxID != "" {
					err = s.recheckCloudSandboxAccess(rctx, r, sandboxID, openedCanEdit)
				}
				rcancel()
				if err == nil {
					fails = 0
					continue
				}
				if errors.Is(err, realtime.ErrAccessRevoked) {
					if onRevoked != nil {
						onRevoked()
					}
					cancel()
					return
				}
				fails++
				if fails >= cloudWSMaxRecheckFails {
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

// startCloudWSKeepalive periodically touches a sandbox's idle clock while an interactive
// WebSocket session (Shell or Desktop) stays connected.
func (s *Server) startCloudWSKeepalive(ctx context.Context, sandboxID string) {
	if s.cloud == nil || strings.TrimSpace(sandboxID) == "" {
		return
	}
	interval := s.cloud.Config().IdleAfter / 2
	if interval < 30*time.Second {
		interval = 30 * time.Second
	}
	if interval > 2*time.Minute {
		interval = 2 * time.Minute
	}
	go func() {
		t := time.NewTicker(interval)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				kctx, kcancel := context.WithTimeout(ctx, 20*time.Second)
				_ = s.cloud.TouchInteractive(kctx, sandboxID)
				kcancel()
			}
		}
	}()
}

// POST /api/threads/{id}/sandbox/wake: wakes a paused sandbox or starts a fresh cloud sandbox
// for a cloud thread so Shell / Desktop can connect without sending an agent message first.
// Requires thread write access; never allowed for turn tokens.
func (s *Server) handleWakeThreadSandbox(w http.ResponseWriter, r *http.Request) {
	if auth.FromContext(r.Context()).Kind == auth.PrincipalTurn {
		writeError(w, http.StatusForbidden, "forbidden", "agents can't wake cloud sandboxes")
		return
	}
	th, ok := s.loadWritableThread(w, r, strings.TrimSpace(chi.URLParam(r, "id")))
	if !ok {
		return
	}
	if !isCloudTargetID(th.TargetID) && th.RunOn != "cloud" {
		writeError(w, http.StatusBadRequest, "not_cloud_thread", "this thread does not run in Cloud")
		return
	}
	if !s.cloudEnabled() {
		writeError(w, http.StatusServiceUnavailable, protocol.CloudErrUnavailable, "Cloud is not enabled on this server")
		return
	}
	req := sandbox.StartRequest{
		WorkspaceID: th.WorkspaceID,
		OwnerUserID: s.callerUserID(r),
		ThreadID:    th.ID,
		ProjectID:   th.ProjectID,
		Kind:        protocol.CloudSandboxKindThread,
		Branch:      strings.TrimSpace(th.Branch),
	}
	if th.ProjectID != "" && s.db != nil {
		if proj, err := s.db.GetProject(r.Context(), th.ProjectID); err == nil {
			repo := s.CloudRepoInfo(r.Context(), proj)
			req.Repo = repo.Repo
			req.DefaultBranch = repo.DefaultBranch
			if !repo.Enabled {
				req.NoSnapshot = true
			}
		}
		if env, err := s.db.GetEnvironmentByProject(r.Context(), th.ProjectID); err == nil && strings.TrimSpace(env.Spec.Size) != "" {
			req.Size = strings.TrimSpace(env.Spec.Size)
		}
	}
	if req.Size == "" {
		req.Size = s.cloud.WorkspaceDefaultSize(r.Context(), th.WorkspaceID)
	}
	row, err := s.cloud.WakeForThread(r.Context(), req)
	if err != nil {
		status := http.StatusBadGateway
		code := "cloud_wake_failed"
		var ge *sandbox.GateError
		if errors.As(err, &ge) {
			code = ge.Code
			switch ge.Code {
			case protocol.CloudErrOutOfCredits:
				status = http.StatusPaymentRequired
			case protocol.CloudErrLimitReached:
				status = http.StatusTooManyRequests
			case protocol.CloudErrUnavailable:
				status = http.StatusServiceUnavailable
			}
		}
		writeError(w, status, code, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, s.cloud.View(row))
}
