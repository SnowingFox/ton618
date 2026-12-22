//go:build darwin || linux

package oldagent

import (
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/google/uuid"
)

// The test binary plays the agent: a process named claude that goes on when its server is gone.
const playEnv = "TON618_TEST_PLAY_AGENT"

func TestMain(m *testing.M) {
	switch os.Getenv(playEnv) {
	case "":
		os.Exit(m.Run())
	case "stubborn":
		signal.Ignore(syscall.SIGTERM)
	}
	_ = os.WriteFile(os.Getenv("TON618_TEST_READY"), nil, 0o600)
	time.Sleep(time.Minute)
}

const api = "http://127.0.0.1:18618"

type played struct {
	cmd  *exec.Cmd
	done chan struct{}
}

func (p played) gone() bool {
	select {
	case <-p.done:
		return true
	default:
		return false
	}
}

// play starts a process called name with this environment. It leads a group, as an agent does.
func play(t *testing.T, name string, attr *syscall.SysProcAttr, how string, env ...string) played {
	t.Helper()
	dir := t.TempDir()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, name)
	if err := os.Symlink(exe, path); err != nil {
		t.Fatal(err)
	}
	ready := filepath.Join(dir, "ready")
	p := played{cmd: exec.Command(path), done: make(chan struct{})}
	p.cmd.Env = append(env, playEnv+"="+how, "TON618_TEST_READY="+ready)
	p.cmd.SysProcAttr = attr
	if err := p.cmd.Start(); err != nil {
		t.Fatal(err)
	}
	go func() { _ = p.cmd.Wait(); close(p.done) }()
	t.Cleanup(func() { _ = p.cmd.Process.Kill(); <-p.done })
	for deadline := time.Now().Add(20 * time.Second); ; time.Sleep(5 * time.Millisecond) {
		if _, err := os.Stat(ready); err == nil {
			return p
		}
		if time.Now().After(deadline) {
			t.Fatal("the process did not start")
		}
	}
}

var ownGroup = &syscall.SysProcAttr{Setpgid: true}

func turnEnv(turn, url string) []string {
	return []string{"TON618_TURN_ID=" + turn, "TON618_API_URL=" + url}
}

func cut(turn string) Agent {
	return Agent{TurnID: turn, APIURL: api, Command: "claude", Since: time.Now().Add(-5 * time.Second)}
}

func TestStopEndsOnlyTheAgentOfTheTurn(t *testing.T) {
	turn, other := uuid.NewString(), uuid.NewString()
	agent := play(t, "claude", ownGroup, "agent", turnEnv(turn, api)...)
	neighbour := play(t, "claude", ownGroup, "agent", turnEnv(other, api)...)
	own := play(t, "claude", ownGroup, "agent", "HOME=/nowhere") // the person's own, without a turn
	server := play(t, "postgres", &syscall.SysProcAttr{Setsid: true}, "agent", turnEnv(turn, api)...)

	if err := Stop(cut(turn), 5*time.Second); err != nil {
		t.Fatal(err)
	}
	if !agent.gone() {
		t.Error("the agent of the turn still runs")
	}
	for what, p := range map[string]played{
		"the agent of another turn": neighbour, "the person's own agent": own,
		"a server the agent started": server,
	} {
		if p.gone() {
			t.Errorf("%s was stopped", what)
		}
	}
	if err := Stop(cut(turn), time.Second); err != nil {
		t.Errorf("nothing left to stop: %v", err)
	}
}

func TestStopKillsAnAgentThatIgnoresTheSignal(t *testing.T) {
	turn := uuid.NewString()
	agent := play(t, "claude", ownGroup, "stubborn", turnEnv(turn, api)...)
	if err := Stop(cut(turn), 200*time.Millisecond); err != nil {
		t.Fatal(err)
	}
	if !agent.gone() {
		t.Fatal("the agent still runs")
	}
}

// When it is not certain, nothing is stopped and the caller learns that the agent may still run.
func TestStopLeavesWhatItIsNotSureOf(t *testing.T) {
	turn := uuid.NewString()
	agent := play(t, "claude", ownGroup, "agent", turnEnv(turn, "http://127.0.0.1:18619")...)
	if err := Stop(cut(turn), time.Second); err == nil || !strings.Contains(err.Error(), "another server") {
		t.Errorf("another server's address: %v", err)
	}
	late := cut(turn)
	late.APIURL, late.Since = "http://127.0.0.1:18619", time.Now().Add(time.Hour)
	if err := Stop(late, time.Second); err == nil || !strings.Contains(err.Error(), "older than the turn") {
		t.Errorf("a process from before the turn: %v", err)
	}
	if err := Stop(Agent{TurnID: turn}, time.Second); err == nil {
		t.Error("stopped without knowing the server")
	}
	if agent.gone() {
		t.Fatal("it was stopped")
	}
}

func TestMatchIsSureOrSaysSo(t *testing.T) {
	a := cut("t")
	agent := process{pid: 10, parent: 1, group: 10, session: 1, started: time.Now(), args: []string{"claude"}, env: turnEnv("t", api)}
	hidden, before := agent, agent
	hidden.env = nil
	before.env, before.started = nil, a.Since.Add(-time.Hour)
	owned := agent
	owned.parent = 5
	server := process{pid: 5, parent: 1, group: 5, session: 1, started: time.Now(), args: []string{"/opt/bin/ton618-server"}, env: []string{"HOME=/"}}
	child := agent
	child.pid, child.parent, child.group = 11, 10, 11
	other := agent
	other.args = []string{"something"}
	for _, tc := range []struct {
		name  string
		all   []process
		found int
		says  string
	}{
		{"the agent", []process{agent}, 1, ""},
		{"an agent and one it started", []process{agent, child}, 1, ""},
		{"a process whose environment is hidden", []process{hidden}, 0, "can't tell"},
		{"a hidden one from before the turn", []process{before}, 0, ""},
		{"another process of the turn that nobody owns", []process{other}, 0, "isn't claude"},
		{"an agent whose server still runs", []process{server, owned}, 0, "still runs"},
	} {
		found, err := match(a, tc.all)
		if len(found) != tc.found || (err == nil) != (tc.says == "") || (err != nil && !strings.Contains(err.Error(), tc.says)) {
			t.Errorf("%s: %d found, %v", tc.name, len(found), err)
		}
	}
}

func TestRunsKnowsScriptsAndPrograms(t *testing.T) {
	for _, tc := range []struct {
		args []string
		want bool
	}{
		{[]string{"claude", "-p"}, true},
		{[]string{"/opt/bin/codex", "app-server"}, true},
		{[]string{"node", "/usr/lib/codex/bin/codex.js", "app-server"}, true},
		{[]string{"codex-code-mode-host"}, false},
		{[]string{"zsh", "-c", "claude"}, false},
		{nil, false},
	} {
		if got := (process{args: tc.args}).runs("claude") || (process{args: tc.args}).runs("codex"); got != tc.want {
			t.Errorf("%q: %v", tc.args, got)
		}
	}
}
