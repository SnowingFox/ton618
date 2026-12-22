package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// playClaude is the test binary as Claude Code: it goes on with its turn when its server is gone, as
// the real one does. A turn that goes on after a restart ends at once; any other works for a minute.
func playClaude() {
	if !slices.Contains(os.Args, "-p") {
		fmt.Println("2.0.0 (Claude Code)")
		return
	}
	log := filepath.Join(os.Getenv("HOME"), "agents.log")
	note := func(what string) {
		f, err := os.OpenFile(log, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
		if err == nil {
			_, _ = fmt.Fprintf(f, "%d %d %s %s\n", time.Now().UnixMilli(), os.Getpid(), os.Getenv("TON618_THREAD_ID"), what)
			_ = f.Close()
		}
	}
	say := func(v map[string]any) {
		v["session_id"] = "s1"
		b, _ := json.Marshal(v)
		_, _ = os.Stdout.Write(append(b, '\n')) // to a server that is gone: an error, and nothing else
	}
	in := bufio.NewScanner(os.Stdin)
	in.Buffer(nil, 1<<20)
	for in.Scan() {
		var m struct {
			Type      string `json:"type"`
			UUID      string `json:"uuid"`
			RequestID string `json:"request_id"`
		}
		if json.Unmarshal(in.Bytes(), &m) != nil {
			continue
		}
		if m.Type == "control_request" {
			say(map[string]any{"type": "control_response", "response": map[string]any{"subtype": "success", "request_id": m.RequestID, "response": map[string]any{}}})
		}
		if m.Type != "user" {
			continue
		}
		goesOn := strings.Contains(in.Text(), "[server restart]")
		note(map[bool]string{true: "goes-on", false: "starts"}[goesOn])
		say(map[string]any{"type": "user", "uuid": m.UUID, "isReplay": true, "message": map[string]any{"role": "user", "content": "x"}})
		event := func(e map[string]any) { say(map[string]any{"type": "stream_event", "event": e}) }
		event(map[string]any{"type": "content_block_start", "index": 0, "content_block": map[string]any{"type": "text", "text": ""}})
		event(map[string]any{"type": "content_block_delta", "index": 0, "delta": map[string]any{"type": "text_delta", "text": "working "}})
		if !goesOn {
			for range 1200 {
				note("works")
				time.Sleep(50 * time.Millisecond)
			}
		}
		event(map[string]any{"type": "content_block_stop", "index": 0})
		say(map[string]any{"type": "result", "subtype": "success", "is_error": false, "result": "done"})
		return
	}
}

type agentNote struct {
	at     int64
	pid    int
	thread string
	what   string
}

// agentServer is a server with its own database, home folder and agents.
type agentServer struct {
	*serverRig
	addr  string
	proc  *serverProcess
	db    *db.DB
	route string
}

func newAgentServer(t *testing.T, env ...string) *agentServer {
	t.Helper()
	a := &agentServer{serverRig: newServerRig(t), addr: freeAddr(t)}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	bin := filepath.Join(a.home, ".local", "bin")
	if err := os.MkdirAll(bin, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(exe, filepath.Join(bin, "claude")); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { // agents that outlived their server: only the ones in this server's own log
		for _, n := range a.agents() {
			if n.what != "works" && syscall.Kill(n.pid, 0) == nil && slices.ContainsFunc(a.agents(), func(w agentNote) bool { return w.pid == n.pid && time.Now().UnixMilli()-w.at < 1000 }) {
				_ = syscall.Kill(n.pid, syscall.SIGKILL)
			}
		}
	})
	a.up(env...)
	a.db = a.store()
	var route struct {
		ID string `json:"id"`
	}
	a.call("POST", "/api/providers", map[string]any{"name": "Stand-in", "kind": "anthropic", "routeKind": "byok", "scope": "workspace",
		"baseUrl": "http://127.0.0.1:9", "wireApi": "anthropic", "apiKey": "x", "models": []string{"claude-x"}}, &route)
	a.route = route.ID
	return a
}

func (a *agentServer) up(env ...string) {
	a.t.Helper()
	a.proc = a.startWith(append([]string{"TON618_EMBEDDED_LOCAL_NODE=true"}, env...), a.addr, a.dsn)
	a.proc.serves()
}

func (a *agentServer) call(method, path string, body, out any) {
	a.t.Helper()
	raw, _ := json.Marshal(body)
	req, err := http.NewRequest(method, "http://"+a.addr+path, bytes.NewReader(raw))
	if err != nil {
		a.t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		a.t.Fatal(err)
	}
	defer func() { _ = res.Body.Close() }()
	answer, _ := io.ReadAll(res.Body)
	if res.StatusCode >= 300 {
		a.t.Fatalf("%s %s: %s %s", method, path, res.Status, answer)
	}
	if out != nil {
		if err := json.Unmarshal(answer, out); err != nil {
			a.t.Fatal(err)
		}
	}
}

// work starts a thread whose agent works, and returns the thread and the agent's pid.
func (a *agentServer) work() (thread string, pid int) {
	a.t.Helper()
	th, err := a.db.CreateThread(context.Background(), protocol.Thread{WorkspaceID: db.DefaultWorkspaceID, TargetID: db.DefaultLocalTargetID, Cwd: a.home,
		Title: "work", TitleSource: "user", Harness: protocol.HarnessClaudeCode, ModelKey: "claude-x", RouteID: a.route, CreatedByUserID: db.DefaultUserID})
	if err != nil {
		a.t.Fatal(err)
	}
	a.call("POST", "/api/threads/"+th.ID+"/turns", map[string]any{"message": "build it"}, nil)
	waitFor(a.t, "the agent to work", func() bool { pid = a.working(th.ID); return pid != 0 })
	return th.ID, pid
}

func (a *agentServer) agents() (notes []agentNote) {
	raw, _ := os.ReadFile(filepath.Join(a.home, "agents.log"))
	for _, line := range strings.Split(string(raw), "\n") {
		if f := strings.Fields(line); len(f) == 4 {
			at, _ := strconv.ParseInt(f[0], 10, 64)
			pid, _ := strconv.Atoi(f[1])
			notes = append(notes, agentNote{at, pid, f[2], f[3]})
		}
	}
	return notes
}

// working is the pid of the thread's agent that worked in the last moment, 0 for none.
func (a *agentServer) working(thread string) int {
	for _, n := range slices.Backward(a.agents()) {
		if n.thread == thread && n.what == "works" && time.Now().UnixMilli()-n.at < 500 {
			return n.pid
		}
	}
	return 0
}

// wentOn returns the thread's turns that a restart continued, once they have ended.
func (a *agentServer) wentOn(thread string) (done []protocol.TurnRecord) {
	turns, err := a.db.ListTurns(context.Background(), thread)
	if err != nil {
		a.t.Fatal(err)
	}
	for _, tr := range turns {
		if tr.Source != nil && tr.Source.Kind == protocol.MessageSourceRestart && tr.Status != protocol.TurnStatusRunning {
			done = append(done, tr)
		}
	}
	return done
}

// Two servers on one computer. One is killed and starts again: its thread goes on after its old agent
// is gone, and the other server's agent never notices.
func TestKilledServersThreadGoesOnAndNobodyElsesIsTouched(t *testing.T) {
	t.Parallel()
	a, b := newAgentServer(t), newAgentServer(t)
	thread, old := a.work()
	other, neighbour := b.work()

	a.proc.kill()
	time.Sleep(time.Second)
	if a.working(thread) != old {
		t.Fatal("the agent ended with its server: this proves nothing")
	}
	a.up()
	waitFor(t, "the thread to go on", func() bool { return len(a.wentOn(thread)) == 1 })
	if tr := a.wentOn(thread)[0]; tr.Status != protocol.TurnStatusCompleted || !strings.Contains(tr.UserMessage, "cut in the middle") {
		t.Errorf("the next turn is %s %s:\n%s", tr.Status, tr.ErrorMessage, tr.UserMessage)
	}
	var lastOld, firstNew int64
	for _, n := range a.agents() {
		if n.thread == thread && n.pid == old {
			lastOld = n.at
		}
		if n.thread == thread && n.what == "goes-on" && firstNew == 0 {
			firstNew = n.at
		}
	}
	if firstNew <= lastOld {
		t.Errorf("two agents worked at the same time: the old one until %d, the new one from %d", lastOld, firstNew)
	}
	if got := b.working(other); got != neighbour {
		t.Errorf("the other server's agent is %d, want %d", got, neighbour)
	}
	if out := b.proc.output(); strings.Contains(out, "restart:") {
		t.Errorf("the other server did something:\n%s", out)
	}
}

func TestPlannedRestartGoesOn(t *testing.T) {
	t.Parallel()
	a := newAgentServer(t)
	thread, _ := a.work()
	a.proc.stop()
	if a.working(thread) != 0 {
		time.Sleep(600 * time.Millisecond)
		if a.working(thread) != 0 {
			t.Fatal("the agent outlived a planned stop")
		}
	}
	a.up()
	waitFor(t, "the thread to go on", func() bool { return len(a.wentOn(thread)) == 1 })
	a.proc.stop()
	a.up()
	time.Sleep(3 * time.Second)
	if n := len(a.wentOn(thread)); n != 1 {
		t.Fatalf("a restart with nothing running went on %d times", n)
	}
}

func TestNothingGoesOnWhenSwitchedOff(t *testing.T) {
	t.Parallel()
	a := newAgentServer(t)
	thread, old := a.work()
	a.proc.kill()
	a.up("TON618_CONTINUE_AFTER_RESTART=off")
	time.Sleep(4 * time.Second)
	if n := len(a.wentOn(thread)); n != 0 || a.working(thread) != old {
		t.Fatalf("%d turns went on, the old agent is %d, want %d", n, a.working(thread), old)
	}
}

// A person stops the thread while its next turn waits.
func TestStopAfterARestart(t *testing.T) {
	t.Parallel()
	a := newAgentServer(t)
	thread, _ := a.work()
	a.call("POST", "/api/admin/turn-hold", map[string]any{"minutes": 5}, nil)
	a.proc.kill()
	a.up()
	time.Sleep(3 * time.Second)
	if n := len(a.wentOn(thread)); n != 0 {
		t.Fatal("it went on although new turns are held")
	}
	a.call("POST", "/api/threads/"+thread+"/cancel", map[string]any{}, nil)
	a.call("POST", "/api/admin/turn-hold/resume", map[string]any{}, nil)
	time.Sleep(8 * time.Second)
	if n := len(a.wentOn(thread)); n != 0 {
		t.Fatal("it went on although it was stopped")
	}
}

// A hot reload does not cut turns, so nothing has to go on.
func TestReloadLeavesTheRunningTurnAlone(t *testing.T) {
	t.Parallel()
	a := newAgentServer(t)
	thread, pid := a.work()
	a.proc.reload()
	time.Sleep(4 * time.Second)
	if a.working(thread) != pid || len(a.wentOn(thread)) != 0 {
		t.Fatalf("agent %d, want %d; went on %d times", a.working(thread), pid, len(a.wentOn(thread)))
	}
	if out := a.proc.output(); strings.Contains(out, "go on by themselves") {
		t.Fatalf("a reload planned something:\n%s", out)
	}
}
