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

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/realtime"
	"github.com/SnowingFox/ton618/server/internal/sandbox"
)

// Remote desktop for cloud sandboxes (TON-225):
//   - POST /api/cloud/sandboxes/{id}/desktop/start: starts the on-demand XFCE + VNC + websockify
//     stack inside the sandbox via envd (idempotent; resumes paused sandboxes for editors;
//     read-only viewers only connect if the desktop is already running).
//   - GET /ws/cloud/sandboxes/{id}/desktop: authenticated WebSocket proxy from the browser's
//     noVNC client to the sandbox's websockify port via E2B port routing (<port>-<id>.<domain>
//     or E2B_SANDBOX_URL with E2b-Sandbox-Id + E2b-Sandbox-Port + e2b-traffic-access-token).
//     Provider tokens never leave the server; read-only viewers are enforced server-side via
//     rfbViewOnlyFilter.

// POST /api/cloud/sandboxes/{id}/desktop/start
func (s *Server) handleStartCloudDesktop(w http.ResponseWriter, r *http.Request) {
	sandboxID := strings.TrimSpace(chi.URLParam(r, "id"))
	row, _, canEdit, ok := s.authorizeCloudSandboxWS(w, r, sandboxID)
	if !ok {
		return
	}
	var in struct {
		Width  int `json:"width"`
		Height int `json:"height"`
	}
	if r.ContentLength != 0 {
		if err := decodeJSON(r, &in); err != nil {
			writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
			return
		}
	}

	var (
		st  sandbox.DesktopStatus
		err error
	)
	if canEdit {
		st, err = s.cloud.EnsureDesktop(r.Context(), row.ID, in.Width, in.Height)
	} else {
		// Viewers cannot start processes or resume paused sandboxes; they may attach read-only
		// when the desktop stack is already up on a running sandbox.
		if row.State != protocol.CloudSandboxRunning {
			writeError(w, http.StatusForbidden, "forbidden", "Only people who can edit this thread can start the desktop.")
			return
		}
		st, err = s.cloud.CheckDesktopStatus(r.Context(), row.ID)
		if errors.Is(err, sandbox.ErrDesktopNotRunning) {
			writeError(w, http.StatusForbidden, "desktop_not_running", "Desktop isn't running yet. Ask someone who can edit this thread to start it.")
			return
		}
	}
	if err != nil {
		switch {
		case errors.Is(err, sandbox.ErrDesktopUnsupported), errors.Is(err, sandbox.ErrPortsUnsupported):
			writeError(w, http.StatusNotImplemented, "desktop_unsupported", err.Error())
		case errors.Is(err, db.ErrNotFound):
			writeError(w, http.StatusNotFound, "not_found", "machine not found")
		case errors.Is(err, db.ErrConflict):
			writeError(w, http.StatusConflict, "sandbox_not_running", err.Error())
		default:
			writeError(w, http.StatusBadGateway, "desktop_start_failed", err.Error())
		}
		return
	}

	writeJSON(w, http.StatusOK, protocol.CloudDesktopSession{
		Ready:    st.Running,
		Port:     st.WSPort,
		WSPath:   st.WSPath,
		Display:  st.Display,
		Width:    st.Width,
		Height:   st.Height,
		ViewOnly: !canEdit,
	})
}

// POST /api/cloud/sandboxes/{id}/desktop/resize: resizes the running remote desktop to follow
// the user's pane dimensions (editors only; debounced on the client).
func (s *Server) handleResizeCloudDesktop(w http.ResponseWriter, r *http.Request) {
	sandboxID := strings.TrimSpace(chi.URLParam(r, "id"))
	row, _, canEdit, ok := s.authorizeCloudSandboxWS(w, r, sandboxID)
	if !ok {
		return
	}
	if !canEdit {
		writeError(w, http.StatusForbidden, "forbidden", "Only people who can edit this thread can resize the desktop.")
		return
	}
	var in struct {
		Width  int `json:"width"`
		Height int `json:"height"`
	}
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	if in.Width <= 0 || in.Height <= 0 {
		writeError(w, http.StatusBadRequest, "validation_error", "width and height must be positive")
		return
	}
	st, err := s.cloud.ResizeDesktop(r.Context(), row.ID, in.Width, in.Height)
	if err != nil {
		switch {
		case errors.Is(err, sandbox.ErrDesktopUnsupported), errors.Is(err, sandbox.ErrPortsUnsupported):
			writeError(w, http.StatusNotImplemented, "desktop_unsupported", err.Error())
		case errors.Is(err, sandbox.ErrDesktopNotRunning):
			writeError(w, http.StatusConflict, "desktop_not_running", err.Error())
		case errors.Is(err, db.ErrNotFound):
			writeError(w, http.StatusNotFound, "not_found", "machine not found")
		case errors.Is(err, db.ErrConflict):
			writeError(w, http.StatusConflict, "sandbox_not_running", err.Error())
		default:
			writeError(w, http.StatusBadGateway, "desktop_resize_failed", err.Error())
		}
		return
	}
	writeJSON(w, http.StatusOK, protocol.CloudDesktopSession{
		Ready:    st.Running,
		Port:     st.WSPort,
		WSPath:   st.WSPath,
		Display:  st.Display,
		Width:    st.Width,
		Height:   st.Height,
		ViewOnly: false,
	})
}

// GET /ws/cloud/sandboxes/{id}/desktop (mounted under s.wsAuthMiddleware)
func (s *Server) handleCloudDesktopWS(w http.ResponseWriter, r *http.Request) {
	sandboxID := strings.TrimSpace(chi.URLParam(r, "id"))
	row, caller, canEdit, ok := s.authorizeCloudSandboxWS(w, r, sandboxID)
	if !ok {
		return
	}
	// Enforce browser Origin BEFORE touching the sandbox provider or dialing upstream so a
	// cross-site page can never trigger Ensure/Connect, upstream dials, or capability updates.
	originCheck := s.cloudWSUpgrader()
	if !originCheck.CheckOrigin(r) {
		writeError(w, http.StatusForbidden, "origin_rejected", "origin is not allowed")
		return
	}
	if row.State != protocol.CloudSandboxRunning {
		writeError(w, http.StatusConflict, "sandbox_not_running", "sandbox is not running")
		return
	}

	target, err := s.cloud.DesktopPortTarget(r.Context(), row.ID, sandbox.DefaultDesktopWSPath, 0)
	if err != nil {
		switch {
		case errors.Is(err, sandbox.ErrDesktopUnsupported), errors.Is(err, sandbox.ErrPortsUnsupported):
			writeError(w, http.StatusNotImplemented, "desktop_unsupported", err.Error())
		case errors.Is(err, sandbox.ErrDesktopNotRunning):
			writeError(w, http.StatusConflict, "desktop_not_running", err.Error())
		case errors.Is(err, db.ErrConflict):
			writeError(w, http.StatusConflict, "sandbox_not_running", err.Error())
		default:
			writeError(w, http.StatusBadGateway, "desktop_proxy_failed", "couldn't resolve desktop target")
		}
		return
	}

	// Dial upstream BEFORE upgrading the browser connection so upstream errors (port closed,
	// sandbox gone, refused) surface as clean HTTP statuses instead of silent socket drops.
	reqSubprotos := websocket.Subprotocols(r)
	dialer := websocket.Dialer{
		Proxy:            http.ProxyFromEnvironment,
		HandshakeTimeout: 15 * time.Second,
		ReadBufferSize:   cloudWSReadBufferSize,
		WriteBufferSize:  cloudWSWriteBufferSize,
		Subprotocols:     reqSubprotos,
		TLSClientConfig:  target.TLSConfig,
	}
	dctx, dcancel := context.WithTimeout(r.Context(), 15*time.Second)
	upConn, upResp, derr := dialer.DialContext(dctx, target.URL, target.Headers)
	dcancel()
	if upResp != nil && upResp.Body != nil {
		_ = upResp.Body.Close()
	}
	if derr != nil {
		// Never include target.Headers (e2b-traffic-access-token) or internal details in the client error.
		// Only mark the service's Desktop capability unavailable when the upstream proxy clearly
		// rejected WebSocket Upgrade (426 Upgrade Required, OR 404 after confirming the sandbox's
		// desktop stack IS actually running — preventing a per-sandbox 404 from disabling Desktop
		// globally).
		if upResp != nil {
			upgradeRejected := upResp.StatusCode == http.StatusUpgradeRequired
			if upResp.StatusCode == http.StatusNotFound {
				if st, serr := s.cloud.CheckDesktopStatus(r.Context(), row.ID); serr == nil && st.Running {
					upgradeRejected = true
				}
			}
			if upgradeRejected {
				s.cloud.MarkDesktopUnavailable(r.Context(), row.ServiceID)
				writeError(w, http.StatusNotImplemented, "desktop_unsupported", "Desktop is not available on this provider (WebSocket upgrade was rejected).")
				return
			}
		}
		writeError(w, http.StatusBadGateway, "desktop_upstream_unavailable", "couldn't connect to the sandbox desktop")
		return
	}
	defer upConn.Close()

	var upgrader websocket.Upgrader
	if sp := upConn.Subprotocol(); sp != "" {
		upgrader = s.cloudWSUpgrader(sp)
	} else {
		upgrader = s.cloudWSUpgrader()
	}
	clientConn, err := upgrader.Upgrade(w, r, nil)
	if err != nil {
		return
	}
	defer clientConn.Close()
	clientConn.SetReadLimit(4 << 20)

	// Audit open + close events in the sandbox timeline.
	openedAt := time.Now()
	_ = s.cloud.AppendEvent(context.Background(), db.CloudEventRow{
		SandboxID: row.ID,
		Type:      protocol.CloudEventDesktopOpened,
		ActorKind: protocol.CloudActorUser,
		ActorID:   caller.userID,
		Data:      map[string]any{"view_only": !canEdit},
	})
	defer func() {
		_ = s.cloud.AppendEvent(context.Background(), db.CloudEventRow{
			SandboxID: row.ID,
			Type:      protocol.CloudEventDesktopClosed,
			ActorKind: protocol.CloudActorUser,
			ActorID:   caller.userID,
			Data:      map[string]any{"duration_ms": time.Since(openedAt).Milliseconds()},
		})
	}()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	var clientWriteMu sync.Mutex
	writeClient := func(msgType int, data []byte) error {
		clientWriteMu.Lock()
		defer clientWriteMu.Unlock()
		_ = clientConn.SetWriteDeadline(time.Now().Add(30 * time.Second))
		return clientConn.WriteMessage(msgType, data)
	}
	closeClient := func(code int, reason string) {
		clientWriteMu.Lock()
		_ = clientConn.WriteControl(websocket.CloseMessage, websocket.FormatCloseMessage(code, reason), time.Now().Add(2*time.Second))
		clientWriteMu.Unlock()
		_ = clientConn.Close()
		_ = upConn.Close()
	}

	// Register socket for immediate close on API key revoke, sign-out, role change, member removal,
	// or thread sharing/editor downgrade.
	recheckAccess := func(rctx context.Context) error {
		return s.recheckCloudSandboxAccess(rctx, r, row.ID, canEdit)
	}
	untrack := s.cloudWS.register(caller.workspaceID, caller.userID, realtime.CredentialFromContext(r.Context()), row.ThreadID, recheckAccess, func() {
		closeClient(realtime.CloseAccessRevoked, "access revoked")
		cancel()
	})
	defer untrack()

	// Periodic credential + thread permission revalidation (closes with 4403 if revoked or downgraded).
	s.startCloudWSRevalidatorFor(ctx, r, row.ID, canEdit, cancel, func() {
		closeClient(realtime.CloseAccessRevoked, "access revoked")
	})
	// Refresh sandbox idle clock while desktop stays open.
	s.startCloudWSKeepalive(ctx, row.ID)

	// Close both ends as soon as ctx is cancelled.
	go func() {
		<-ctx.Done()
		_ = clientConn.Close()
		_ = upConn.Close()
	}()

	// Pump upstream VNC -> browser.
	errCh := make(chan error, 2)
	go func() {
		for {
			msgType, payload, rerr := upConn.ReadMessage()
			if rerr != nil {
				errCh <- rerr
				return
			}
			if werr := writeClient(msgType, payload); werr != nil {
				errCh <- werr
				return
			}
		}
	}()

	// Pump browser -> upstream VNC (with strict server-side view-only filter for !canEdit).
	go func() {
		var filter *rfbViewOnlyFilter
		if !canEdit {
			filter = &rfbViewOnlyFilter{}
		}
		for {
			msgType, payload, rerr := clientConn.ReadMessage()
			if rerr != nil {
				errCh <- rerr
				return
			}
			if filter != nil {
				if msgType != websocket.BinaryMessage {
					continue
				}
				filtered, ferr := filter.Feed(payload)
				if ferr != nil {
					closeClient(websocket.ClosePolicyViolation, "view-only session")
					errCh <- ferr
					return
				}
				if len(filtered) == 0 {
					continue
				}
				payload = filtered
			}
			_ = upConn.SetWriteDeadline(time.Now().Add(30 * time.Second))
			if werr := upConn.WriteMessage(msgType, payload); werr != nil {
				errCh <- werr
				return
			}
		}
	}()

	<-errCh
	cancel()
}
