//go:build unix

package main

import (
	"os"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
	"syscall"
)

// spawnDetached starts bin outside the service, so it outlives the daemon's exit: in its own
// session on macOS (launchd only kills the job's process group), in a transient systemd unit on
// Linux (systemd kills everything in the service's cgroup when the main process exits). Its
// output goes where the service's does (the service log).
func spawnDetached(bin string, args []string, label string) error {
	if runtime.GOOS == "linux" {
		if systemdRun, err := exec.LookPath("systemd-run"); err == nil {
			sargs := []string{"--quiet", "--collect", "--unit", strings.TrimSuffix(systemdUnitName(label), ".service") + "-update-watch-" + strconv.Itoa(os.Getpid())}
			if os.Geteuid() != 0 {
				sargs = append([]string{"--user"}, sargs...)
			}
			if logPath := defaultLogPath(label); fileExists(logPath) {
				sargs = append(sargs, "-p", "StandardOutput=append:"+logPath, "-p", "StandardError=append:"+logPath)
			}
			sargs = append(append(sargs, "--", bin), args...)
			if err := exec.Command(systemdRun, sargs...).Run(); err == nil {
				return nil
			}
		}
	}
	cmd := exec.Command(bin, args...)
	cmd.Stdout, cmd.Stderr = os.Stderr, os.Stderr // the service log (launchd's StandardErrorPath)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		return err
	}
	return cmd.Process.Release()
}

func fileExists(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}
