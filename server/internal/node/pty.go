package node

import (
	"context"
	"errors"
	"strings"
	"sync"
	"time"

	"github.com/SnowingFox/ton618/server/internal/keepawake"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// CapabilityPTY is advertised in RegisterPayload.Capabilities by daemons (v0.2.6+) and
// EmbeddedLocalNode on platforms that support interactive PTY shell sessions (TON-246).
const CapabilityPTY = "pty"

// CapabilityKeepAwake is advertised by a Mac that can stay awake while agents work (TON-473).
const CapabilityKeepAwake = "keep-awake"

// hostCapabilities are what this computer can do besides the defaults.
func hostCapabilities() []string {
	caps := []string{CapabilityCloudSync, CapabilityGitReturn}
	if ptySupportedOnOS() {
		caps = append(caps, CapabilityPTY)
	}
	if keepawake.Supported() {
		caps = append(caps, CapabilityKeepAwake)
	}
	return caps
}

const (
	// DefaultPTYIdleTimeout closes an interactive device PTY if no input/resize/signal arrives.
	DefaultPTYIdleTimeout = 30 * time.Minute
	// MaxPTYIdleTimeout caps caller-requested idle timeouts so a remote call cannot disable timeout.
	MaxPTYIdleTimeout = 4 * time.Hour
	// MaxDaemonPTYSessions is the hard per-daemon cap across all threads/users.
	MaxDaemonPTYSessions = 16
	// maxPTYQueueBytes bounds in-memory buffered PTY output per session so a slow browser never
	// stalls RemoteDaemonNode.readLoop or OOMs the server.
	maxPTYQueueBytes = 4 << 20
	// maxDaemonPTYInputBytes bounds queued keystrokes waiting for a slow PTY slave on the daemon.
	maxDaemonPTYInputBytes = 2 << 20
)

var (
	ErrPTYUnsupported = errors.New("interactive shell is not supported on this device")
	ErrPTYSessionCap  = errors.New("too many active shell sessions on this device")
	ErrPTYIdleTimeout = errors.New("shell closed after inactivity")
)

// PTYSpec configures a new interactive PTY session on a device or embedded local node.
type PTYSpec struct {
	Cwd  string
	Cols uint16
	Rows uint16
	Env  map[string]string
	// IdleTimeout overrides DefaultPTYIdleTimeout when > 0 (clamped to MaxPTYIdleTimeout).
	IdleTimeout time.Duration
	// KeepWhileRunning: the timeout waits for a program that runs in front of the shell.
	KeepWhileRunning bool
	// HomeDirOverride overrides os.UserHomeDir for deterministic tests.
	HomeDirOverride string
	// OnDone, when set, is invoked once after a local PTY exits or is closed (embedded slot release).
	OnDone func()
}

// PTYEvent is one output chunk or terminal lifecycle event emitted by a live PTYSession.
type PTYEvent struct {
	PID      uint32
	Data     []byte
	Exited   bool
	ExitCode int
	Status   string
	Error    string
}

// PTYSession is a live interactive PTY stream on a device (local or over /ws/nodes).
type PTYSession interface {
	PID() uint32
	Cwd() string
	Events() <-chan PTYEvent
	Err() error
	Write(ctx context.Context, data []byte) error
	Resize(ctx context.Context, cols, rows uint16) error
	Signal(ctx context.Context, sig string) error
	Close() error
}

// PTYRuntime is an optional NodeRuntime capability implemented by EmbeddedLocalNode and
// RemoteDaemonNode (when the connected daemon advertises CapabilityPTY).
type PTYRuntime interface {
	SupportsPTY() bool
	StartPTY(ctx context.Context, spec PTYSpec) (PTYSession, error)
}

// --- Wire payloads for node.pty.* frames (TON-246) ---

// PTYStartPayload starts an interactive login shell PTY on the daemon.
type PTYStartPayload struct {
	Cwd           string            `json:"cwd,omitempty"`
	Cols          uint16            `json:"cols,omitempty"`
	Rows          uint16            `json:"rows,omitempty"`
	Env           map[string]string `json:"env,omitempty"`
	IdleTimeoutMS int64             `json:"idleTimeoutMs,omitempty"`
	// KeepWhileRunning is PTYSpec.KeepWhileRunning. Daemons before it close the shell all the same.
	KeepWhileRunning bool `json:"keepWhileRunning,omitempty"`
}

// PTYStartedPayload acknowledges node.pty.start with the spawned shell's PID and actual cwd.
type PTYStartedPayload struct {
	PID   uint32 `json:"pid"`
	Cwd   string `json:"cwd,omitempty"`
	Shell string `json:"shell,omitempty"`
}

// PTYDataPayload carries raw terminal input or output bytes (base64 in JSON; NEVER logged).
type PTYDataPayload struct {
	Data []byte `json:"data,omitempty"`
}

// PTYResizePayload updates the PTY window dimensions.
type PTYResizePayload struct {
	Cols uint16 `json:"cols"`
	Rows uint16 `json:"rows"`
}

// PTYSignalPayload delivers a POSIX signal to the PTY process group.
type PTYSignalPayload struct {
	Signal string `json:"signal"`
}

// PTYExitPayload reports that the daemon PTY process has exited.
type PTYExitPayload struct {
	ExitCode int    `json:"exitCode"`
	Status   string `json:"status,omitempty"`
	Error    string `json:"error,omitempty"`
}

// HasCapability reports whether info advertises cap (case-insensitive).
func HasCapability(info protocol.NodeInfo, cap string) bool {
	want := strings.ToLower(strings.TrimSpace(cap))
	if want == "" {
		return false
	}
	for _, c := range info.Capabilities {
		if strings.ToLower(strings.TrimSpace(c)) == want {
			return true
		}
	}
	return false
}

// ClampPTYSize keeps terminal dimensions within safe positive bounds.
func ClampPTYSize(cols, rows uint16) (uint16, uint16) {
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

// SanitizePTYEnv filters caller-supplied env overrides to a strict terminal-display allowlist
// so remote clients can never inject loader/shell-hook variables (LD_PRELOAD, BASH_ENV, PATH, etc.).
func SanitizePTYEnv(in map[string]string) map[string]string {
	out := map[string]string{
		"TERM":      "xterm-256color",
		"COLORTERM": "truecolor",
	}
	for k, v := range in {
		if strings.ContainsAny(v, "\x00\r\n") || len(v) > 256 {
			continue
		}
		switch strings.TrimSpace(k) {
		case "TERM", "COLORTERM", "LANG", "LC_ALL", "LC_CTYPE":
			if strings.TrimSpace(v) != "" {
				out[strings.TrimSpace(k)] = v
			}
		}
	}
	return out
}

func resolvePTYIdleTimeout(requested time.Duration) time.Duration {
	if requested <= 0 {
		return DefaultPTYIdleTimeout
	}
	if requested > MaxPTYIdleTimeout {
		return MaxPTYIdleTimeout
	}
	return requested
}

// ptyEventQueue buffers PTYEvents without ever blocking pushers (e.g. RemoteDaemonNode.readLoop).
// Output chunks past maxPTYQueueBytes are dropped while preserving Exited and terminal lifecycle.
type ptyEventQueue struct {
	mu      sync.Mutex
	items   []PTYEvent
	bytes   int
	closed  bool
	wake    chan struct{}
	out     chan PTYEvent
	errMu   sync.Mutex
	err     error
	stopped chan struct{}
}

func newPTYEventQueue() *ptyEventQueue {
	q := &ptyEventQueue{
		wake:    make(chan struct{}, 1),
		out:     make(chan PTYEvent, 64),
		stopped: make(chan struct{}),
	}
	go q.pump()
	return q
}

func (q *ptyEventQueue) push(ev PTYEvent) {
	q.mu.Lock()
	if q.closed {
		q.mu.Unlock()
		return
	}
	if len(ev.Data) > 0 && !ev.Exited {
		if q.bytes+len(ev.Data) > maxPTYQueueBytes {
			q.mu.Unlock()
			return
		}
		q.bytes += len(ev.Data)
	}
	q.items = append(q.items, ev)
	q.mu.Unlock()
	select {
	case q.wake <- struct{}{}:
	default:
	}
}

func (q *ptyEventQueue) finish(err error) {
	if err != nil {
		q.errMu.Lock()
		if q.err == nil {
			q.err = err
		}
		q.errMu.Unlock()
	}
	q.mu.Lock()
	if q.closed {
		q.mu.Unlock()
		return
	}
	q.closed = true
	q.mu.Unlock()
	select {
	case q.wake <- struct{}{}:
	default:
	}
}

func (q *ptyEventQueue) stop() {
	q.finish(nil)
	select {
	case <-q.stopped:
	default:
		close(q.stopped)
	}
}

func (q *ptyEventQueue) Err() error {
	q.errMu.Lock()
	defer q.errMu.Unlock()
	return q.err
}

func (q *ptyEventQueue) pump() {
	defer close(q.out)
	for {
		q.mu.Lock()
		if len(q.items) == 0 {
			done := q.closed
			q.mu.Unlock()
			if done {
				return
			}
			select {
			case <-q.wake:
			case <-q.stopped:
				return
			}
			continue
		}
		ev := q.items[0]
		q.items[0] = PTYEvent{}
		q.items = q.items[1:]
		if len(ev.Data) > 0 {
			q.bytes -= len(ev.Data)
			if q.bytes < 0 {
				q.bytes = 0
			}
		}
		if len(q.items) == 0 {
			q.items = nil
		}
		q.mu.Unlock()

		select {
		case q.out <- ev:
		case <-q.stopped:
			return
		}
	}
}
