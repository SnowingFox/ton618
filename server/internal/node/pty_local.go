//go:build unix

package node

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
	"unsafe"

	"github.com/creack/pty"

	"github.com/SnowingFox/ton618/server/internal/target"
)

const defaultLocalPTYKillGrace = 1 * time.Second

// readEndGrace is how long the last output may take after the terminal was closed.
const readEndGrace = 500 * time.Millisecond

// localPTYKillGrace is overrideable in tests for fast SIGTERM->SIGKILL checks.
var localPTYKillGrace = defaultLocalPTYKillGrace

func ptySupportedOnOS() bool { return true }

type localPTYSession struct {
	pid       uint32
	cwd       string
	shell     string
	cmd       *exec.Cmd
	ptmx      *os.File
	queue     *ptyEventQueue
	waitDone  chan struct{}
	readDone  chan struct{}
	closeOnce sync.Once
	closed    atomic.Bool
	onDone    func()
	doneOnce  sync.Once

	writeMu sync.Mutex

	// fdMu serializes the ioctls against ptmx.Close(). Never call ptmx.Fd(), also not through pty.Setsize: it puts the
	// terminal back into blocking mode (closableTerminal).
	fdMu     sync.Mutex
	fdClosed bool

	idleMu      sync.Mutex
	idleTimeout time.Duration
	keepRunning bool
	idleTimer   *time.Timer
	timedOut    atomic.Bool
}

// StartLocalPTY spawns an interactive login shell bound to a real kernel PTY using creack/pty.
// Keystrokes and PTY output are never logged.
func StartLocalPTY(ctx context.Context, spec PTYSpec) (PTYSession, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	homeDir := strings.TrimSpace(spec.HomeDirOverride)
	if homeDir == "" {
		homeDir, _ = os.UserHomeDir()
	}

	cwd := resolveLocalPTYCwd(homeDir, spec.Cwd)
	shellPath, shellArgs := resolveLocalShell()
	cols, rows := ClampPTYSize(spec.Cols, spec.Rows)

	overrides := SanitizePTYEnv(spec.Env)
	if homeDir != "" {
		overrides["HOME"] = homeDir
	}
	if cwd != "" {
		overrides["PWD"] = cwd
	}
	overrides["SHELL"] = shellPath

	cmd := exec.Command(shellPath, shellArgs...)
	if cwd != "" {
		cmd.Dir = cwd
	}
	cmd.Env = target.SanitizedHostEnv(overrides)

	ptmx, err := pty.StartWithSize(cmd, &pty.Winsize{Cols: cols, Rows: rows})
	if err != nil {
		return nil, fmt.Errorf("start pty: %w", err)
	}

	pid := uint32(0)
	if cmd.Process != nil && cmd.Process.Pid > 0 {
		pid = uint32(cmd.Process.Pid)
	}

	idleTimeout := resolvePTYIdleTimeout(spec.IdleTimeout)
	sess := &localPTYSession{
		pid:         pid,
		cwd:         cwd,
		shell:       shellPath,
		cmd:         cmd,
		ptmx:        closableTerminal(ptmx),
		queue:       newPTYEventQueue(),
		waitDone:    make(chan struct{}),
		readDone:    make(chan struct{}),
		onDone:      spec.OnDone,
		idleTimeout: idleTimeout,
		keepRunning: spec.KeepWhileRunning,
	}

	sess.idleMu.Lock()
	sess.idleTimer = time.AfterFunc(idleTimeout, sess.onIdleTimeout)
	sess.idleMu.Unlock()

	go sess.readLoop()
	go sess.waitLoop()

	return sess, nil
}

func (s *localPTYSession) PID() uint32             { return s.pid }
func (s *localPTYSession) Cwd() string             { return s.cwd }
func (s *localPTYSession) Shell() string           { return s.shell }
func (s *localPTYSession) Events() <-chan PTYEvent { return s.queue.out }
func (s *localPTYSession) Err() error              { return s.queue.Err() }

func (s *localPTYSession) touchActivity() {
	if s.closed.Load() {
		return
	}
	s.idleMu.Lock()
	if s.idleTimer != nil && !s.closed.Load() {
		s.idleTimer.Reset(s.idleTimeout)
	}
	s.idleMu.Unlock()
}

func (s *localPTYSession) stopIdleTimer() {
	s.idleMu.Lock()
	if s.idleTimer != nil {
		s.idleTimer.Stop()
		s.idleTimer = nil
	}
	s.idleMu.Unlock()
}

func (s *localPTYSession) onIdleTimeout() {
	if s.keepRunning && s.runsSomething() {
		s.touchActivity()
		return
	}
	if !s.timedOut.CompareAndSwap(false, true) || s.closed.Load() {
		return
	}
	s.queue.push(PTYEvent{
		PID:      s.pid,
		Exited:   true,
		ExitCode: 0,
		Status:   "idle_timeout",
		Error:    ErrPTYIdleTimeout.Error(),
	})
	s.queue.finish(ErrPTYIdleTimeout)
	go func() { _ = s.Close() }()
}

func (s *localPTYSession) Write(ctx context.Context, data []byte) error {
	if len(data) == 0 {
		return nil
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if s.closed.Load() {
		return io.ErrClosedPipe
	}
	s.touchActivity()
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	if s.closed.Load() {
		return io.ErrClosedPipe
	}
	for len(data) > 0 {
		n, err := s.ptmx.Write(data)
		if err != nil {
			return err
		}
		data = data[n:]
	}
	return nil
}

func (s *localPTYSession) closePTMX() {
	s.fdMu.Lock()
	defer s.fdMu.Unlock()
	if s.fdClosed {
		return
	}
	s.fdClosed = true
	_ = s.ptmx.Close()
}

func (s *localPTYSession) Resize(ctx context.Context, cols, rows uint16) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if s.closed.Load() {
		return io.ErrClosedPipe
	}
	s.touchActivity()
	cols, rows = ClampPTYSize(cols, rows)
	s.fdMu.Lock()
	defer s.fdMu.Unlock()
	if s.fdClosed {
		return io.ErrClosedPipe
	}
	size := pty.Winsize{Cols: cols, Rows: rows}
	return ioctlTerminal(s.ptmx, syscall.TIOCSWINSZ, unsafe.Pointer(&size))
}

func (s *localPTYSession) Signal(ctx context.Context, sig string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if s.closed.Load() {
		return io.ErrClosedPipe
	}
	syssig, err := parseAllowedSignal(sig)
	if err != nil {
		return err
	}
	s.touchActivity()
	return s.signalGroup(syssig)
}

func (s *localPTYSession) signalGroup(sig syscall.Signal) error {
	if s.pid == 0 {
		return nil
	}
	pgid := int(s.pid)
	err := syscall.Kill(-pgid, sig)
	if errors.Is(err, syscall.ESRCH) {
		return nil
	}
	if err != nil && s.cmd.Process != nil {
		pErr := s.cmd.Process.Signal(sig)
		if errors.Is(pErr, os.ErrProcessDone) || errors.Is(pErr, syscall.ESRCH) {
			return nil
		}
		return pErr
	}
	return nil
}

func (s *localPTYSession) readLoop() {
	defer close(s.readDone)
	buf := make([]byte, 16*1024)
	for {
		n, err := s.ptmx.Read(buf)
		if n > 0 {
			chunk := append([]byte(nil), buf[:n]...)
			s.queue.push(PTYEvent{PID: s.pid, Data: chunk})
		}
		if err != nil {
			// On Linux/macOS, reading a PTY master after the slave closes yields EIO or EOF.
			return
		}
	}
}

func (s *localPTYSession) notifyDone() {
	s.doneOnce.Do(func() {
		if s.onDone != nil {
			s.onDone()
		}
	})
}

func (s *localPTYSession) waitLoop() {
	defer s.notifyDone()
	defer close(s.waitDone)
	waitErr := s.cmd.Wait()
	s.stopIdleTimer()

	// Allow any trailing output written right before process exit to drain, while avoiding
	// hanging indefinitely if a backgrounded child inherited the slave PTY fd.
	drain := time.NewTimer(50 * time.Millisecond)
	select {
	case <-s.readDone:
		drain.Stop()
	case <-drain.C:
	}
	s.closePTMX()
	left := time.NewTimer(readEndGrace)
	select {
	case <-s.readDone:
	case <-left.C: // a program that outlives the shell holds the terminal, and the read doesn't end
	}
	left.Stop()

	if s.timedOut.Load() {
		return
	}

	exitCode, status, errMsg := classifyProcessExit(waitErr)
	if !s.closed.Load() {
		s.queue.push(PTYEvent{
			PID:      s.pid,
			Exited:   true,
			ExitCode: exitCode,
			Status:   status,
			Error:    errMsg,
		})
	}
	s.queue.finish(nil)
}

func (s *localPTYSession) Close() error {
	s.closeOnce.Do(func() {
		s.closed.Store(true)
		s.stopIdleTimer()

		// Terminate the PTY's process group cleanly (SIGHUP + SIGTERM, then SIGKILL after grace).
		select {
		case <-s.waitDone:
		default:
			_ = s.signalGroup(syscall.SIGHUP)
			_ = s.signalGroup(syscall.SIGTERM)
			grace := localPTYKillGrace
			if grace <= 0 {
				grace = defaultLocalPTYKillGrace
			}
			timer := time.NewTimer(grace)
			select {
			case <-s.waitDone:
				timer.Stop()
			case <-timer.C:
				_ = s.signalGroup(syscall.SIGKILL)
			}
		}

		s.closePTMX()

		// Wait briefly for reaper & reader goroutines so FDs and child processes are reaped.
		reap, stop := context.WithTimeout(context.Background(), 2*time.Second) // for both together
		select {
		case <-s.waitDone:
		case <-reap.Done():
		}
		select {
		case <-s.readDone:
		case <-reap.Done():
		}
		stop()

		if !s.timedOut.Load() {
			s.queue.stop()
		}
		s.notifyDone()
	})
	return nil
}

func parseAllowedSignal(sig string) (syscall.Signal, error) {
	s := strings.ToUpper(strings.TrimSpace(sig))
	s = strings.TrimPrefix(s, "SIG")
	switch s {
	case "TERM":
		return syscall.SIGTERM, nil
	case "KILL":
		return syscall.SIGKILL, nil
	case "INT":
		return syscall.SIGINT, nil
	case "HUP":
		return syscall.SIGHUP, nil
	default:
		return 0, fmt.Errorf("unsupported signal %q", sig)
	}
}

func classifyProcessExit(waitErr error) (exitCode int, status, errMsg string) {
	if waitErr == nil {
		return 0, "exited", ""
	}
	var ee *exec.ExitError
	if errors.As(waitErr, &ee) {
		if ws, ok := ee.Sys().(syscall.WaitStatus); ok {
			if ws.Signaled() {
				sig := ws.Signal()
				return 128 + int(sig), sig.String(), ""
			}
			return ws.ExitStatus(), "exited", ""
		}
		return ee.ExitCode(), "exited", ""
	}
	return 1, "error", waitErr.Error()
}

func resolveLocalPTYCwd(homeDir, raw string) string {
	raw = strings.TrimSpace(raw)
	if raw != "" && !strings.ContainsAny(raw, "\x00\r\n") {
		expanded := target.ExpandLocalHomeFor(homeDir, raw)
		if filepath.IsAbs(expanded) {
			clean := filepath.Clean(expanded)
			if st, err := os.Stat(clean); err == nil && st.IsDir() {
				return clean
			}
		}
	}
	if homeDir != "" {
		if st, err := os.Stat(homeDir); err == nil && st.IsDir() {
			return homeDir
		}
	}
	return "/"
}

func resolveLocalShell() (string, []string) {
	candidates := make([]string, 0, 5)
	if envShell := strings.TrimSpace(os.Getenv("SHELL")); envShell != "" && filepath.IsAbs(envShell) && !strings.ContainsAny(envShell, "\x00\r\n") {
		candidates = append(candidates, envShell)
	}
	candidates = append(candidates, "/bin/zsh", "/usr/bin/zsh", "/bin/bash", "/bin/sh")
	for _, c := range candidates {
		st, err := os.Stat(c)
		if err == nil && !st.IsDir() && st.Mode()&0o111 != 0 {
			switch filepath.Base(c) {
			case "zsh", "bash", "fish", "ksh":
				return c, []string{"-l"}
			default:
				return c, nil
			}
		}
	}
	return "/bin/sh", nil
}
