package turn_test

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/harness"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/target"
	"github.com/SnowingFox/ton618/server/internal/turn"
)

// diskNode runs every computer in a folder of its own, with real shell commands.
type diskNode struct {
	stubNodeRuntime
	dir map[string]string
}

func (n *diskNode) Target(cfg protocol.ExecutionTarget) (target.ExecutionTarget, error) {
	return target.NewLocalTarget(n.dir[cfg.ID], "", nil), nil
}

// travelEnv is a thread that goes between agents, computers and folders. Like Claude Code and Codex, its agents keep one file per
// session, read it when they resume and write behind it.
type travelEnv struct {
	*holdEnv
	c     *turn.Coordinator
	th    protocol.Thread
	disks *diskNode
	knows string // all that the last agent had: its session file and its prompt
	sent  int
}

var inFolderName = regexp.MustCompile(`[^A-Za-z0-9-]`)

func sessionPath(h protocol.HarnessID, r harness.TurnRequest, sid string) string {
	if h == protocol.HarnessCodex {
		return filepath.Join(r.ExtraEnv["CODEX_HOME"], "sessions", "2026", "rollout-1-"+sid+".jsonl")
	}
	own := filepath.Join(r.ExtraEnv["CLAUDE_CONFIG_DIR"], "projects", inFolderName.ReplaceAllString(r.Cwd, "-"), sid+".jsonl")
	if _, err := os.Stat(own); err != nil { // Claude Code goes on in the file of another folder, if there is exactly one, and writes there
		if found, _ := filepath.Glob(filepath.Join(r.ExtraEnv["CLAUDE_CONFIG_DIR"], "projects", "*", sid+".jsonl")); len(found) == 1 {
			return found[0]
		}
	}
	return own
}

func newTravelEnv(t *testing.T) *travelEnv {
	e := &travelEnv{holdEnv: newHoldEnv(t), disks: &diskNode{dir: map[string]string{}}}
	e.th = e.thread(false)
	reg := harness.NewRegistry(nil)
	for _, h := range []protocol.HarnessID{protocol.HarnessClaudeCode, protocol.HarnessCodex} {
		reg.Register(&fakeRunner{id: h, run: func(_ context.Context, r harness.TurnRequest, cb harness.Callbacks) (*harness.TurnOutcome, error) {
			sid, had := r.ProviderSessionID, ""
			if sid == "" {
				sid = uuid.NewString()
			} else if raw, err := os.ReadFile(sessionPath(h, r, sid)); err != nil {
				return &harness.TurnOutcome{ErrorCode: "x", ErrorMessage: "No conversation found with session ID: " + sid}, nil
			} else {
				had = string(raw)
			}
			e.knows = had + r.Prompt
			path := sessionPath(h, r, sid)
			if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
				return nil, err
			}
			file, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
			if err != nil {
				return nil, err
			}
			_, _ = file.WriteString(r.Prompt + "\n")
			_ = file.Close()
			cb.OnSessionID(sid)
			cb.OnEvent(protocol.StreamEvent{Type: "text_delta", TurnID: r.TurnID, Delta: "ok"})
			cb.OnEvent(protocol.StreamEvent{Type: "turn_usage", TurnID: r.TurnID, Usage: &protocol.TurnUsage{InputTokens: 1, TotalTokens: 1},
				UsageSnapshot: &protocol.UsageSnapshot{SessionID: sid, Models: map[string]protocol.UsageCounters{"m": {Input: 1}}}})
			return &harness.TurnOutcome{SessionID: sid, FinalText: "ok"}, nil
		}})
	}
	e.c = turn.NewCoordinator(e.store, stubNodeResolver{rt: e.disks}, reg, &captureBroadcaster{}, nil)
	t.Cleanup(func() { e.stop(e.c) })
	return e
}

func (e *travelEnv) computer(name string) string {
	e.t.Helper()
	dir := e.t.TempDir()
	tg, err := e.store.CreateTarget(context.Background(), protocol.ExecutionTarget{WorkspaceID: e.ws, NodeID: db.DefaultLocalNodeID, Name: name, Kind: protocol.TargetKindLocal,
		Status: protocol.TargetStatusOnline, Env: map[string]string{"CLAUDE_CONFIG_DIR": filepath.Join(dir, "claude"), "CODEX_HOME": filepath.Join(dir, "codex")}})
	if err != nil {
		e.t.Fatal(err)
	}
	e.disks.dir[tg.ID] = dir
	return tg.ID
}

// says sends the next message with agent h in a folder of a computer. After it, the agent has to know every message once.
func (e *travelEnv) says(h protocol.HarnessID, computer, folder string) {
	e.t.Helper()
	ctx := context.Background()
	th, err := e.store.GetThread(ctx, e.th.ID)
	if err != nil {
		e.t.Fatal(err)
	}
	cwd := filepath.Join(e.disks.dir[computer], folder)
	if err := os.MkdirAll(cwd, 0o755); err != nil {
		e.t.Fatal(err)
	}
	if th.TargetID != computer { // as handlers_threads_update.go does it
		th.HarnessSessionID, th.ResumeSessionAt = "", ""
	}
	th.TargetID, th.Cwd = computer, cwd
	if _, err := e.store.UpdateThread(ctx, th); err != nil {
		e.t.Fatal(err)
	}
	e.sent++
	if _, err := e.c.StartTurn(ctx, e.th.ID, turn.StartTurnInput{Message: fmt.Sprintf("MSG-%d.", e.sent), Harness: h, UserID: db.DefaultUserID}); err != nil {
		e.t.Fatal(err)
	}
	if err := e.c.WaitThreadIdle(ctx, e.th.ID); err != nil {
		e.t.Fatal(err)
	}
	for i := 1; i <= e.sent; i++ {
		if n := strings.Count(e.knows, fmt.Sprintf("MSG-%d.", i)); n != 1 {
			e.t.Fatalf("in turn %d the agent has message %d %d times: %q", e.sent, i, n, e.knows)
		}
	}
}

// Wherever the thread was before, an agent knows every message, and each once. A computer that it comes back to still has the
// session file from back then.
func TestAnAgentKnowsEveryMessageWhereverTheThreadWas(t *testing.T) {
	const claude, codex = protocol.HarnessClaudeCode, protocol.HarnessCodex
	type step struct {
		h      protocol.HarnessID
		on     string
		folder string
	}
	for name, steps := range map[string][]step{
		"claude there and back":               {{claude, "A", "w"}, {claude, "B", "w"}, {claude, "A", "w"}, {claude, "B", "w"}, {claude, "A", "w"}},
		"codex there and back":                {{codex, "A", "w"}, {codex, "B", "w"}, {codex, "A", "w"}, {codex, "B", "w"}, {codex, "A", "w"}},
		"back after another agent there":      {{claude, "A", "w"}, {claude, "B", "w"}, {codex, "B", "w"}, {claude, "A", "w"}, {claude, "A", "w"}},
		"back after another agent here":       {{claude, "A", "w"}, {claude, "B", "w"}, {codex, "A", "w"}, {claude, "A", "w"}, {codex, "B", "w"}},
		"both agents, both computers":         {{claude, "A", "w"}, {codex, "B", "w"}, {claude, "B", "w"}, {codex, "A", "w"}, {claude, "A", "w"}, {codex, "B", "w"}},
		"two folders, first one first":        {{claude, "A", "a"}, {codex, "A", "z"}, {claude, "A", "z"}, {codex, "A", "a"}, {claude, "A", "a"}, {codex, "A", "z"}, {claude, "A", "z"}},
		"two folders, last one first":         {{claude, "A", "z"}, {codex, "A", "a"}, {claude, "A", "a"}, {codex, "A", "z"}, {claude, "A", "z"}, {codex, "A", "a"}, {claude, "A", "a"}},
		"a folder and a computer in between":  {{claude, "A", "a"}, {codex, "A", "a"}, {claude, "A", "z"}, {claude, "B", "a"}, {codex, "B", "a"}, {claude, "A", "a"}, {claude, "A", "a"}},
		"claude goes back to a folder":        {{claude, "A", "a"}, {codex, "A", "a"}, {claude, "A", "z"}, {claude, "A", "a"}, {claude, "A", "z"}, {claude, "A", "a"}},
		"claude goes on in a third folder":    {{claude, "A", "a"}, {claude, "B", "z"}, {claude, "A", "z"}, {claude, "A", "m"}, {claude, "B", "m"}, {claude, "A", "m"}},
		"claude goes on in another folder":    {{claude, "A", "a"}, {claude, "A", "z"}, {claude, "A", "a"}, {claude, "B", "z"}, {claude, "A", "z"}},
		"the same folder of the same machine": {{claude, "A", "w"}, {codex, "A", "w"}, {claude, "A", "w"}, {codex, "A", "w"}, {claude, "A", "w"}},
	} {
		t.Run(name, func(t *testing.T) {
			e := newTravelEnv(t)
			on := map[string]string{"A": e.computer("A"), "B": e.computer("B")}
			for _, s := range steps {
				e.says(s.h, on[s.on], s.folder)
			}
		})
	}
}

// A Mac takes the folder W for w, and the thread has what somebody typed. Back there, its agent goes on in its own session.
func TestAFolderTypedInOtherLetters(t *testing.T) {
	const claude = protocol.HarnessClaudeCode
	for name, there := range map[string]string{"another computer in between": "B", "another folder in between": "A"} {
		t.Run(name, func(t *testing.T) {
			e := newTravelEnv(t)
			on := map[string]string{"A": e.computer("A"), "B": e.computer("B")}
			session := ""
			for i, s := range [][2]string{{"A", "w"}, {there, "x"}, {"A", "W"}, {there, "x"}, {"A", "W"}} {
				e.says(claude, on[s[0]], s[1])
				th, err := e.store.GetThread(context.Background(), e.th.ID)
				if err != nil || th.HarnessSessionID == "" || i > 0 && th.HarnessSessionID != session {
					t.Fatalf("turn %d: session %q after %q, %v", i+1, th.HarnessSessionID, session, err)
				}
				session = th.HarnessSessionID
			}
		})
	}
}

// Somebody has worked in the old file outside of ton618. It stays, and the agent gets the conversation from the log.
func TestAnOwnSessionIsNotPutOverAnotherOne(t *testing.T) {
	e := newTravelEnv(t)
	ctx := context.Background()
	a, b := e.computer("A"), e.computer("B")
	e.says(protocol.HarnessClaudeCode, a, "w")
	s, err := e.store.AgentSession(ctx, e.th.ID, protocol.HarnessClaudeCode)
	if err != nil || s == nil {
		t.Fatalf("%+v, %v", s, err)
	}
	old := filepath.Join(s.ConfigDir, "projects", inFolderName.ReplaceAllString(s.Cwd, "-"), s.SessionID+".jsonl")
	e.says(protocol.HarnessClaudeCode, b, "w")
	raw, err := os.ReadFile(old)
	if err != nil {
		t.Fatal(err)
	}
	raw = append(raw, "written by hand\n"...)
	if err := os.WriteFile(old, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	e.says(protocol.HarnessClaudeCode, a, "w")
	if got, _ := os.ReadFile(old); string(got) != string(raw) || strings.Contains(e.knows, "written by hand") {
		t.Fatalf("the file has %q, the agent knows %q", got, e.knows)
	}
}

// Deleted while the copy of its session is made, a thread leaves none.
func TestNoCopyOfAThreadThatIsGone(t *testing.T) {
	e := newTravelEnv(t)
	if err := e.store.SessionCopied(context.Background(), "gone", protocol.HarnessClaudeCode, "k"); err == nil {
		t.Fatal("nobody is told that the thread is gone")
	}
}
