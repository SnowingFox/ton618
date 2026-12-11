//go:build unix

package target

import (
	"errors"
	"os/exec"
	"syscall"
	"time"
)

// ConfigureProcessGroup puts cmd into its own process group so child trees
// can be cleanly terminated without leaving orphan subprocesses behind.
func ConfigureProcessGroup(cmd *exec.Cmd) {
	if cmd == nil {
		return
	}
	if cmd.SysProcAttr == nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{}
	}
	cmd.SysProcAttr.Setpgid = true
}

// GracefulKillGroup sends SIGTERM to the entire process group (-pgid), waits up to grace
// for all members to exit, and escalates to SIGKILL if any process remains alive.
func GracefulKillGroup(pgid int, grace time.Duration) error {
	if pgid <= 0 {
		return nil
	}
	if grace <= 0 {
		grace = DefaultGracePeriod
	}

	if err := syscall.Kill(-pgid, syscall.SIGTERM); err != nil {
		if errors.Is(err, syscall.ESRCH) {
			return nil
		}
		return err
	}

	deadline := time.Now().Add(grace)
	for time.Now().Before(deadline) {
		if err := syscall.Kill(-pgid, 0); errors.Is(err, syscall.ESRCH) {
			return nil
		}
		time.Sleep(25 * time.Millisecond)
	}

	if err := syscall.Kill(-pgid, syscall.SIGKILL); err != nil && !errors.Is(err, syscall.ESRCH) {
		return err
	}
	return nil
}

// GracefulKillCmd sends SIGTERM to cmd's process group, waits on done (process exit)
// or grace duration, and escalates to SIGKILL if still running.
func GracefulKillCmd(cmd *exec.Cmd, done <-chan struct{}, grace time.Duration) error {
	if cmd == nil || cmd.Process == nil {
		return nil
	}
	pgid := cmd.Process.Pid
	if pgid <= 0 {
		return nil
	}
	if grace <= 0 {
		grace = DefaultGracePeriod
	}

	if err := syscall.Kill(-pgid, syscall.SIGTERM); err != nil {
		if errors.Is(err, syscall.ESRCH) {
			return nil
		}
		// Fallback to direct process kill if pgid differs.
		_ = cmd.Process.Signal(syscall.SIGTERM)
	}

	timer := time.NewTimer(grace)
	defer timer.Stop()

	select {
	case <-done:
		return nil
	case <-timer.C:
	}

	if err := syscall.Kill(-pgid, syscall.SIGKILL); err != nil && !errors.Is(err, syscall.ESRCH) {
		_ = cmd.Process.Kill()
	}
	return nil
}
