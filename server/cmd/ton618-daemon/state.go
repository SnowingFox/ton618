package main

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/SnowingFox/ton618/server/internal/node"
)

// daemonState is <config>.state.json (~/.ton618/daemon.state.json), written by the running
// daemon so `pair`, `status` and the desktop app can tell whether it is up and connected
// without talking to it. It holds no secrets.
type daemonState struct {
	PID            int    `json:"pid"`
	RunsAs         string `json:"runsAs,omitempty"` // service | desktop | terminal
	Label          string `json:"label,omitempty"`
	NodeID         string `json:"nodeId,omitempty"`
	Server         string `json:"server,omitempty"`
	Version        string `json:"version,omitempty"`
	StartedAt      string `json:"startedAt,omitempty"`
	Connected      bool   `json:"connected"`
	ConnectedAt    string `json:"connectedAt,omitempty"`
	DisconnectedAt string `json:"disconnectedAt,omitempty"`
	LastError      string `json:"lastError,omitempty"`
	// UpgradePending: a new binary is installed; the daemon restarts on it once idle.
	UpgradePending bool `json:"upgradePending,omitempty"`
	// UpdateMode and Update are the self-update (TON-198): how this daemon gets new versions and
	// what it last did about it.
	UpdateMode string        `json:"updateMode,omitempty"`
	Update     *updateStatus `json:"update,omitempty"`
	UpdatedAt  string        `json:"updatedAt,omitempty"`
	// Drops are the connections lost in the last 24 hours (TON-374).
	Drops []connectionDrop `json:"drops,omitempty"`
}

func statePathFor(configPath string) string {
	return strings.TrimSuffix(configPath, ".json") + ".state.json"
}

func lockPathFor(configPath string) string {
	return strings.TrimSuffix(configPath, ".json") + ".lock"
}

func readState(path string) (daemonState, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return daemonState{}, err
	}
	var st daemonState
	err = json.Unmarshal(raw, &st)
	return st, err
}

// live reports whether the process that wrote st is still running.
func (st daemonState) live() bool { return st.PID > 0 && processAlive(st.PID) }

// stateWriter owns the state file of one running daemon.
type stateWriter struct {
	mu   sync.Mutex
	path string
	st   daemonState
	now  func() time.Time
}

func newStateWriter(path string, initial daemonState) *stateWriter {
	w := &stateWriter{path: path, st: initial, now: time.Now}
	if previous, err := readState(path); err == nil && len(initial.Drops) == 0 {
		w.st.Drops = recentDrops(previous.Drops, w.now())
	}
	w.update(func(*daemonState) {})
	return w
}

func (w *stateWriter) update(fn func(*daemonState)) {
	if w == nil {
		return
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	fn(&w.st)
	w.st.UpdatedAt = w.now().UTC().Format(time.RFC3339Nano)
	raw, err := json.MarshalIndent(w.st, "", "  ")
	if err != nil {
		return
	}
	_ = os.MkdirAll(filepath.Dir(w.path), 0o700)
	tmp := w.path + ".tmp"
	if os.WriteFile(tmp, append(raw, '\n'), 0o600) == nil {
		_ = os.Rename(tmp, w.path)
	}
}

func (w *stateWriter) connected() {
	w.update(func(st *daemonState) {
		st.Connected = true
		st.ConnectedAt = w.now().UTC().Format(time.RFC3339Nano)
		st.LastError = ""
	})
}

func (w *stateWriter) disconnected(err error) {
	w.update(func(st *daemonState) {
		if st.Connected {
			st.DisconnectedAt = w.now().UTC().Format(time.RFC3339Nano)
			st.Drops = recentDrops(append(st.Drops, connectionDrop{At: w.now().UTC(), Reason: dropReason(err)}), w.now())
		}
		st.Connected = false
		if err != nil {
			st.LastError = err.Error()
		}
	})
}

func (w *stateWriter) drops() *node.ConnectionDrops {
	w.mu.Lock()
	defer w.mu.Unlock()
	return summarizeDrops(w.st.Drops, w.now())
}

func (w *stateWriter) stopped() {
	w.update(func(st *daemonState) {
		st.PID = 0
		st.Connected = false
		st.DisconnectedAt = w.now().UTC().Format(time.RFC3339Nano)
		st.LastError = "stopped"
	})
}

// tokenRejected reports whether a connection error means the server no longer accepts this
// computer's token (it was revoked or removed).
func tokenRejected(msg string) bool {
	m := strings.ToLower(msg)
	return strings.Contains(m, "token rejected") || strings.Contains(m, "unauthorized") ||
		strings.Contains(m, "invalid or unknown token")
}

// ── upgrade watch ────────────────────────────────────────────────────────────

// binaryWatcher notices when the daemon's binary is replaced (install.sh, a package manager,
// a desktop app update) and asks the daemon to exit once it has no running work, so the
// service manager starts the new version. It never interrupts a running agent.
type binaryWatcher struct {
	path     string
	interval time.Duration
	idle     func() bool
	// verify runs the new binary (`version`) before restarting into it, so a broken or
	// half-written file never takes the daemon down.
	verify    func(path string) error
	onPending func()
	restart   func()
	logf      func(format string, args ...any)
}

func verifyBinary(path string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	return exec.CommandContext(ctx, path, "version").Run()
}

func (b binaryWatcher) run(ctx context.Context) {
	base, err := os.Stat(b.path)
	if err != nil {
		return
	}
	interval := b.interval
	if interval <= 0 {
		interval = 15 * time.Second
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	pending := false
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
		cur, err := os.Stat(b.path)
		if err != nil {
			continue // being replaced right now
		}
		if !pending {
			if os.SameFile(base, cur) && cur.ModTime().Equal(base.ModTime()) && cur.Size() == base.Size() {
				continue
			}
			pending = true
			if b.logf != nil {
				b.logf("a new ton618-daemon is installed at %s; restarting on it once no work is running", b.path)
			}
			if b.onPending != nil {
				b.onPending()
			}
		}
		if !b.idle() {
			continue
		}
		if b.verify != nil {
			if err := b.verify(b.path); err != nil {
				if b.logf != nil {
					b.logf("the new binary does not run (%v); staying on this version", err)
				}
				base, pending = cur, false
				continue
			}
			if !b.idle() { // work arrived while the new binary was checked
				continue
			}
		}
		b.restart()
		return
	}
}
