package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"path"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/gorilla/websocket"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/realtime"
	"github.com/SnowingFox/ton618/server/internal/sandbox"
)

// Interactive Shell PTY WebSocket bridge (TON-224): browser ⇄ server ⇄ envd.
//
// Wire framing on GET /ws/cloud/sandboxes/{id}/shell:
//   - Binary frames: raw PTY bytes (server → browser output, browser → server input).
//   - Text frames: JSON control messages:
//       server → browser:
//         {"type":"status","stage":"waking"|"connecting","message":"..."}
//         {"type":"ready","pid":123,"cols":80,"rows":24,"cwd":"/workspace","readOnly":false,"reattached":false}
//         {"type":"exit","exitCode":0,"status":"..."}
//         {"type":"error","code":"...","message":"..."}
//         {"type":"pong"}
//       browser → server:
//         {"type":"input","data":"..."}          (UTF-8 convenience; ignored when readOnly)
//         {"type":"resize","cols":120,"rows":40} (ignored when readOnly)
//         {"type":"signal","signal":"SIGTERM"}   (ignored when readOnly)
//         {"type":"terminate"}                   (sends SIGTERM on tab close; ignored when readOnly)
//         {"type":"ping"}

type shellControlMsg struct {
	Type       string `json:"type"`
	Stage      string `json:"stage,omitempty"`
	Message    string `json:"message,omitempty"`
	Code       string `json:"code,omitempty"`
	PID        uint32 `json:"pid,omitempty"`
	Cols       uint32 `json:"cols,omitempty"`
	Rows       uint32 `json:"rows,omitempty"`
	Cwd        string `json:"cwd,omitempty"`
	ReadOnly   bool   `json:"readOnly,omitempty"`
	Reattached bool   `json:"reattached,omitempty"`
	ExitCode   int    `json:"exitCode,omitempty"`
	Status     string `json:"status,omitempty"`
}

type shellClientMsg struct {
	Type   string `json:"type"`
	Data   string `json:"data,omitempty"`
	Cols   uint32 `json:"cols,omitempty"`
	Rows   uint32 `json:"rows,omitempty"`
	Signal string `json:"signal,omitempty"`
}

const (
	defaultShellDetachGrace         = 30 * time.Second
	defaultShellKillEscalationGrace = 1 * time.Second
	defaultShellMaxQueuedInput      = 2 << 20
)

var (
	shellDetachGrace         = defaultShellDetachGrace
	shellKillEscalationGrace = defaultShellKillEscalationGrace
	shellMaxQueuedInput      = defaultShellMaxQueuedInput
)

type shellSessionRecord struct {
	sandboxID  string
	pid        uint32
	gen        uint64
	cwd        string
	actorID    string
	requestID  string
	openedAt   time.Time
	reconnects int
	editorSubs int
	closed     bool
	closeTimer *time.Timer
	terminate  func(context.Context)
}

type shellSessionTracker struct {
	mu      sync.Mutex
	nextGen uint64
	byBox   map[string][]*shellSessionRecord // sandboxID → active editor-started sessions (newest last)
}

func (t *shellSessionTracker) findLocked(sandboxID string, pid uint32) (*shellSessionRecord, int) {
	for i, rec := range t.byBox[sandboxID] {
		if rec.pid == pid {
			return rec, i
		}
	}
	return nil, -1
}

// open registers a brand-new editor shell session and returns its unique session generation.
func (t *shellSessionTracker) open(sandboxID string, pid uint32, cwd, actorID, requestID string, terminate func(context.Context)) uint64 {
	if sandboxID == "" || pid == 0 {
		return 0
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.byBox == nil {
		t.byBox = map[string][]*shellSessionRecord{}
	}
	if existing, _ := t.findLocked(sandboxID, pid); existing != nil && !existing.closed {
		if existing.closeTimer != nil {
			existing.closeTimer.Stop()
			existing.closeTimer = nil
		}
		if terminate != nil {
			existing.terminate = terminate
		}
		existing.editorSubs++
		existing.reconnects++
		return existing.gen
	}
	t.nextGen++
	rec := &shellSessionRecord{
		sandboxID:  sandboxID,
		pid:        pid,
		gen:        t.nextGen,
		cwd:        cwd,
		actorID:    actorID,
		requestID:  requestID,
		openedAt:   time.Now(),
		editorSubs: 1,
		terminate:  terminate,
	}
	t.byBox[sandboxID] = append(t.byBox[sandboxID], rec)
	return rec.gen
}

// reattach binds an editor reconnect to an existing tracked shell session, cancelling any pending
// detach grace timer and incrementing reconnects without logging a second shell_opened row.
func (t *shellSessionTracker) reattach(sandboxID string, pid uint32, terminate func(context.Context)) (uint64, bool) {
	if sandboxID == "" || pid == 0 {
		return 0, false
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	rec, _ := t.findLocked(sandboxID, pid)
	if rec == nil || rec.closed {
		return 0, false
	}
	if rec.closeTimer != nil {
		rec.closeTimer.Stop()
		rec.closeTimer = nil
	}
	if terminate != nil {
		rec.terminate = terminate
	}
	rec.editorSubs++
	rec.reconnects++
	return rec.gen, true
}

// finish ends a shell session once (on process exit or explicit terminate) and returns a snapshot
// for logging the single shell_closed audit row (nil if already closed or superseded by another gen).
func (t *shellSessionTracker) finish(sandboxID string, pid uint32, gen uint64) *shellSessionRecord {
	if sandboxID == "" || pid == 0 {
		return nil
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	rec, idx := t.findLocked(sandboxID, pid)
	if rec == nil || rec.closed || (gen != 0 && rec.gen != gen) {
		return nil
	}
	if rec.closeTimer != nil {
		rec.closeTimer.Stop()
		rec.closeTimer = nil
	}
	rec.closed = true
	cp := *rec
	cur := t.byBox[sandboxID]
	cur = append(cur[:idx], cur[idx+1:]...)
	if len(cur) == 0 {
		delete(t.byBox, sandboxID)
	} else {
		t.byBox[sandboxID] = cur
	}
	return &cp
}

// detach decrements active editor connections for a running PTY after a transient WebSocket drop.
// If no editor reconnects to that exact (sandboxID, pid, gen) before grace expires, it terminates
// the abandoned PTY process and invokes onExpire once with the closed session snapshot.
func (t *shellSessionTracker) detach(sandboxID string, pid uint32, gen uint64, grace time.Duration, onExpire func(*shellSessionRecord)) {
	if sandboxID == "" || pid == 0 {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	rec, _ := t.findLocked(sandboxID, pid)
	if rec == nil || rec.closed || (gen != 0 && rec.gen != gen) {
		return
	}
	if rec.editorSubs > 0 {
		rec.editorSubs--
	}
	if rec.editorSubs > 0 {
		return
	}
	if rec.closeTimer != nil {
		rec.closeTimer.Stop()
	}
	if grace <= 0 {
		grace = defaultShellDetachGrace
	}
	targetGen := rec.gen
	rec.closeTimer = time.AfterFunc(grace, func() {
		t.mu.Lock()
		curRec, idx := t.findLocked(sandboxID, pid)
		if curRec == nil || curRec.gen != targetGen || curRec.closed || curRec.editorSubs > 0 {
			t.mu.Unlock()
			return
		}
		curRec.closed = true
		curRec.closeTimer = nil
		cp := *curRec
		cur := t.byBox[sandboxID]
		cur = append(cur[:idx], cur[idx+1:]...)
		if len(cur) == 0 {
			delete(t.byBox, sandboxID)
		} else {
			t.byBox[sandboxID] = cur
		}
		t.mu.Unlock()
		if cp.terminate != nil {
			termCtx, termCancel := context.WithTimeout(context.Background(), 15*time.Second)
			cp.terminate(termCtx)
			termCancel()
		}
		if onExpire != nil {
			onExpire(&cp)
		}
	})
}

// terminatePTYProcess terminates a PTY process with SIGTERM and escalates to SIGKILL if it
// ignores SIGTERM (e.g. interactive bash) or if SIGTERM fails to stop it within the grace window.
// When exited/watchDone are provided (live stream), it observes fast SIGTERM exit without extra
// RPCs; if the live watcher already stopped (e.g. browser closed right after sending "terminate")
// or on detached grace expiry, it probes via ConnectPTY before escalating to SIGKILL.
func terminatePTYProcess(ctx context.Context, cloud *sandbox.Service, row db.CloudSandboxRow, sess sandbox.PTYSession, pid uint32, exited <-chan struct{}, watchDone <-chan struct{}) {
	escGrace := shellKillEscalationGrace
	if escGrace <= 0 {
		escGrace = defaultShellKillEscalationGrace
	}
	sendSig := func(target sandbox.PTYSession, sig string) error {
		if target == nil {
			return errors.New("nil pty session")
		}
		sctx, scancel := context.WithTimeout(ctx, 5*time.Second)
		defer scancel()
		return target.Signal(sctx, sig)
	}

	probeAndEscalate := func(alreadySentTerm bool) {
		if cloud != nil && pid != 0 {
			cctx, ccancel := context.WithTimeout(ctx, 5*time.Second)
			reconn, rerr := cloud.ConnectPTY(cctx, row, pid, "")
			ccancel()
			if errors.Is(rerr, sandbox.ErrNotFound) {
				return
			}
			if rerr == nil && reconn != nil {
				defer reconn.Close()
				reExited := make(chan struct{})
				go func() {
					defer close(reExited)
					for ev := range reconn.Events() {
						if ev.Exited {
							return
						}
					}
				}()
				var err error
				if !alreadySentTerm {
					err = sendSig(reconn, "SIGTERM")
					if errors.Is(err, sandbox.ErrNotFound) {
						return
					}
				}
				if err == nil {
					timer := time.NewTimer(escGrace)
					select {
					case <-reExited:
						timer.Stop()
						return
					case <-timer.C:
					case <-ctx.Done():
						timer.Stop()
						return
					}
				}
				_ = sendSig(reconn, "SIGKILL")
				return
			}
		}

		// Fallback if ConnectPTY is unavailable: signal directly via the session handle.
		if sess == nil {
			return
		}
		var err error
		if !alreadySentTerm {
			err = sendSig(sess, "SIGTERM")
			if errors.Is(err, sandbox.ErrNotFound) {
				return
			}
		}
		if err == nil {
			timer := time.NewTimer(escGrace)
			select {
			case <-timer.C:
			case <-ctx.Done():
				timer.Stop()
				return
			}
		}
		_ = sendSig(sess, "SIGKILL")
	}

	if exited != nil {
		err := sendSig(sess, "SIGTERM")
		if errors.Is(err, sandbox.ErrNotFound) {
			return
		}
		if err == nil {
			timer := time.NewTimer(escGrace)
			select {
			case <-exited:
				timer.Stop()
				return
			case <-watchDone:
				timer.Stop()
				// Live pump exited because browser closed right after "terminate"; check if process died.
				select {
				case <-exited:
					return
				default:
				}
				probeAndEscalate(true)
				return
			case <-timer.C:
			case <-ctx.Done():
				timer.Stop()
				return
			}
		}
		kerr := sendSig(sess, "SIGKILL")
		if kerr != nil && !errors.Is(kerr, sandbox.ErrNotFound) && cloud != nil && pid != 0 {
			cctx, ccancel := context.WithTimeout(ctx, 5*time.Second)
			reconn, rerr := cloud.ConnectPTY(cctx, row, pid, "")
			ccancel()
			if rerr == nil && reconn != nil {
				_ = sendSig(reconn, "SIGKILL")
				_ = reconn.Close()
			}
		}
		return
	}

	probeAndEscalate(false)
}

// flushSandbox closes and returns all remaining tracked sessions for sandboxID (e.g. on kill/pause).
func (t *shellSessionTracker) flushSandbox(sandboxID string) []*shellSessionRecord {
	if sandboxID == "" {
		return nil
	}
	t.mu.Lock()
	list := t.byBox[sandboxID]
	delete(t.byBox, sandboxID)
	var out []*shellSessionRecord
	for _, rec := range list {
		if rec.closed {
			continue
		}
		if rec.closeTimer != nil {
			rec.closeTimer.Stop()
			rec.closeTimer = nil
		}
		rec.closed = true
		cp := *rec
		out = append(out, &cp)
	}
	t.mu.Unlock()
	return out
}

func (t *shellSessionTracker) latest(sandboxID string) uint32 {
	t.mu.Lock()
	defer t.mu.Unlock()
	cur := t.byBox[sandboxID]
	if len(cur) == 0 {
		return 0
	}
	return cur[len(cur)-1].pid
}

func (t *shellSessionTracker) contains(sandboxID string, pid uint32) bool {
	if sandboxID == "" || pid == 0 {
		return false
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	rec, _ := t.findLocked(sandboxID, pid)
	return rec != nil && !rec.closed
}

// sanitizeShellCwd cleans a requested cwd (default "/workspace", must be absolute and clean).
func sanitizeShellCwd(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "/workspace"
	}
	if strings.ContainsAny(raw, "\x00\r\n") || !strings.HasPrefix(raw, "/") {
		return "/workspace"
	}
	return path.Clean(raw)
}

func parseUintQuery(raw string, def uint32) uint32 {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return def
	}
	n, err := strconv.ParseUint(raw, 10, 32)
	if err != nil {
		return def
	}
	return uint32(n)
}

func clampShellSize(cols, rows uint32) (uint32, uint32) {
	if cols < 1 {
		cols = 80
	} else if cols > 500 {
		cols = 500
	}
	if rows < 1 {
		rows = 24
	} else if rows > 200 {
		rows = 200
	}
	return cols, rows
}

func (s *Server) recordShellClosed(rec *shellSessionRecord, ec *int, reason string) {
	if rec == nil || s.db == nil {
		return
	}
	auditCtx, auditCancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer auditCancel()
	data := map[string]any{
		"pid":         rec.pid,
		"duration_ms": time.Since(rec.openedAt).Milliseconds(),
		"reason":      reason,
	}
	if ec != nil {
		data["exit_code"] = *ec
	}
	if rec.reconnects > 0 {
		data["reconnects"] = rec.reconnects
	}
	_ = s.db.AppendCloudSandboxEvent(auditCtx, db.CloudEventRow{
		SandboxID: rec.sandboxID,
		Type:      protocol.CloudEventShellClosed,
		ActorKind: protocol.CloudActorUser,
		ActorID:   rec.actorID,
		RequestID: rec.requestID,
		Data:      data,
	})
}

func (s *Server) flushSandboxShellSessions(sandboxID, reason string) {
	for _, rec := range s.shellSessions.flushSandbox(sandboxID) {
		s.recordShellClosed(rec, nil, reason)
	}
}

// GET /ws/cloud/sandboxes/{id}/shell
func (s *Server) handleCloudSandboxShellWS(w http.ResponseWriter, r *http.Request) {
	sandboxID := strings.TrimSpace(chi.URLParam(r, "id"))
	row, caller, canEdit, ok := s.authorizeCloudSandboxWS(w, r, sandboxID)
	if !ok {
		return
	}
	if !s.cloud.CanPTY(row.ServiceID) {
		writeError(w, http.StatusNotImplemented, "pty_unsupported", "this cloud provider does not support interactive shell")
		return
	}
	if row.State.Terminal() {
		writeError(w, http.StatusConflict, "sandbox_ended", "this machine has ended")
		return
	}
	if (row.State == protocol.CloudSandboxPaused || row.State == protocol.CloudSandboxPausing) && !canEdit {
		writeError(w, http.StatusForbidden, "read_only", "machine is sleeping; only thread editors can wake it")
		return
	}

	cols, rows := clampShellSize(
		parseUintQuery(r.URL.Query().Get("cols"), 80),
		parseUintQuery(r.URL.Query().Get("rows"), 24),
	)
	cwd := sanitizeShellCwd(r.URL.Query().Get("cwd"))
	reqPID := parseUintQuery(r.URL.Query().Get("pid"), 0)
	reqTag := strings.TrimSpace(r.URL.Query().Get("tag"))

	upgrader := s.cloudWSUpgrader()
	wsConn, err := upgrader.Upgrade(w, r, nil)
	if err != nil {
		return
	}
	defer wsConn.Close()

	var writeMu sync.Mutex
	writeJSONMsg := func(msg shellControlMsg) error {
		writeMu.Lock()
		defer writeMu.Unlock()
		_ = wsConn.SetWriteDeadline(time.Now().Add(cloudWSWriteDeadline))
		return wsConn.WriteJSON(msg)
	}
	writeBinary := func(b []byte) error {
		writeMu.Lock()
		defer writeMu.Unlock()
		_ = wsConn.SetWriteDeadline(time.Now().Add(cloudWSWriteDeadline))
		return wsConn.WriteMessage(websocket.BinaryMessage, b)
	}
	writeClose := func(code int, text string) {
		writeMu.Lock()
		defer writeMu.Unlock()
		_ = wsConn.SetWriteDeadline(time.Now().Add(2 * time.Second))
		_ = wsConn.WriteMessage(websocket.CloseMessage, websocket.FormatCloseMessage(code, text))
	}

	ctx, cancel := context.WithCancel(r.Context())

	// Configure WS read limits & pong liveness immediately so browser disconnects or half-open
	// sockets during wake/startup cancel ctx right away instead of hanging provider calls or revalidators.
	wsConn.SetReadLimit(cloudWSReadLimit)
	_ = wsConn.SetReadDeadline(time.Now().Add(cloudWSReadDeadline))
	wsConn.SetPongHandler(func(string) error {
		_ = wsConn.SetReadDeadline(time.Now().Add(cloudWSReadDeadline))
		return nil
	})

	type shellWSFrame struct {
		msgType int
		payload []byte
	}
	clientFrames := make(chan shellWSFrame, 32)
	var readyForFrames atomic.Bool
	pingDone := make(chan struct{})
	readDone := make(chan struct{})
	defer func() {
		cancel()
		_ = wsConn.Close()
		<-pingDone
		<-readDone
	}()

	// Periodic WebSocket ping to detect half-open browser connections from the moment WS upgrades.
	go func() {
		defer close(pingDone)
		t := time.NewTicker(cloudWSPingPeriod)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				writeMu.Lock()
				_ = wsConn.SetWriteDeadline(time.Now().Add(cloudWSWriteDeadline))
				err := wsConn.WriteMessage(websocket.PingMessage, nil)
				writeMu.Unlock()
				if err != nil {
					cancel()
					return
				}
			}
		}
	}()

	// Read browser frames immediately so tab closes during wake/PTY startup cancel ctx immediately.
	go func() {
		defer close(readDone)
		defer close(clientFrames)
		for {
			msgType, payload, rerr := wsConn.ReadMessage()
			if rerr != nil {
				cancel()
				return
			}
			_ = wsConn.SetReadDeadline(time.Now().Add(cloudWSReadDeadline))
			if msgType == websocket.TextMessage {
				var peek struct {
					Type string `json:"type"`
				}
				if json.Unmarshal(payload, &peek) == nil {
					if peek.Type == "ping" {
						_ = writeJSONMsg(shellControlMsg{Type: "pong"})
						continue
					}
					if !readyForFrames.Load() {
						if peek.Type == "terminate" && canEdit {
							cancel()
							return
						}
						continue
					}
				}
			}
			if !readyForFrames.Load() {
				continue
			}
			select {
			case clientFrames <- shellWSFrame{msgType: msgType, payload: payload}:
			case <-ctx.Done():
				return
			}
		}
	}()

	onRevoked := func() {
		writeClose(realtime.CloseAccessRevoked, "access revoked")
		_ = wsConn.Close()
		cancel()
	}
	threadRecheck := s.cloudWSThreadRevalidator(r, row, caller, canEdit)
	unregister := s.registerCloudWS(r, caller, row.ThreadID, threadRecheck, onRevoked)
	defer unregister()
	startCloudWSRevalidator(ctx, r, threadRecheck, cancel, onRevoked)

	// Wake sleeping sandbox for editors if needed.
	if row.State == protocol.CloudSandboxPaused || row.State == protocol.CloudSandboxPausing {
		_ = writeJSONMsg(shellControlMsg{Type: "status", Stage: "waking", Message: "Waking machine"})
		woke, werr := s.cloud.ResumeForInteractive(ctx, row.ID, sandbox.Actor{Kind: protocol.CloudActorUser, ID: caller.userID})
		if werr != nil {
			if ctx.Err() == nil {
				_ = writeJSONMsg(shellControlMsg{Type: "error", Code: "wake_failed", Message: werr.Error()})
				writeClose(websocket.CloseNormalClosure, "wake failed")
			}
			return
		}
		row = woke
	} else if row.State != protocol.CloudSandboxRunning {
		_ = writeJSONMsg(shellControlMsg{Type: "error", Code: "sandbox_not_ready", Message: "sandbox is " + string(row.State)})
		writeClose(websocket.CloseNormalClosure, "not ready")
		return
	}

	_ = writeJSONMsg(shellControlMsg{Type: "status", Stage: "connecting", Message: "Connecting to shell"})

	var (
		ptySess    sandbox.PTYSession
		reattached bool
		perr       error
	)

	if !canEdit {
		// Viewers never spawn new processes and can only attach read-only to an editor-started
		// shell PID tracked in s.shellSessions (never arbitrary sandbox PIDs/tags like daemons).
		if reqTag != "" {
			_ = writeJSONMsg(shellControlMsg{
				Type:    "error",
				Code:    "read_only",
				Message: "Read-only access can only view an active shell session.",
			})
			writeClose(websocket.CloseNormalClosure, "read only")
			return
		}
		attachPID := reqPID
		if attachPID == 0 {
			attachPID = s.shellSessions.latest(row.ID)
		} else if !s.shellSessions.contains(row.ID, attachPID) {
			_ = writeJSONMsg(shellControlMsg{
				Type:    "error",
				Code:    "read_only",
				Message: "No active shell with that ID. Ask a thread editor to open a shell.",
			})
			writeClose(websocket.CloseNormalClosure, "read only")
			return
		}
		if attachPID == 0 {
			_ = writeJSONMsg(shellControlMsg{
				Type:    "error",
				Code:    "read_only",
				Message: "Read-only access. Ask a thread editor to open a shell first.",
			})
			writeClose(websocket.CloseNormalClosure, "read only")
			return
		}
		ptySess, perr = s.cloud.ConnectPTY(ctx, row, attachPID, "")
		if perr != nil || ptySess == nil {
			if ctx.Err() == nil {
				_ = writeJSONMsg(shellControlMsg{
					Type:    "error",
					Code:    "read_only",
					Message: "No active shell to view. Ask a thread editor to open one.",
				})
				writeClose(websocket.CloseNormalClosure, "no active shell")
			}
			return
		}
		reattached = true
	} else {
		// Editors: try reattaching when a PID or tag is requested; on ErrNotFound (e.g. PID
		// already exited) fall through cleanly and start a fresh shell at cwd.
		if reqPID != 0 || reqTag != "" {
			sess, cerr := s.cloud.ConnectPTY(ctx, row, reqPID, reqTag)
			if cerr == nil && sess != nil {
				ptySess = sess
				reattached = true
			} else if cerr != nil && !errors.Is(cerr, sandbox.ErrNotFound) {
				if ctx.Err() == nil {
					_ = writeJSONMsg(shellControlMsg{Type: "error", Code: "connect_failed", Message: cerr.Error()})
					writeClose(websocket.CloseNormalClosure, "connect failed")
				}
				return
			}
		}
		if !reattached {
			sess, serr := s.cloud.StartPTY(ctx, row, sandbox.PTYSpec{
				Cmd:  []string{"/bin/bash", "-l"},
				Cwd:  cwd,
				User: "user",
				Cols: cols,
				Rows: rows,
				Tag:  reqTag,
			})
			if serr != nil || sess == nil {
				if ctx.Err() == nil {
					msg := "failed to start shell"
					if serr != nil {
						msg = serr.Error()
					}
					_ = writeJSONMsg(shellControlMsg{Type: "error", Code: "start_failed", Message: msg})
					writeClose(websocket.CloseNormalClosure, "start failed")
				}
				return
			}
			ptySess = sess
		}
	}
	defer ptySess.Close()

	pid := ptySess.PID()

	// If the browser closed while a brand-new PTY was still starting, kill that unattached process
	// immediately instead of leaving an orphan shell running in the sandbox.
	if ctx.Err() != nil {
		if canEdit && !reattached && pid != 0 {
			tctx, tcancel := context.WithTimeout(context.Background(), 10*time.Second)
			terminatePTYProcess(tctx, s.cloud, row, ptySess, pid, nil, nil)
			tcancel()
		}
		return
	}

	terminateFn := func(tctx context.Context) {
		terminatePTYProcess(tctx, s.cloud, row, ptySess, pid, nil, nil)
	}

	// Audit one lifecycle row per shell session: open once on start, close once on exit/terminate/detach expiry.
	// Reconnects increment the session's reconnect counter without emitting duplicate timeline rows (UI-REVIEW A2).
	var sessionGen uint64
	if canEdit && pid != 0 {
		if reattached {
			if gen, ok := s.shellSessions.reattach(row.ID, pid, terminateFn); ok {
				sessionGen = gen
			} else {
				reqID := sandbox.NewRequestID()
				sessionGen = s.shellSessions.open(row.ID, pid, cwd, caller.userID, reqID, terminateFn)
				_ = s.db.AppendCloudSandboxEvent(ctx, db.CloudEventRow{
					SandboxID: row.ID,
					Type:      protocol.CloudEventShellOpened,
					ActorKind: protocol.CloudActorUser,
					ActorID:   caller.userID,
					RequestID: reqID,
					Data: map[string]any{
						"pid": pid,
						"cwd": cwd,
					},
				})
			}
		} else {
			reqID := sandbox.NewRequestID()
			sessionGen = s.shellSessions.open(row.ID, pid, cwd, caller.userID, reqID, terminateFn)
			_ = s.db.AppendCloudSandboxEvent(ctx, db.CloudEventRow{
				SandboxID: row.ID,
				Type:      protocol.CloudEventShellOpened,
				ActorKind: protocol.CloudActorUser,
				ActorID:   caller.userID,
				RequestID: reqID,
				Data: map[string]any{
					"pid": pid,
					"cwd": cwd,
				},
			})
		}
	}

	var (
		exitCodeMu  sync.Mutex
		exitCode    *int
		closeReason = "disconnected"
		terminated  bool
	)
	defer func() {
		if !canEdit || pid == 0 {
			return
		}
		exitCodeMu.Lock()
		termFlag := terminated
		ec := exitCode
		reason := closeReason
		exitCodeMu.Unlock()
		if termFlag || ec != nil {
			if rec := s.shellSessions.finish(row.ID, pid, sessionGen); rec != nil {
				s.recordShellClosed(rec, ec, reason)
			}
			return
		}
		// Transient WS disconnect (docked/fullscreen switch, reload, network blip): wait for
		// grace window so an immediate reconnect doesn't split the session into multiple rows,
		// and terminate the abandoned PTY if nobody reattaches before grace expires.
		s.shellSessions.detach(row.ID, pid, sessionGen, shellDetachGrace, func(rec *shellSessionRecord) {
			s.recordShellClosed(rec, nil, "disconnected")
		})
	}()

	// Keep sandbox alive while an editor shell is open.
	if canEdit {
		_ = s.cloud.TouchInteractive(ctx, row.ID)
		s.startCloudWSKeepalive(ctx, row.ID)
	}

	// Accept interactive client frames before sending "ready" so no post-ready input is missed.
	readyForFrames.Store(true)

	if err := writeJSONMsg(shellControlMsg{
		Type:       "ready",
		PID:        pid,
		Cols:       cols,
		Rows:       rows,
		Cwd:        cwd,
		ReadOnly:   !canEdit,
		Reattached: reattached,
	}); err != nil {
		return
	}

	// Pump envd PTY output → browser.
	ptyExited := make(chan struct{})
	var ptyExitOnce sync.Once
	markPTYExited := func() { ptyExitOnce.Do(func() { close(ptyExited) }) }
	ptyDone := make(chan struct{})
	go func() {
		defer close(ptyDone)
		for {
			select {
			case <-ctx.Done():
				return
			case ev, open := <-ptySess.Events():
				if !open {
					markPTYExited()
					if serr := ptySess.Err(); serr != nil && ctx.Err() == nil {
						_ = writeJSONMsg(shellControlMsg{Type: "error", Code: "stream_error", Message: serr.Error()})
					}
					writeClose(websocket.CloseNormalClosure, "pty stream ended")
					cancel()
					_ = wsConn.Close()
					return
				}
				if len(ev.Data) > 0 {
					if err := writeBinary(ev.Data); err != nil {
						cancel()
						return
					}
				}
				if ev.Exited {
					markPTYExited()
					c := ev.ExitCode
					exitCodeMu.Lock()
					exitCode = &c
					if !terminated {
						closeReason = "exited"
					}
					exitCodeMu.Unlock()
					_ = writeJSONMsg(shellControlMsg{
						Type:     "exit",
						ExitCode: ev.ExitCode,
						Status:   ev.Status,
						Message:  ev.Error,
					})
					writeClose(websocket.CloseNormalClosure, "process exited")
					cancel()
					_ = wsConn.Close()
					return
				}
			}
		}
	}()

	// Input coalescer: the first keystroke dispatches immediately (0ms added latency); any
	// bytes arriving while a SendInput HTTP round-trip is in flight coalesce into the next
	// single SendInput call in strict FIFO order without blocking WS reads.
	maxQueuedInput := shellMaxQueuedInput
	if maxQueuedInput <= 0 {
		maxQueuedInput = defaultShellMaxQueuedInput
	}
	var (
		inMu             sync.Mutex
		inBuf            []byte
		overflowNotified bool
		inWake           = make(chan struct{}, 1)
	)
	enqueueInput := func(b []byte) {
		if len(b) == 0 {
			return
		}
		inMu.Lock()
		if len(inBuf)+len(b) > maxQueuedInput {
			notify := !overflowNotified
			overflowNotified = true
			inMu.Unlock()
			if notify && ctx.Err() == nil {
				_ = writeJSONMsg(shellControlMsg{
					Type:    "error",
					Code:    "input_buffer_full",
					Message: "Terminal input buffer full — paste too large",
				})
			}
			return
		}
		inBuf = append(inBuf, b...)
		inMu.Unlock()
		select {
		case inWake <- struct{}{}:
		default:
		}
	}
	inDone := make(chan struct{})
	go func() {
		defer close(inDone)
		for {
			select {
			case <-ctx.Done():
				return
			case <-inWake:
				for {
					inMu.Lock()
					if len(inBuf) == 0 {
						inMu.Unlock()
						break
					}
					chunk := inBuf
					inBuf = nil
					overflowNotified = false
					inMu.Unlock()
					wctx, wcancel := context.WithTimeout(ctx, 10*time.Second)
					err := ptySess.Write(wctx, chunk)
					wcancel()
					if err != nil && ctx.Err() == nil {
						_ = writeJSONMsg(shellControlMsg{Type: "error", Code: "write_failed", Message: err.Error()})
					}
				}
			}
		}
	}()

	// Pump browser input / control → envd PTY.
	for frame := range clientFrames {
		switch frame.msgType {
		case websocket.BinaryMessage:
			if !canEdit || len(frame.payload) == 0 {
				continue
			}
			enqueueInput(frame.payload)

		case websocket.TextMessage:
			var msg shellClientMsg
			if json.Unmarshal(frame.payload, &msg) != nil {
				continue
			}
			switch msg.Type {
			case "ping":
				_ = writeJSONMsg(shellControlMsg{Type: "pong"})
			case "input":
				if !canEdit || msg.Data == "" {
					continue
				}
				enqueueInput([]byte(msg.Data))
			case "resize":
				if !canEdit {
					continue
				}
				nc, nr := clampShellSize(msg.Cols, msg.Rows)
				rctx, rcancel := context.WithTimeout(ctx, 5*time.Second)
				_ = ptySess.Resize(rctx, nc, nr)
				rcancel()
			case "signal":
				if !canEdit {
					continue
				}
				sctx, scancel := context.WithTimeout(ctx, 5*time.Second)
				_ = ptySess.Signal(sctx, msg.Signal)
				scancel()
			case "terminate":
				if !canEdit {
					continue
				}
				exitCodeMu.Lock()
				terminated = true
				closeReason = "terminated"
				exitCodeMu.Unlock()
				tctx, tcancel := context.WithTimeout(context.Background(), 15*time.Second)
				terminatePTYProcess(tctx, s.cloud, row, ptySess, pid, ptyExited, ptyDone)
				tcancel()
				cancel()
				_ = wsConn.Close()
				goto done
			}
		}
	}

done:
	cancel()
	<-ptyDone
	<-inDone
}
