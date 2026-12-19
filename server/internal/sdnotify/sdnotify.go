// Package sdnotify speaks systemd's notification protocol (sd_notify) for zero-downtime
// reloads (TON-145).
//
// galaxia-server and galaxia-gateway run as Type=notify units with NotifyAccess=all and
// KillMode=process. On a reload the running process hands its listening socket to a freshly
// started binary (internal/handoff). That child calls Ready, which tells systemd it is up AND
// that it is now the unit's main process (MAINPID=<child>). The old process keeps running in
// the unit's cgroup until its in-flight work (agent turns, model streams) has finished; with
// KillMode=process a later stop or restart signals only the main process, never it.
//
// Outside systemd (NOTIFY_SOCKET unset) every call is a no-op, so `make reload` and plain
// `go run` behave as before.
package sdnotify

import (
	"fmt"
	"net"
	"os"
	"strings"
	"time"
)

// Enabled reports whether systemd gave this process a notification socket.
func Enabled() bool {
	return strings.TrimSpace(os.Getenv("NOTIFY_SOCKET")) != ""
}

// Notify sends state (newline-separated KEY=VALUE pairs) to $NOTIFY_SOCKET. It returns nil
// when there is no socket.
func Notify(state string) error {
	sock := strings.TrimSpace(os.Getenv("NOTIFY_SOCKET"))
	if sock == "" {
		return nil
	}
	if strings.HasPrefix(sock, "@") {
		sock = "\x00" + sock[1:] // abstract namespace
	}
	conn, err := net.DialUnix("unixgram", nil, &net.UnixAddr{Name: sock, Net: "unixgram"})
	if err != nil {
		return fmt.Errorf("sd_notify dial: %w", err)
	}
	defer conn.Close()
	_ = conn.SetWriteDeadline(time.Now().Add(2 * time.Second))
	if _, err := conn.Write([]byte(state)); err != nil {
		return fmt.Errorf("sd_notify write: %w", err)
	}
	return nil
}

// Ready tells systemd this process is up and is the unit's main process. Call it BEFORE
// signalling readiness to a parent that hands over (handoff.SignalReady): the parent may exit
// right after, and systemd must already know who the main process is by then.
func Ready(status string) error {
	return Notify(fmt.Sprintf("READY=1\nMAINPID=%d\nSTATUS=%s", os.Getpid(), oneLine(status)))
}

func oneLine(s string) string {
	s = strings.ReplaceAll(strings.TrimSpace(s), "\n", " ")
	if len(s) > 200 {
		s = s[:200]
	}
	return s
}
