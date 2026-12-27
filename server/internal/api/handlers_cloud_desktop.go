package api

import (
	"bytes"
	"context"
	"errors"
	"io"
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

const (
	// 16 MiB upstream VNC message budget: fits a 4K raw framebuffer rect while bounding
	// server memory against a malicious sandbox sending unbounded fragmented frames.
	defaultDesktopUpstreamMaxMessageBytes int64 = 16 << 20
	desktopClientMaxMessageBytes          int64 = 4 << 20
	desktopCopyBufBytes                         = 64 << 10
)

var (
	desktopUpstreamMaxMessageBytes int64 = defaultDesktopUpstreamMaxMessageBytes
	desktopWSReadDeadline                = cloudWSReadDeadline
	desktopWSPingPeriod                  = cloudWSPingPeriod
	desktopWSWriteDeadline               = cloudWSWriteDeadline
)

// Remote desktop for cloud sandboxes (TON-225):
//   - POST /api/cloud/sandboxes/{id}/desktop/start: starts the on-demand XFCE + VNC + websockify
//     stack inside the sandbox via envd (idempotent; resumes a paused sandbox).
//   - GET /ws/cloud/sandboxes/{id}/desktop: authenticated WebSocket proxy from the browser's
//     noVNC client to the sandbox's websockify port via E2B port routing (<port>-<id>.<domain>
//     or E2B_SANDBOX_URL with E2b-Sandbox-Id + E2b-Sandbox-Port + e2b-traffic-access-token).
//     Provider tokens never leave the server.
//
// Starting, resizing and watching it need the right to write in the thread (TON-458): a screen can show
// passwords. So the server lets nobody in who may only read.

func (s *Server) authorizeCloudDesktop(w http.ResponseWriter, r *http.Request, sandboxID string) (db.CloudSandboxRow, cloudCaller, bool) {
	row, caller, mayWrite, ok := s.authorizeCloudSandboxWS(w, r, sandboxID)
	if ok && !mayWrite {
		writeError(w, http.StatusForbidden, "read_only", "Only people who can edit this thread can use its desktop.")
	}
	return row, caller, ok && mayWrite
}

// POST /api/cloud/sandboxes/{id}/desktop/start
func (s *Server) handleStartCloudDesktop(w http.ResponseWriter, r *http.Request) {
	sandboxID := strings.TrimSpace(chi.URLParam(r, "id"))
	row, _, ok := s.authorizeCloudDesktop(w, r, sandboxID)
	if !ok {
		return
	}
	var in struct {
		Width  int  `json:"width"`
		Height int  `json:"height"`
		Asked  bool `json:"asked"` // somebody clicked for it. Without that it wakes nothing
	}
	if r.ContentLength != 0 {
		if err := decodeJSON(r, &in); err != nil {
			writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
			return
		}
	}

	ctx := r.Context()
	if !in.Asked {
		ctx = sandbox.AttachOnly(ctx)
	}
	st, err := s.cloud.EnsureDesktop(ctx, row.ID, in.Width, in.Height)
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
		Ready:   st.Running,
		Port:    st.WSPort,
		WSPath:  st.WSPath,
		Display: st.Display,
		Width:   st.Width,
		Height:  st.Height,
	})
}

// POST /api/cloud/sandboxes/{id}/desktop/resize: resizes the running remote desktop to follow
// the user's pane dimensions (debounced on the client).
func (s *Server) handleResizeCloudDesktop(w http.ResponseWriter, r *http.Request) {
	sandboxID := strings.TrimSpace(chi.URLParam(r, "id"))
	row, _, ok := s.authorizeCloudDesktop(w, r, sandboxID)
	if !ok {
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
		Ready:   st.Running,
		Port:    st.WSPort,
		WSPath:  st.WSPath,
		Display: st.Display,
		Width:   st.Width,
		Height:  st.Height,
	})
}

// GET /ws/cloud/sandboxes/{id}/desktop (mounted under s.wsAuthMiddleware)
func (s *Server) handleCloudDesktopWS(w http.ResponseWriter, r *http.Request) {
	sandboxID := strings.TrimSpace(chi.URLParam(r, "id"))
	row, caller, ok := s.authorizeCloudDesktop(w, r, sandboxID)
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
	if row.ShownState() != protocol.CloudSandboxRunning {
		writeError(w, http.StatusConflict, "sandbox_not_running", "sandbox is not running")
		return
	}

	attach := r.Context()
	if !askedFor(r) {
		attach = sandbox.AttachOnly(attach)
	}
	target, err := s.cloud.DesktopPortTarget(attach, row.ID, sandbox.DefaultDesktopWSPath, 0)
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
		// Keep upstream dial failures strictly local to this request: a single sandbox controls its
		// own port 6080 listener and must never disable Desktop globally for the service.
		if upResp != nil && (upResp.StatusCode == http.StatusUnauthorized || upResp.StatusCode == http.StatusForbidden) {
			// Drop cached Conn so the next connect refreshes TrafficAccessToken from the provider.
			s.cloud.InvalidateConn(row.ID)
		}
		if upResp != nil && upResp.StatusCode == http.StatusUpgradeRequired {
			writeError(w, http.StatusBadGateway, "desktop_upgrade_rejected", "couldn't upgrade connection to the sandbox desktop")
			return
		}
		writeError(w, http.StatusBadGateway, "desktop_upstream_unavailable", "couldn't connect to the sandbox desktop")
		return
	}
	defer upConn.Close()
	upConn.SetReadLimit(desktopUpstreamMaxMessageBytes)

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
	clientConn.SetReadLimit(desktopClientMaxMessageBytes)

	readDeadline := desktopWSReadDeadline
	pingPeriod := desktopWSPingPeriod
	writeDeadline := desktopWSWriteDeadline
	_ = clientConn.SetReadDeadline(time.Now().Add(readDeadline))
	clientConn.SetPongHandler(func(string) error {
		_ = clientConn.SetReadDeadline(time.Now().Add(readDeadline))
		return nil
	})

	// Audit open + close events in the sandbox timeline.
	openedAt := time.Now()
	_ = s.cloud.AppendEvent(context.Background(), db.CloudEventRow{
		SandboxID: row.ID,
		Type:      protocol.CloudEventDesktopOpened,
		ActorKind: protocol.CloudActorUser,
		ActorID:   caller.userID,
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

	// WriteControl is safe to call concurrently with the single data writer goroutine in
	// gorilla/websocket, so closeClient never blocks on a stalled upstream frame read.
	var closeOnce sync.Once
	closeClient := func(code int, reason string) {
		closeOnce.Do(func() {
			_ = clientConn.WriteControl(websocket.CloseMessage, websocket.FormatCloseMessage(code, reason), time.Now().Add(2*time.Second))
			_ = clientConn.Close()
			_ = upConn.Close()
		})
	}

	// Register socket for immediate close on API key revoke, sign-out, role change, member removal,
	// or thread sharing/editor downgrade.
	recheckAccess := func(rctx context.Context) error {
		return s.recheckCloudSandboxAccess(rctx, r, row.ID)
	}
	untrack := s.cloudWS.register(caller.workspaceID, caller.userID, realtime.CredentialFromContext(r.Context()), row.ThreadID, row.ID, recheckAccess, func() {
		closeClient(realtime.CloseAccessRevoked, "access revoked")
		cancel()
	})
	defer untrack()

	// Periodic credential + thread permission revalidation (closes with 4403 if revoked or downgraded).
	s.startCloudWSRevalidatorFor(ctx, r, row.ID, cancel, func() {
		closeClient(realtime.CloseAccessRevoked, "access revoked")
	})
	var clientWrites sync.Mutex // the frames of the desktop, and what we have to say
	tell := func(msg shellControlMsg, gone bool) {
		clientWrites.Lock()
		_ = clientConn.SetWriteDeadline(time.Now().Add(writeDeadline))
		err := clientConn.WriteJSON(msg) // noVNC takes no notice of a text frame
		clientWrites.Unlock()
		if err != nil || gone {
			closeClient(websocket.CloseNormalClosure, msg.Code)
			cancel()
		}
	}
	screen := s.cloud.OpenScreen(ctx, row.ID, sandbox.ScreenOptions{Desktop: true, Asked: askedFor(r), Grace: time.Duration(shellDetachGraceNS.Load()), Tell: func(n sandbox.ScreenNews) { tell(sleepNews(n)) }})

	// Close both ends as soon as ctx is cancelled.
	go func() {
		<-ctx.Done()
		_ = clientConn.Close()
		_ = upConn.Close()
	}()

	// Periodic WebSocket ping to detect half-open / slept browser connections and stop keepalives.
	pingDone := make(chan struct{})
	go func() {
		defer close(pingDone)
		t := time.NewTicker(pingPeriod)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				if err := clientConn.WriteControl(websocket.PingMessage, nil, time.Now().Add(writeDeadline)); err != nil {
					cancel()
					return
				}
			}
		}
	}()

	// Pump upstream VNC -> browser by streaming NextReader/NextWriter with a bounded 64 KiB buffer
	// so large frames are never buffered whole in server memory.
	errCh := make(chan error, 2)
	upDone := make(chan struct{})
	go func() {
		defer close(upDone)
		buf := make([]byte, desktopCopyBufBytes)
		for {
			msgType, r, rerr := upConn.NextReader()
			if rerr != nil {
				if errors.Is(rerr, websocket.ErrReadLimit) {
					closeClient(websocket.CloseMessageTooBig, "upstream frame too large")
				}
				errCh <- rerr
				return
			}
			n, cerr := copyDesktopFrame(clientConn, &clientWrites, msgType, r, buf)
			screen.Output(int(n))
			if cerr != nil {
				if errors.Is(cerr, websocket.ErrReadLimit) {
					closeClient(websocket.CloseMessageTooBig, "upstream frame too large")
				}
				errCh <- cerr
				return
			}
		}
	}()

	// Pump browser -> upstream VNC .
	clientDone := make(chan struct{})
	go func() {
		defer close(clientDone)
		buf := make([]byte, desktopCopyBufBytes)
		for {
			msgType, r, rerr := clientConn.NextReader()
			if rerr != nil {
				errCh <- rerr
				return
			}
			_ = clientConn.SetReadDeadline(time.Now().Add(readDeadline))
			if msgType == websocket.TextMessage { // from the page and not from its viewer: somebody wants it to stay awake
				if _, cerr := io.Copy(io.Discard, r); cerr != nil {
					errCh <- cerr
					return
				}
				screen.Input()
				continue
			}
			var kind [1]byte
			if n, _ := io.ReadFull(r, kind[:]); n == 1 {
				if isDesktopInput(kind[0]) {
					if !screen.Input() { // it goes to sleep, and the last key or click went nowhere
						msg := asleepMsg
						msg.Unsent = true
						tell(msg, true)
						errCh <- sandbox.ErrAsleep
						return
					}
				} else if kind[0] == rfbSetSize {
					screen.Redrawn()
				}
				r = io.MultiReader(bytes.NewReader(kind[:]), r)
			}
			if _, cerr := copyDesktopFrame(upConn, nil, msgType, r, buf); cerr != nil {
				errCh <- cerr
				return
			}
		}
	}()

	<-errCh
	cancel()
	<-upDone
	<-clientDone
	<-pingDone
}

// copyDesktopFrame passes one frame on without holding it whole. writes is nil when nobody else writes to the connection.
func copyDesktopFrame(to *websocket.Conn, writes *sync.Mutex, msgType int, from io.Reader, buf []byte) (int64, error) {
	if writes != nil {
		writes.Lock()
		defer writes.Unlock()
	}
	_ = to.SetWriteDeadline(time.Now().Add(30 * time.Second))
	w, err := to.NextWriter(msgType)
	if err != nil {
		return 0, err
	}
	n, err := io.CopyBuffer(w, from, buf)
	if err != nil {
		return n, err
	}
	return n, w.Close()
}
