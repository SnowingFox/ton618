package api

import (
	"context"
	"errors"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gorilla/websocket"

	"github.com/SnowingFox/ton618/server/internal/node"
	"github.com/SnowingFox/ton618/server/internal/realtime"
)

const (
	defaultDeviceShellIdleTimeout = node.DefaultPTYIdleTimeout
	maxDeviceShellDetachedBuf     = 16 << 10 // 16 KiB buffered across brief panel toggles
)

// deviceShellIdleTimeoutNS / deviceShellDetachGraceNS are overrideable in tests (race-free).
var (
	deviceShellIdleTimeoutNS atomic.Int64
	deviceShellDetachGraceNS atomic.Int64
)

func init() {
	deviceShellIdleTimeoutNS.Store(int64(defaultDeviceShellIdleTimeout))
	deviceShellDetachGraceNS.Store(int64(defaultShellDetachGrace))
}

func currentDeviceShellIdleTimeout() time.Duration {
	if d := time.Duration(deviceShellIdleTimeoutNS.Load()); d > 0 {
		return d
	}
	return defaultDeviceShellIdleTimeout
}

func setDeviceShellIdleTimeout(d time.Duration) time.Duration {
	return time.Duration(deviceShellIdleTimeoutNS.Swap(int64(d)))
}

func currentDeviceShellDetachGrace() time.Duration {
	if d := time.Duration(deviceShellDetachGraceNS.Load()); d > 0 {
		return d
	}
	return defaultShellDetachGrace
}

func setDeviceShellDetachGrace(d time.Duration) time.Duration {
	return time.Duration(deviceShellDetachGraceNS.Swap(int64(d)))
}

type deviceShellKey struct {
	threadID string
	userID   string
}

type deviceShellAttachment struct {
	writeBinary func([]byte) error
	writeJSON   func(shellControlMsg) error
	writeClose  func(code int, text string)
	cancel      context.CancelFunc
}

type deviceShellSession struct {
	key         deviceShellKey
	workspaceID string
	nodeID      string
	targetID    string
	actorKind   string
	actorID     string
	pid         uint32
	cwd         string
	gen         uint64
	openedAt    time.Time
	pty         node.PTYSession
	onClosed    func(rec deviceShellCloseRecord)
	manager     *deviceShellManager

	sendMu      sync.Mutex // lock order: sendMu -> mu; preserves strict FIFO (ready -> backlog -> live -> exit)
	mu          sync.Mutex
	attached    *deviceShellAttachment
	reattaching bool
	detachedBuf []byte
	detachTimer *time.Timer
	idleTimer   *time.Timer
	idleTimeout time.Duration
	reconnects  int
	closed      bool
}

type deviceShellCloseRecord struct {
	workspaceID string
	threadID    string
	nodeID      string
	targetID    string
	actorKind   string
	actorID     string
	pid         uint32
	openedAt    time.Time
	reconnects  int
	exitCode    *int
	reason      string
}

func (ds *deviceShellSession) touchActivity() {
	ds.mu.Lock()
	if !ds.closed && ds.idleTimer != nil && ds.idleTimeout > 0 {
		ds.idleTimer.Reset(ds.idleTimeout)
	}
	ds.mu.Unlock()
}

func (ds *deviceShellSession) attach(att *deviceShellAttachment) (bool, error) {
	ds.sendMu.Lock()
	defer ds.sendMu.Unlock()
	ds.mu.Lock()
	if ds.closed {
		ds.mu.Unlock()
		return false, nil
	}
	if ds.detachTimer != nil {
		ds.detachTimer.Stop()
		ds.detachTimer = nil
	}
	ds.reattaching = false
	ds.attached = att
	var backlog []byte
	if len(ds.detachedBuf) > 0 {
		backlog = ds.detachedBuf
		ds.detachedBuf = nil
	}
	ds.mu.Unlock()
	if len(backlog) > 0 {
		if err := att.writeBinary(backlog); err != nil {
			return true, err
		}
	}
	return true, nil
}

func (ds *deviceShellSession) detach(att *deviceShellAttachment, grace time.Duration) {
	ds.mu.Lock()
	if ds.closed || ds.attached != att {
		ds.mu.Unlock()
		return
	}
	ds.attached = nil
	if ds.detachTimer != nil {
		ds.detachTimer.Stop()
	}
	if grace <= 0 {
		grace = defaultShellDetachGrace
	}
	ds.detachTimer = time.AfterFunc(grace, func() {
		ds.mu.Lock()
		stillDetached := !ds.closed && ds.attached == nil && !ds.reattaching
		ds.mu.Unlock()
		if stillDetached {
			ds.terminate("disconnected", nil, "", "")
		}
	})
	ds.mu.Unlock()
}

func (ds *deviceShellSession) terminate(reason string, ec *int, errCode, errMsg string) {
	ds.mu.Lock()
	if ds.closed {
		ds.mu.Unlock()
		return
	}
	ds.closed = true
	if ds.detachTimer != nil {
		ds.detachTimer.Stop()
		ds.detachTimer = nil
	}
	if ds.idleTimer != nil {
		ds.idleTimer.Stop()
		ds.idleTimer = nil
	}
	att := ds.attached
	ds.attached = nil
	ds.reattaching = false
	ds.detachedBuf = nil
	rec := deviceShellCloseRecord{
		workspaceID: ds.workspaceID,
		threadID:    ds.key.threadID,
		nodeID:      ds.nodeID,
		targetID:    ds.targetID,
		actorKind:   ds.actorKind,
		actorID:     ds.actorID,
		pid:         ds.pid,
		openedAt:    ds.openedAt,
		reconnects:  ds.reconnects,
		exitCode:    ec,
		reason:      reason,
	}
	ds.mu.Unlock()

	if ds.manager != nil {
		ds.manager.remove(ds.key, ds.gen)
	}
	if att != nil {
		if errCode != "" {
			_ = att.writeJSON(shellControlMsg{Type: "error", Code: errCode, Message: errMsg})
			att.writeClose(websocket.CloseNormalClosure, reason)
		}
		att.cancel()
	}
	if ds.pty != nil {
		_ = ds.pty.Close()
	}
	if ds.onClosed != nil {
		ds.onClosed(rec)
	}
}

func (ds *deviceShellSession) runPump() {
	for ev := range ds.pty.Events() {
		if len(ev.Data) > 0 {
			ds.sendMu.Lock()
			ds.mu.Lock()
			att := ds.attached
			if att == nil && !ds.closed {
				if len(ds.detachedBuf)+len(ev.Data) <= maxDeviceShellDetachedBuf {
					ds.detachedBuf = append(ds.detachedBuf, ev.Data...)
				} else if len(ev.Data) >= maxDeviceShellDetachedBuf {
					ds.detachedBuf = append([]byte(nil), ev.Data[len(ev.Data)-maxDeviceShellDetachedBuf:]...)
				} else {
					keep := maxDeviceShellDetachedBuf - len(ev.Data)
					ds.detachedBuf = append(append([]byte(nil), ds.detachedBuf[len(ds.detachedBuf)-keep:]...), ev.Data...)
				}
			}
			ds.mu.Unlock()
			var failedAtt *deviceShellAttachment
			if att != nil {
				if err := att.writeBinary(ev.Data); err != nil {
					failedAtt = att
				}
			}
			ds.sendMu.Unlock()
			if failedAtt != nil {
				// Detach immediately and cancel (closing the stalled WS via AfterFunc) so a
				// slow reader can never hold the attached slot or handler goroutine open.
				ds.detach(failedAtt, currentDeviceShellDetachGrace())
				failedAtt.cancel()
			}
		}
		if ev.Exited {
			if ev.Status == "idle_timeout" {
				ds.terminate("idle_timeout", nil, "idle_timeout", "Shell closed after inactivity")
				return
			}
			code := ev.ExitCode
			ds.sendMu.Lock()
			ds.mu.Lock()
			att := ds.attached
			alreadyClosed := ds.closed
			ds.mu.Unlock()
			if !alreadyClosed && att != nil {
				_ = att.writeJSON(shellControlMsg{
					Type:     "exit",
					ExitCode: ev.ExitCode,
					Status:   ev.Status,
					Message:  ev.Error,
				})
				att.writeClose(websocket.CloseNormalClosure, "process exited")
			}
			ds.sendMu.Unlock()
			ds.terminate("exited", &code, "", "")
			return
		}
	}

	// Channel closed without an explicit Exited event (e.g. daemon disconnected).
	msg := "Device disconnected"
	code := "node_disconnected"
	reason := "node_disconnected"
	if serr := ds.pty.Err(); serr != nil {
		if errors.Is(serr, node.ErrPTYIdleTimeout) {
			code = "idle_timeout"
			reason = "idle_timeout"
			msg = "Shell closed after inactivity"
		} else {
			msg = serr.Error()
		}
	}
	ds.terminate(reason, nil, code, msg)
}

// A reservation exists before the WebSocket upgrade and becomes a session
// in place. Revocation can therefore cancel a start or terminate its PTY,
// including when there is no longer a socket registered for the session.
type deviceShellSlot struct {
	workspaceID string
	nodeID      string
	cancelStart context.CancelFunc
	session     *deviceShellSession
}

// deviceShellManager enforces the one-session cap per (thread, user) atomically across concurrent
// WebSocket upgrades and coordinates detach/reattach and cleanup.
type deviceShellManager struct {
	mu      sync.Mutex
	nextGen uint64
	byKey   map[deviceShellKey]*deviceShellSlot
}

func (m *deviceShellManager) acquire(key deviceShellKey, reqPID uint32, reservation *deviceShellSlot) (reattach *deviceShellSession, evicted *deviceShellSession, ok bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.byKey == nil {
		m.byKey = make(map[deviceShellKey]*deviceShellSlot)
	}
	slot, exists := m.byKey[key]
	if !exists {
		m.byKey[key] = reservation
		return nil, nil, true
	}
	sess := slot.session
	if sess == nil {
		return nil, nil, false
	}
	sess.mu.Lock()
	busy := sess.closed || sess.attached != nil || sess.reattaching
	if !busy && reqPID != 0 && sess.pid == reqPID && slot.nodeID == reservation.nodeID && slot.workspaceID == reservation.workspaceID {
		if sess.detachTimer != nil {
			sess.detachTimer.Stop()
			sess.detachTimer = nil
		}
		sess.reattaching = true
		sess.reconnects++
		sess.mu.Unlock()
		return sess, nil, true
	}
	sess.mu.Unlock()
	if busy {
		return nil, nil, false
	}
	// Detached session with different or absent reqPID (e.g. browser reload): evict orphaned
	// detached session cleanly and reserve the slot for a fresh shell.
	m.byKey[key] = reservation
	return nil, sess, true
}

func (m *deviceShellManager) abortStart(key deviceShellKey, reservation *deviceShellSlot) {
	m.mu.Lock()
	if m.byKey[key] == reservation {
		delete(m.byKey, key)
	}
	m.mu.Unlock()
}

func (m *deviceShellManager) abortReattach(sess *deviceShellSession, grace time.Duration) {
	if sess == nil {
		return
	}
	sess.mu.Lock()
	if !sess.closed && sess.reattaching && sess.attached == nil {
		sess.reattaching = false
		if sess.detachTimer != nil {
			sess.detachTimer.Stop()
		}
		if grace <= 0 {
			grace = defaultShellDetachGrace
		}
		sess.detachTimer = time.AfterFunc(grace, func() {
			sess.mu.Lock()
			stillDetached := !sess.closed && sess.attached == nil && !sess.reattaching
			sess.mu.Unlock()
			if stillDetached {
				sess.terminate("disconnected", nil, "", "")
			}
		})
	}
	sess.mu.Unlock()
}

func (m *deviceShellManager) install(key deviceShellKey, reservation *deviceShellSlot, sess *deviceShellSession) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.byKey[key] != reservation {
		return false // revoked or drained while StartPTY was in flight
	}
	m.nextGen++
	sess.gen = m.nextGen
	sess.manager = m
	reservation.session = sess
	reservation.cancelStart = nil
	return true
}

// revokeWhere snapshots identities under the lock. Permission lookups and
// process shutdown must never block unrelated shell reservations.
func (m *deviceShellManager) revokeWhere(deny func(workspaceID, nodeID, userID string) bool) {
	m.mu.Lock()
	snapshot := make(map[deviceShellKey]*deviceShellSlot, len(m.byKey))
	for key, slot := range m.byKey {
		snapshot[key] = slot
	}
	m.mu.Unlock()
	for key, slot := range snapshot {
		if !deny(slot.workspaceID, slot.nodeID, key.userID) {
			continue
		}
		m.mu.Lock()
		if m.byKey[key] != slot {
			m.mu.Unlock()
			continue
		}
		delete(m.byKey, key)
		sess, cancel := slot.session, slot.cancelStart
		m.mu.Unlock()
		if cancel != nil {
			cancel()
		}
		if sess != nil {
			sess.terminate("access_revoked", nil, "", "")
		}
	}
}

func (m *deviceShellManager) remove(key deviceShellKey, gen uint64) {
	m.mu.Lock()
	if slot, ok := m.byKey[key]; ok && slot.session != nil && slot.session.gen == gen {
		delete(m.byKey, key)
	}
	m.mu.Unlock()
}

// closeAll terminates every tracked device shell session (called on server shutdown & hot-reload drain).
func (m *deviceShellManager) closeAll(reason string) {
	m.mu.Lock()
	var list []*deviceShellSession
	for k, slot := range m.byKey {
		if slot.session != nil {
			list = append(list, slot.session)
		} else if slot.cancelStart != nil {
			slot.cancelStart()
		}
		delete(m.byKey, k)
	}
	m.mu.Unlock()
	for _, sess := range list {
		sess.terminate(reason, nil, "server_closing", "Server is shutting down")
	}
}

// CloseInteractiveShells closes all active device shell sessions and terminates embedded local PTYs
// so neither normal shutdown nor hot-reload drain leaves orphan shell process groups behind.
func (s *Server) CloseInteractiveShells(reason string) {
	if reason == "" {
		reason = "server_shutdown"
	}
	s.shellSessions.device.closeAll(reason)
	if s.nodeHub != nil {
		s.nodeHub.CloseEmbeddedPTYs()
	}
}

// recheckNode re-runs each open device-shell socket's access check on nodeID (used when a shared
// device becomes personal or is revoked, TON-246).
func (r *cloudWSRegistry) recheckNode(ctx context.Context, nodeID string) int {
	nodeID = strings.TrimSpace(nodeID)
	if nodeID == "" {
		return 0
	}
	r.mu.Lock()
	var targets []*cloudWSEntry
	for e := range r.entries {
		if e.nodeID == nodeID && e.recheck != nil {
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

func (s *Server) recheckCloudWSNode(nodeID string) int {
	return s.cloudWS.recheckNode(context.Background(), nodeID)
}
