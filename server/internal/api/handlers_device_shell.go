package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/gorilla/websocket"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/node"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/realtime"
	"github.com/SnowingFox/ton618/server/internal/target"
	"github.com/SnowingFox/ton618/server/internal/telemetry"
)

// Interactive Device Shell PTY WebSocket handler (TON-246):
//   browser ⇄ ton618-server (GET /ws/threads/{id}/shell) ⇄ ton618-daemon (node.pty.*) / EmbeddedLocalNode.
//
// Security invariants:
//   - Authenticated human callers only (turn/node tokens refused; same-origin WS check).
//   - Thread edit access required (can_edit; view-only callers and view-only API keys get 403 read_only).
//   - Personal device owner check: a member can NEVER open a shell on another member's personal device.
//   - Target/node is derived strictly from the thread's own target (no client-chosen node/target).
//   - One active shell session cap per (thread, user); idle timeout closes unused PTYs.
//   - Live credential, thread-access, target-change, and device-access revocation closes WS + kills PTY.
//   - Keystrokes and PTY output are NEVER logged or written to audit details.

func (s *Server) auditDeviceShell(wsID, actorKind, actorID, action, threadID string, detail map[string]any) {
	if s.telemetry == nil {
		return
	}
	if wsID == "" {
		wsID = s.workspaceID
	}
	if actorID == "" {
		actorID = actorKind
	}
	s.telemetry.Audit(telemetry.AuditEntry{
		Time:        time.Now().UTC(),
		WorkspaceID: wsID,
		ActorKind:   actorKind,
		ActorID:     actorID,
		Action:      action,
		Resource:    "thread:" + threadID,
		Outcome:     "allowed",
		Detail:      detail,
	})
}

func (s *Server) recordDeviceShellClosed(rec deviceShellCloseRecord) {
	detail := map[string]any{
		"threadId":   rec.threadID,
		"nodeId":     rec.nodeID,
		"targetId":   rec.targetID,
		"pid":        rec.pid,
		"durationMs": time.Since(rec.openedAt).Milliseconds(),
		"reason":     rec.reason,
	}
	if rec.exitCode != nil {
		detail["exitCode"] = *rec.exitCode
	}
	if rec.reconnects > 0 {
		detail["reconnects"] = rec.reconnects
	}
	s.auditDeviceShell(rec.workspaceID, rec.actorKind, rec.actorID, "device_shell.closed", rec.threadID, detail)
}

// threadShellCwd is where a person's shell opens: the folder the thread's turns use. When its
// project has none on the device, the shell opens in the device's default folder, so the person
// can look around and connect it.
func (s *Server) threadShellCwd(ctx context.Context, th protocol.Thread, tgt protocol.ExecutionTarget) string {
	var execTarget target.ExecutionTarget
	if rt, ok := s.resolveTargetNode(tgt); ok {
		execTarget, _ = rt.Target(tgt)
	}
	folder, err := s.folderRules().ThreadFolder(ctx, th, tgt, execTarget)
	if err != nil || folder.Cwd == "" || strings.ContainsAny(folder.Cwd, "\x00\r\n") {
		return strings.TrimSpace(tgt.DefaultCwd)
	}
	return folder.Cwd
}

func (s *Server) canonicalShellUserID(p auth.Principal) string {
	if uid := strings.TrimSpace(p.UserID); uid != "" {
		return uid
	}
	if p.Kind == auth.PrincipalLocalOwner && strings.TrimSpace(s.userID) != "" {
		return strings.TrimSpace(s.userID)
	}
	return string(p.Kind)
}

// GET /ws/threads/{id}/shell
func (s *Server) handleDeviceThreadShellWS(w http.ResponseWriter, r *http.Request) {
	threadID := strings.TrimSpace(chi.URLParam(r, "id"))
	p := auth.FromContext(r.Context())
	if p.Kind == auth.PrincipalTurn || strings.TrimSpace(p.ThreadID) != "" {
		s.auditDenied(r, p, "turn token opening device shell")
		writeError(w, http.StatusForbidden, "forbidden", "agents can't open interactive shell sessions")
		return
	}
	if realtime.IsViewOnly(r.Context()) {
		s.auditDenied(r, p, "view-only credential opening device shell "+threadID)
		writeReadOnly(w)
		return
	}
	if s.db == nil {
		writeError(w, http.StatusNotFound, "not_found", "thread not found")
		return
	}

	th, ok := s.loadWritableRunnableThread(w, r, threadID)
	if !ok {
		return
	}
	if isCloudTargetID(th.TargetID) || th.RunOn == "cloud" {
		writeError(w, http.StatusBadRequest, "not_device_thread", "this thread runs in the cloud")
		return
	}

	tgt, err := s.db.GetTarget(r.Context(), th.TargetID)
	if err != nil || !s.inCallerWorkspace(p, tgt.WorkspaceID) {
		writeError(w, http.StatusNotFound, "target_not_found", "thread execution target not found")
		return
	}
	if tgt.MachineID != "" || tgt.Kind == protocol.TargetKindCloud {
		writeError(w, http.StatusBadRequest, "not_device_thread", "this thread does not run on a device")
		return
	}
	if tgt.Kind != "" && tgt.Kind != protocol.TargetKindLocal {
		writeError(w, http.StatusNotImplemented, "pty_unsupported", "interactive shell is only supported on paired devices and the local machine")
		return
	}
	if !s.targetUsableBy(r.Context(), p, tgt) {
		s.auditDenied(r, p, "device target "+tgt.ID+" not usable for device shell")
		writeError(w, http.StatusForbidden, errCodePersonalDevice, personalDeviceMessage)
		return
	}

	rt, err := node.ResolveTargetNode(s.nodeHub, tgt)
	if err != nil {
		writeError(w, http.StatusServiceUnavailable, "node_unavailable", "device is offline")
		return
	}
	ptyRT, ok := rt.(node.PTYRuntime)
	if !ok || !ptyRT.SupportsPTY() {
		writeError(w, http.StatusNotImplemented, "pty_unsupported", "this device's daemon does not support interactive shell; update ton618-daemon to v0.2.6 or later")
		return
	}

	nodeID := rt.Info().ID
	userID := s.canonicalShellUserID(p)
	key := deviceShellKey{threadID: th.ID, userID: userID}
	cols, rows := clampShellSize(
		parseUintQuery(r.URL.Query().Get("cols"), 80),
		parseUintQuery(r.URL.Query().Get("rows"), 24),
	)
	reqPID := parseUintQuery(r.URL.Query().Get("pid"), 0)

	// Enforce one-session cap per (thread, user) atomically BEFORE upgrading the WebSocket.
	shellCtx, cancelStart := context.WithCancel(r.Context())
	defer cancelStart()
	reservation := &deviceShellSlot{workspaceID: th.WorkspaceID, nodeID: nodeID, cancelStart: cancelStart}
	reattachSess, evictedSess, acquired := s.shellSessions.device.acquire(key, reqPID, reservation)
	if !acquired {
		s.auditDenied(r, p, "device shell session cap reached on thread "+th.ID)
		writeError(w, http.StatusTooManyRequests, "session_limit", "Only one active shell session is allowed per thread.")
		return
	}
	if evictedSess != nil {
		evictedSess.terminate("replaced", nil, "", "")
	}

	slotOwned := true
	releaseReserved := func() {
		if !slotOwned {
			return
		}
		slotOwned = false
		if reattachSess != nil {
			s.shellSessions.device.abortReattach(reattachSess, currentDeviceShellDetachGrace())
		} else {
			s.shellSessions.device.abortStart(key, reservation)
		}
	}

	upgrader := s.cloudWSUpgrader()
	wsConn, err := upgrader.Upgrade(w, r, nil)
	if err != nil {
		releaseReserved()
		return
	}
	defer wsConn.Close()

	sc := newShellWSConn(shellCtx, wsConn, true)
	defer sc.close()

	var (
		sessMu  sync.Mutex
		curSess *deviceShellSession
		revoked atomic.Bool
	)
	onRevoked := func() {
		revoked.Store(true)
		sc.writeClose(realtime.CloseAccessRevoked, "access revoked")
		_ = wsConn.Close()
		sc.cancel()
		sessMu.Lock()
		active := curSess
		sessMu.Unlock()
		if active != nil {
			active.terminate("access_revoked", nil, "", "")
		}
	}

	writerP := writerPrincipal(r)
	recheck := func(rctx context.Context) error {
		cur, err := s.db.GetThread(rctx, th.ID)
		if err != nil {
			if errors.Is(err, db.ErrNotFound) {
				return realtime.ErrAccessRevoked
			}
			return err
		}
		if cur.TargetID != th.TargetID || isCloudTargetID(cur.TargetID) || cur.RunOn == "cloud" {
			return realtime.ErrAccessRevoked
		}
		if !s.canAccessThread(p, cur) || !s.canWriteThread(rctx, writerP, cur) {
			return realtime.ErrAccessRevoked
		}
		if !s.threadDeviceUsableBy(rctx, p, cur) {
			return realtime.ErrAccessRevoked
		}
		curTgt, err := s.db.GetTarget(rctx, cur.TargetID)
		if err != nil {
			if errors.Is(err, db.ErrNotFound) {
				return realtime.ErrAccessRevoked
			}
			return err
		}
		if !s.targetUsableBy(rctx, p, curTgt) {
			return realtime.ErrAccessRevoked
		}
		return nil
	}
	unregister := s.cloudWS.add(&cloudWSEntry{
		workspaceID: th.WorkspaceID,
		userID:      userID,
		threadID:    th.ID,
		nodeID:      nodeID,
		credential:  realtime.CredentialFromContext(r.Context()),
		recheck:     recheck,
		revoke:      onRevoked,
	})
	defer unregister()
	// Cover a change between the initial authorization and slot registration.
	if s.cfg.AuthMode == "jwt" {
		member, err := s.db.IsWorkspaceMember(sc.ctx, th.WorkspaceID, userID)
		if err != nil || !member {
			releaseReserved()
			onRevoked()
			return
		}
	}
	if recheck(sc.ctx) != nil {
		releaseReserved()
		onRevoked()
		return
	}
	startCloudWSRevalidator(sc.ctx, r, recheck, sc.cancel, onRevoked)

	_ = sc.writeJSON(shellControlMsg{Type: "status", Stage: "connecting", Message: "Connecting to shell"})

	var (
		sess       *deviceShellSession
		reattached bool
	)
	if reattachSess != nil {
		sess = reattachSess
		reattached = true
		slotOwned = false
	} else {
		idleTimeout := currentDeviceShellIdleTimeout()
		cwd := s.threadShellCwd(sc.ctx, th, tgt)
		ptySess, serr := ptyRT.StartPTY(sc.ctx, node.PTYSpec{
			Cwd:         cwd,
			Cols:        uint16(cols),
			Rows:        uint16(rows),
			IdleTimeout: idleTimeout,
		})
		if serr != nil || ptySess == nil {
			releaseReserved()
			if sc.ctx.Err() == nil {
				code := "start_failed"
				msg := "failed to start shell"
				if serr != nil {
					msg = serr.Error()
					if errors.Is(serr, node.ErrPTYSessionCap) || strings.Contains(msg, node.ErrPTYSessionCap.Error()) {
						code = "session_limit"
					}
				}
				_ = sc.writeJSON(shellControlMsg{Type: "error", Code: code, Message: msg})
				sc.writeClose(websocket.CloseNormalClosure, code)
			}
			return
		}
		if sc.ctx.Err() != nil || revoked.Load() {
			releaseReserved()
			_ = ptySess.Close()
			return
		}

		actualCwd := ptySess.Cwd()
		if actualCwd == "" {
			actualCwd = cwd
		}
		ds := &deviceShellSession{
			key:         key,
			workspaceID: th.WorkspaceID,
			nodeID:      nodeID,
			targetID:    th.TargetID,
			actorKind:   string(p.Kind),
			actorID:     userID,
			pid:         ptySess.PID(),
			cwd:         actualCwd,
			openedAt:    time.Now(),
			pty:         ptySess,
			idleTimeout: idleTimeout,
			onClosed:    s.recordDeviceShellClosed,
		}
		ds.mu.Lock()
		ds.idleTimer = time.AfterFunc(idleTimeout, func() {
			ds.terminate("idle_timeout", nil, "idle_timeout", "Shell closed after inactivity")
		})
		ds.mu.Unlock()

		if !s.shellSessions.device.install(key, reservation, ds) {
			ds.terminate("access_revoked", nil, "", "")
			return
		}
		slotOwned = false
		sess = ds

		s.auditDeviceShell(th.WorkspaceID, string(p.Kind), userID, "device_shell.opened", th.ID, map[string]any{
			"threadId": th.ID,
			"nodeId":   nodeID,
			"targetId": th.TargetID,
			"pid":      ds.pid,
			"cwd":      ds.cwd,
		})
		go ds.runPump()
	}

	sessMu.Lock()
	curSess = sess
	sessMu.Unlock()

	if revoked.Load() {
		sess.terminate("access_revoked", nil, "", "")
		return
	}

	att := &deviceShellAttachment{
		writeBinary: sc.writeBinary,
		writeJSON:   sc.writeJSON,
		writeClose:  sc.writeClose,
		cancel:      sc.cancel,
	}

	sc.markReady()

	// Send "ready" before attaching live output so the browser always receives ready -> output in order.
	if err := sc.writeJSON(shellControlMsg{
		Type:       "ready",
		PID:        sess.pid,
		Cols:       cols,
		Rows:       rows,
		Cwd:        sess.cwd,
		ReadOnly:   false,
		Reattached: reattached,
	}); err != nil {
		if reattached {
			s.shellSessions.device.abortReattach(sess, currentDeviceShellDetachGrace())
		} else {
			sess.terminate("disconnected", nil, "", "")
		}
		return
	}

	attachedOK, attachErr := sess.attach(att)
	if !attachedOK {
		_ = sc.writeJSON(shellControlMsg{Type: "exit", ExitCode: 0, Status: "exited"})
		sc.writeClose(websocket.CloseNormalClosure, "process exited")
		return
	}
	sess.touchActivity()

	terminatedExplicitly := false
	defer func() {
		if terminatedExplicitly {
			return
		}
		if revoked.Load() {
			sess.terminate("access_revoked", nil, "", "")
			return
		}
		sess.detach(att, currentDeviceShellDetachGrace())
	}()

	if attachErr != nil {
		return
	}

	coalescer := newShellInputCoalescer(
		sc.ctx,
		func(wctx context.Context, chunk []byte) error {
			sess.touchActivity()
			return sess.pty.Write(wctx, chunk)
		},
		func(err error) {
			_ = sc.writeJSON(shellControlMsg{Type: "error", Code: "write_failed", Message: err.Error()})
		},
		func() {
			_ = sc.writeJSON(shellControlMsg{
				Type:    "error",
				Code:    "input_buffer_full",
				Message: "Terminal input buffer full — paste too large",
			})
		},
	)

	for frame := range sc.clientFrames {
		switch frame.msgType {
		case websocket.BinaryMessage:
			if len(frame.payload) == 0 {
				continue
			}
			coalescer.enqueue(frame.payload)

		case websocket.TextMessage:
			var msg shellClientMsg
			if json.Unmarshal(frame.payload, &msg) != nil {
				continue
			}
			switch msg.Type {
			case "ping":
				_ = sc.writeJSON(shellControlMsg{Type: "pong"})
			case "input":
				if msg.Data != "" {
					coalescer.enqueue([]byte(msg.Data))
				}
			case "resize":
				nc, nr := clampShellSize(msg.Cols, msg.Rows)
				sess.touchActivity()
				rctx, rcancel := context.WithTimeout(sc.ctx, 5*time.Second)
				_ = sess.pty.Resize(rctx, uint16(nc), uint16(nr))
				rcancel()
			case "signal":
				sess.touchActivity()
				sctx, scancel := context.WithTimeout(sc.ctx, 5*time.Second)
				_ = sess.pty.Signal(sctx, msg.Signal)
				scancel()
			case "terminate":
				terminatedExplicitly = true
				sess.terminate("terminated", nil, "", "")
				sc.cancel()
				_ = wsConn.Close()
				goto done
			}
		}
	}

done:
	sc.cancel()
	coalescer.wait()
}
