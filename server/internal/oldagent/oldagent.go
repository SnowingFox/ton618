// Package oldagent stops the agent of a turn that a server restart cut, on the server's own computer.
//
// An agent outlives a server that is killed: Claude Code goes on with its turn, tool calls included.
// It must be gone before its thread goes on, or two agents work in one folder.
package oldagent

import (
	"errors"
	"fmt"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"time"
)

// Agent says which process a turn's agent is.
type Agent struct {
	TurnID  string    // random, and only in the database of the server that started it
	APIURL  string    // the server's address, as its agents get it
	Command string    // claude, codex or opencode
	Since   time.Time // when the turn began
}

// process is one process of this user. env is nil when it can't be read.
type process struct {
	pid, parent, group, session int
	started                     time.Time
	args, env                   []string
}

// clockSlack is how much earlier than its turn a process may seem to start: Linux counts in ticks.
const clockSlack = 2 * time.Second

// Stop ends the turn's agent if it still runs, and returns nil only when it is surely gone. It signals
// one process, never a group: what the agent started for itself (a server, a database) stays.
func Stop(a Agent, grace time.Duration) error {
	if a.TurnID == "" || a.APIURL == "" || a.Command == "" {
		return errors.New("not enough is known about the agent")
	}
	found, err := find(a)
	if err != nil {
		return err
	}
	for _, p := range found {
		if err := stop(a, p, grace); err != nil {
			return err
		}
	}
	return nil
}

func find(a Agent) ([]process, error) {
	all, err := processes()
	if err != nil {
		return nil, fmt.Errorf("list processes: %w", err)
	}
	return match(a, all)
}

// match picks the turn's agent, or says why it can't be sure.
func match(a Agent, all []process) ([]process, error) {
	ofTurn, servers := map[int]bool{}, map[int]bool{}
	for _, p := range all {
		if value(p.env, "TON618_TURN_ID") == a.TurnID {
			ofTurn[p.pid] = true
		}
		servers[p.pid] = len(p.args) > 0 && strings.HasPrefix(filepath.Base(p.args[0]), "ton618-server")
	}
	var found []process
	for _, p := range all {
		// The server starts an agent as the leader of a group in its own session. What an agent starts
		// has that agent as its parent, or belongs to its group, or has a session of its own.
		if p.pid != p.group || p.pid == p.session || ofTurn[p.parent] || !(ofTurn[p.pid] || p.runs(a.Command)) {
			continue
		}
		switch {
		case !p.runs(a.Command):
			return nil, fmt.Errorf("process %d of that turn still runs, and it isn't %s", p.pid, a.Command)
		case p.env == nil:
			if p.orphan() && !p.started.Before(a.Since.Add(-clockSlack)) {
				return nil, fmt.Errorf("can't tell whose %s process %d is", a.Command, p.pid)
			}
		case !ofTurn[p.pid]:
		case servers[p.parent]:
			return nil, fmt.Errorf("the server of process %d still runs", p.pid)
		case value(p.env, "TON618_API_URL") != a.APIURL:
			return nil, fmt.Errorf("process %d belongs to another server", p.pid)
		case p.started.Before(a.Since.Add(-clockSlack)):
			return nil, fmt.Errorf("process %d is older than the turn", p.pid)
		default:
			found = append(found, p)
		}
	}
	return found, nil
}

// orphan reports whether the process may have lost its parent. On Linux another process than the first
// can take it over, so there it always may.
func (p process) orphan() bool { return p.parent == 1 || runtime.GOOS == "linux" }

// runs reports whether the process is this command, also when an interpreter runs it.
func (p process) runs(command string) bool {
	for _, arg := range p.args[:min(2, len(p.args))] {
		if name := filepath.Base(arg); strings.TrimSuffix(strings.TrimSuffix(name, ".js"), ".exe") == command {
			return true
		}
	}
	return false
}

func value(env []string, key string) string {
	for _, kv := range env {
		if k, v, ok := strings.Cut(kv, "="); ok && k == key {
			return v
		}
	}
	return ""
}

func stop(a Agent, p process, grace time.Duration) error {
	for _, step := range []struct {
		signal syscall.Signal
		wait   time.Duration
	}{{syscall.SIGTERM, grace}, {syscall.SIGKILL, 2 * time.Second}} {
		// Looked at again right before the signal: the number may belong to another process by now.
		now, ok := lookup(p.pid)
		if !ok || !now.started.Equal(p.started) {
			return nil
		}
		if value(now.env, "TON618_TURN_ID") != a.TurnID {
			return fmt.Errorf("process %d changed", p.pid)
		}
		if err := syscall.Kill(p.pid, step.signal); err != nil && !errors.Is(err, syscall.ESRCH) {
			return fmt.Errorf("stop process %d: %w", p.pid, err)
		}
		for deadline := time.Now().Add(step.wait); time.Now().Before(deadline); time.Sleep(25 * time.Millisecond) {
			if now, ok := lookup(p.pid); !ok || !now.started.Equal(p.started) {
				return nil
			}
		}
	}
	return fmt.Errorf("process %d does not stop", p.pid)
}
