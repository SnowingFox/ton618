// Package handoff passes a listening socket to a freshly started binary and waits for it to
// signal readiness (zero-downtime reloads of galaxia-server and galaxia-gateway, TON-145).
// Standard library only.
package handoff

import (
	"bufio"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
)

const (
	EnvInheritedListenerFD        = "GALAXIA_INHERITED_LISTENER_FD"
	EnvInheritedMachineListenerFD = "GALAXIA_INHERITED_MACHINE_LISTENER_FD"
	EnvInheritedMachineAddr       = "GALAXIA_INHERITED_MACHINE_ADDR"
	EnvReadyFD                    = "GALAXIA_READY_FD"
	EnvReloadBin                  = "GALAXIA_RELOAD_BIN"
	EnvHotReloadDir               = "GALAXIA_HOTRELOAD_DIR"

	readySentinel = "READY"
)

// ReloadResult summarizes a completed hot-reload handoff.
type ReloadResult struct {
	OldPID        int `json:"oldPid"`
	NewPID        int `json:"newPid"`
	DrainingTurns int `json:"drainingTurns"`
}

// DirFor returns a short per-instance Unix socket directory under os.TempDir()
// (kept well below macOS's 104-byte sun_path limit) scoped by addr + dbURL.
func DirFor(addr, dbURL string) string {
	if override := strings.TrimSpace(os.Getenv(EnvHotReloadDir)); override != "" {
		return override
	}
	sum := sha256.Sum256([]byte(strings.TrimSpace(addr) + "|" + strings.TrimSpace(dbURL)))
	tag := hex.EncodeToString(sum[:4])
	return filepath.Join(os.TempDir(), fmt.Sprintf("galaxia-%d-%s", os.Getuid(), tag))
}

// PeerSocketPath returns the Unix domain socket path for a draining server PID.
func PeerSocketPath(dir string, pid int) string {
	return filepath.Join(dir, fmt.Sprintf("p-%d.sock", pid))
}

// ActivePIDPath returns the file tracking the currently active server PID.
func ActivePIDPath(dir string) string {
	return filepath.Join(dir, "active.pid")
}

// EnsureDir creates the hot-reload socket directory with 0700 permissions.
func EnsureDir(dir string) error {
	return os.MkdirAll(dir, 0o700)
}

// WriteActivePID atomically writes pid to <dir>/active.pid.
func WriteActivePID(dir string, pid int) error {
	if err := EnsureDir(dir); err != nil {
		return err
	}
	tmp := fmt.Sprintf("%s.%d.tmp", ActivePIDPath(dir), pid)
	if err := os.WriteFile(tmp, []byte(fmt.Sprintf("%d\n", pid)), 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, ActivePIDPath(dir))
}

// ResolveExecutable captures the absolute path of the current binary at startup
// (before any in-place `mv` replacement can happen on disk).
func ResolveExecutable() string {
	if override := strings.TrimSpace(os.Getenv(EnvReloadBin)); override != "" {
		if abs, err := filepath.Abs(override); err == nil {
			return abs
		}
		return override
	}
	exe, err := os.Executable()
	if err != nil {
		return ""
	}
	exe = strings.TrimSuffix(exe, " (deleted)")
	if resolved, err := filepath.EvalSymlinks(exe); err == nil && resolved != "" {
		return strings.TrimSuffix(resolved, " (deleted)")
	}
	return exe
}

// AcquireListener returns an inherited TCP listener if GALAXIA_INHERITED_LISTENER_FD is set,
// or opens a fresh TCP listener on addr. The bool indicates whether the listener was inherited.
func AcquireListener(addr string) (net.Listener, bool, error) {
	if rawFD := strings.TrimSpace(os.Getenv(EnvInheritedListenerFD)); rawFD != "" {
		fd, err := strconv.Atoi(rawFD)
		if err != nil || fd < 3 {
			return nil, false, fmt.Errorf("invalid %s=%q", EnvInheritedListenerFD, rawFD)
		}
		f := os.NewFile(uintptr(fd), "galaxia-inherited-listener")
		if f == nil {
			return nil, false, fmt.Errorf("failed to wrap inherited listener fd %d", fd)
		}
		ln, err := net.FileListener(f)
		_ = f.Close()
		if err != nil {
			return nil, false, fmt.Errorf("net.FileListener(fd=%d): %w", fd, err)
		}
		return ln, true, nil
	}
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return nil, false, err
	}
	return ln, false, nil
}

// AcquireMachineListener returns the inherited machine-facing TCP listener and its bound
// address if the parent server handed one off across a hot reload. Returns (nil, "", false, nil)
// on a normal cold start.
func AcquireMachineListener() (net.Listener, string, bool, error) {
	rawFD := strings.TrimSpace(os.Getenv(EnvInheritedMachineListenerFD))
	if rawFD == "" {
		return nil, "", false, nil
	}
	fd, err := strconv.Atoi(rawFD)
	if err != nil || fd < 3 {
		return nil, "", false, fmt.Errorf("invalid %s=%q", EnvInheritedMachineListenerFD, rawFD)
	}
	f := os.NewFile(uintptr(fd), "galaxia-inherited-machine-listener")
	if f == nil {
		return nil, "", false, fmt.Errorf("failed to wrap inherited machine listener fd %d", fd)
	}
	ln, err := net.FileListener(f)
	_ = f.Close()
	if err != nil {
		return nil, "", false, fmt.Errorf("net.FileListener(machine fd=%d): %w", fd, err)
	}
	addr := strings.TrimSpace(os.Getenv(EnvInheritedMachineAddr))
	if addr == "" && ln.Addr() != nil {
		addr = ln.Addr().String()
	}
	return ln, addr, true, nil
}

// SignalReady notifies the parent process (if any) via GALAXIA_READY_FD that the new server
// has booted and is actively accepting traffic on the handed-off listener.
func SignalReady() {
	rawFD := strings.TrimSpace(os.Getenv(EnvReadyFD))
	if rawFD == "" {
		return
	}
	fd, err := strconv.Atoi(rawFD)
	if err != nil || fd < 3 {
		return
	}
	f := os.NewFile(uintptr(fd), "galaxia-ready-pipe")
	if f == nil {
		return
	}
	_, _ = f.WriteString(readySentinel + "\n")
	_ = f.Close()
}

type fileListener interface {
	File() (*os.File, error)
}

// SpawnAndHandoff spawns execPath with a duplicated copy of ln (FD 3) and a readiness pipe (FD 4),
// then waits up to readyTimeout for the child to call SignalReady(). If the child fails to boot or
// times out, it is terminated and an error is returned while the caller's listener remains intact.
func SpawnAndHandoff(
	execPath string,
	args []string,
	ln net.Listener,
	extraEnv map[string]string,
	readyTimeout time.Duration,
) (int, error) {
	return SpawnAndHandoffWithMachine(execPath, args, ln, nil, "", extraEnv, readyTimeout)
}

// SpawnAndHandoffWithMachine is SpawnAndHandoff plus optional handoff of the machine-facing
// listener (FD 5) so hot reloads preserve the exact machine listener port for running and
// sleeping cloud machine containers.
func SpawnAndHandoffWithMachine(
	execPath string,
	args []string,
	ln net.Listener,
	machineLn net.Listener,
	machineAddr string,
	extraEnv map[string]string,
	readyTimeout time.Duration,
) (int, error) {
	child, err := SpawnChild(execPath, args, ln, machineLn, machineAddr, extraEnv, readyTimeout)
	if err != nil {
		return 0, err
	}
	return child.PID, nil
}

// Child is a server generation spawned by SpawnChild. Exited is closed once it exits (this
// process reaps it, so it never lingers as a zombie); State then holds its exit status.
type Child struct {
	PID    int
	Exited <-chan struct{}
	state  *os.ProcessState
}

// State returns the child's exit status once Exited is closed (nil before).
func (c *Child) State() *os.ProcessState { return c.state }

// SpawnChild is SpawnAndHandoffWithMachine returning the running child, so the parent can
// notice when it exits (TON-145: a draining parent replaces a crashed successor).
func SpawnChild(
	execPath string,
	args []string,
	ln net.Listener,
	machineLn net.Listener,
	machineAddr string,
	extraEnv map[string]string,
	readyTimeout time.Duration,
) (*Child, error) {
	if strings.TrimSpace(execPath) == "" {
		return nil, errors.New("reload executable path is empty")
	}
	info, err := os.Stat(execPath)
	if err != nil {
		return nil, fmt.Errorf("reload binary %q not accessible: %w", execPath, err)
	}
	if info.IsDir() {
		return nil, fmt.Errorf("reload binary %q is a directory", execPath)
	}

	fl, ok := ln.(fileListener)
	if !ok {
		return nil, fmt.Errorf("listener %T does not support File() handoff", ln)
	}
	lnFile, err := fl.File()
	if err != nil {
		return nil, fmt.Errorf("dup listener fd: %w", err)
	}
	defer func() { _ = lnFile.Close() }()

	readyR, readyW, err := os.Pipe()
	if err != nil {
		return nil, fmt.Errorf("create ready pipe: %w", err)
	}
	defer func() { _ = readyR.Close() }()

	extraFiles := []*os.File{lnFile, readyW} // FD 3 = main listener, FD 4 = readyW
	childExtra := make(map[string]string, len(extraEnv)+2)
	for k, v := range extraEnv {
		childExtra[k] = v
	}
	var machineLnFile *os.File
	if machineLn != nil {
		if mfl, ok := machineLn.(fileListener); ok {
			if mf, err := mfl.File(); err == nil {
				machineLnFile = mf
				defer func() { _ = machineLnFile.Close() }()
				extraFiles = append(extraFiles, machineLnFile) // FD 5 = machine listener
				childExtra[EnvInheritedMachineListenerFD] = "5"
				addr := strings.TrimSpace(machineAddr)
				if addr == "" && machineLn.Addr() != nil {
					addr = machineLn.Addr().String()
				}
				childExtra[EnvInheritedMachineAddr] = addr
			}
		}
	}

	if readyTimeout <= 0 {
		readyTimeout = 20 * time.Second
	}

	cmd := exec.Command(execPath, args...)
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	cmd.ExtraFiles = extraFiles
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Env = buildChildEnv(os.Environ(), childExtra, machineLnFile != nil)

	if err := cmd.Start(); err != nil {
		_ = readyW.Close()
		return nil, fmt.Errorf("start reloaded server %q: %w", execPath, err)
	}
	// Close parent's write end so readyR sees EOF immediately if the child crashes early.
	_ = readyW.Close()

	childPID := cmd.Process.Pid

	readyCh := make(chan error, 1)
	go func() {
		scanner := bufio.NewScanner(readyR)
		if scanner.Scan() && strings.TrimSpace(scanner.Text()) == readySentinel {
			readyCh <- nil
			return
		}
		if scanErr := scanner.Err(); scanErr != nil {
			readyCh <- fmt.Errorf("read child ready signal: %w", scanErr)
			return
		}
		readyCh <- errors.New("reloaded server exited before signaling ready")
	}()

	timer := time.NewTimer(readyTimeout)
	defer timer.Stop()

	select {
	case err := <-readyCh:
		if err == nil {
			// The child serves on its own from here. Reap it when it exits so it never lingers
			// as a zombie, and let the caller notice (a crashed successor of a draining parent).
			exited := make(chan struct{})
			child := &Child{PID: childPID, Exited: exited}
			go func() {
				_ = cmd.Wait()
				child.state = cmd.ProcessState
				close(exited)
			}()
			return child, nil
		}
		killChildGroup(childPID)
		if waitErr := cmd.Wait(); waitErr != nil {
			return nil, fmt.Errorf("reloaded server exited before ready: %w", waitErr)
		}
		return nil, err
	case <-timer.C:
		killChildGroup(childPID)
		_ = cmd.Wait()
		return nil, fmt.Errorf("timed out after %s waiting for reloaded server (pid=%d) to become ready", readyTimeout, childPID)
	}
}

func killChildGroup(pid int) {
	if pid <= 0 {
		return
	}
	_ = syscall.Kill(-pid, syscall.SIGTERM)
	time.AfterFunc(2*time.Second, func() {
		_ = syscall.Kill(-pid, syscall.SIGKILL)
	})
}

// legacyEnvName is the pre-rename (TON-187) name of a GALAXIA_* variable.
func legacyEnvName(k string) string { return "TON618_" + strings.TrimPrefix(k, "GALAXIA_") }

func buildChildEnv(base []string, extra map[string]string, hasMachineLn bool) []string {
	merged := make(map[string]string, len(base)+len(extra)+2)
	for _, kv := range base {
		k, v, ok := strings.Cut(kv, "=")
		if !ok {
			continue
		}
		merged[k] = v
	}
	// A server started by a pre-rename parent still carries TON618_* twins of the handoff
	// variables (TON-187). The child's config.NormalizeLegacyEnv would copy a stale twin back
	// when the GALAXIA_* name is unset (e.g. no machine listener this time): drop them all.
	for _, k := range []string{EnvInheritedListenerFD, EnvInheritedMachineListenerFD, EnvInheritedMachineAddr, EnvReadyFD} {
		delete(merged, legacyEnvName(k))
	}
	if !hasMachineLn {
		delete(merged, EnvInheritedMachineListenerFD)
		delete(merged, EnvInheritedMachineAddr)
	}
	for k, v := range extra {
		merged[k] = v
	}
	merged[EnvInheritedListenerFD] = "3"
	merged[EnvReadyFD] = "4"

	out := make([]string, 0, len(merged))
	for k, v := range merged {
		out = append(out, k+"="+v)
	}
	return out
}
