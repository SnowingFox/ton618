package api

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/gorilla/websocket"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/node"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/realtime"
	"github.com/SnowingFox/ton618/server/internal/sandbox"
)

const (
	inputAccessFor   = 2 * time.Second  // how long an answer counts while somebody types
	inputAccessGrace = 30 * time.Second // and while nobody can answer, like the periodic check
)

// inputAccess asks before input, a resize or a signal whether this person may still use the shell. Lost access ends it.
type inputAccess struct {
	checks []realtime.Revalidator
	revoke func()
	last   time.Time
}

func newInputAccess(r *http.Request, thread realtime.Revalidator, revoke func()) *inputAccess {
	a := &inputAccess{revoke: revoke, last: time.Now()}
	for _, c := range []realtime.Revalidator{realtime.RevalidatorFromContext(r.Context()), thread} {
		if c != nil {
			a.checks = append(a.checks, c)
		}
	}
	return a
}

func (a *inputAccess) ok(ctx context.Context) bool {
	since := time.Since(a.last)
	if since < inputAccessFor {
		return true
	}
	cctx, cancel := context.WithTimeout(ctx, cloudWSRecheckTimeout)
	defer cancel()
	for _, check := range a.checks {
		if err := check(cctx); errors.Is(err, realtime.ErrAccessRevoked) {
			a.revoke()
			return false
		} else if err != nil {
			return since < inputAccessGrace
		}
	}
	a.last = time.Now()
	return true
}

// newShellNote is what a person reads who gets a new shell although they had one.
const newShellNote = "The earlier shell has ended. This is a new one in the same folder."

// shellConnectProblem says why nobody gets into a shell that is there.
func shellConnectProblem(err error) shellControlMsg {
	if errors.Is(err, sandbox.ErrAsleep) {
		return asleepMsg
	}
	return shellControlMsg{Type: "error", Code: "connect_failed", Message: err.Error()}
}

func shellStartProblem(err error) shellControlMsg {
	switch {
	case errors.Is(err, sandbox.ErrAsleep):
		return asleepMsg
	case errors.Is(err, sandbox.ErrAgentAway): // the page tries again
		return shellControlMsg{Type: "error", Code: "sandbox_not_ready", Message: err.Error()}
	case errors.Is(err, sandbox.ErrOldAgent):
		return shellControlMsg{Type: "error", Code: "old_agent", Message: err.Error()}
	case err != nil:
		return shellControlMsg{Type: "error", Code: "start_failed", Message: err.Error()}
	}
	return shellControlMsg{Type: "error", Code: "start_failed", Message: "failed to start shell"}
}

func shellExitMsg(ev sandbox.PTYEvent) shellControlMsg {
	if ev.Status == "idle_timeout" {
		return shellControlMsg{Type: "error", Code: "idle_timeout", Message: fmt.Sprintf("Shell closed after %d hours without input", int(node.MaxPTYIdleTimeout.Hours()))}
	}
	return shellControlMsg{Type: "exit", ExitCode: ev.ExitCode, Status: ev.Status, Message: ev.Error}
}

// shellRefusal is why this connection opens no shell and wakes nothing (nil = it may).
func (s *Server) shellRefusal(row db.CloudSandboxRow, asked bool) *shellControlMsg {
	if err := s.cloud.TerminalProblem(row); err != nil {
		return &shellControlMsg{Type: "error", Code: "no_terminal", Message: err.Error()}
	}
	asleep := row.ShownState() == protocol.CloudSandboxPaused || row.State == protocol.CloudSandboxPausing
	if asleep && !(asked && s.cloud.CanOpen(false)) { // a page that connects by itself wakes nothing, and here its Wake button asks for the wake
		msg := asleepMsg
		return &msg
	}
	return nil
}

// refuseShellReader tells somebody who may only read why they get no shell (TON-458): what is typed or printed there can be a
// password. The page can only read a frame, not the answer to its request.
func (s *Server) refuseShellReader(w http.ResponseWriter, r *http.Request) {
	upgrader := s.cloudWSUpgrader()
	conn, err := upgrader.Upgrade(w, r, nil)
	if err != nil {
		return
	}
	defer conn.Close()
	end := time.Now().Add(5 * time.Second)
	_ = conn.SetWriteDeadline(end)
	_ = conn.WriteJSON(shellControlMsg{Type: "error", Code: "read_only", Message: "Only people who can edit this thread can use its terminal."})
	_ = conn.WriteControl(websocket.CloseMessage, websocket.FormatCloseMessage(websocket.CloseNormalClosure, "read only"), end)
}
