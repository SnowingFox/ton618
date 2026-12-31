package turn_test

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/SnowingFox/ton618/server/internal/blobstore"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/harness"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/turn"
)

// agentsEnv is a thread in which two agents work by turns. Each keeps a session of its own.
type agentsEnv struct {
	*holdEnv
	c    *turn.Coordinator
	th   protocol.Thread
	reqs chan harness.TurnRequest
	gone map[string]bool // sessions that their agent doesn't find
}

func newAgentsEnv(t *testing.T) *agentsEnv {
	e := &agentsEnv{holdEnv: newHoldEnv(t), reqs: make(chan harness.TurnRequest, 8), gone: map[string]bool{}}
	e.th = e.thread(false)
	reg := harness.NewRegistry(nil)
	for _, h := range []protocol.HarnessID{protocol.HarnessClaudeCode, protocol.HarnessCodex} {
		reg.Register(&fakeRunner{id: h, run: func(_ context.Context, r harness.TurnRequest, cb harness.Callbacks) (*harness.TurnOutcome, error) {
			e.reqs <- r
			if e.gone[r.ProviderSessionID] {
				return &harness.TurnOutcome{ErrorCode: "x", ErrorMessage: "No conversation found with session ID: " + r.ProviderSessionID}, nil
			}
			sid := r.ProviderSessionID
			if sid == "" {
				sid = "own-session-of-" + string(h)
			}
			cb.OnSessionID(sid)
			cb.OnPromptTaken()
			cb.OnEvent(protocol.StreamEvent{Type: "text_delta", TurnID: r.TurnID, Delta: "done by " + string(h)})
			cb.OnEvent(protocol.StreamEvent{Type: "turn_usage", TurnID: r.TurnID, Usage: &protocol.TurnUsage{InputTokens: 1, TotalTokens: 1},
				UsageSnapshot: &protocol.UsageSnapshot{SessionID: sid, Models: map[string]protocol.UsageCounters{"m": {Input: 1}}}})
			return &harness.TurnOutcome{SessionID: sid, FinalText: "done"}, nil
		}})
	}
	e.c = turn.NewCoordinator(e.store, stubNodeResolver{rt: &stubNodeRuntime{tgt: &stubTarget{}}}, reg, &captureBroadcaster{}, nil)
	t.Cleanup(func() { e.stop(e.c) })
	return e
}

func (e *agentsEnv) says(h protocol.HarnessID, text string) harness.TurnRequest {
	e.t.Helper()
	ctx := context.Background()
	if _, err := e.c.StartTurn(ctx, e.th.ID, turn.StartTurnInput{Message: text, Harness: h, UserID: db.DefaultUserID}); err != nil {
		e.t.Fatal(err)
	}
	r := <-e.reqs
	if err := e.c.WaitThreadIdle(ctx, e.th.ID); err != nil {
		e.t.Fatal(err)
	}
	return r
}

// Back with an agent, the thread goes on in that one's own session, which only misses the turns in between.
func TestBackWithAnAgentTheThreadGoesOnInItsSession(t *testing.T) {
	e := newAgentsEnv(t)
	e.says(protocol.HarnessClaudeCode, "first-question")
	if r := e.says(protocol.HarnessCodex, "second-question"); r.ProviderSessionID != "" || !strings.Contains(r.Prompt, "first-question") {
		t.Fatalf("another agent starts with the conversation: %q in %q", r.Prompt, r.ProviderSessionID)
	}
	r := e.says(protocol.HarnessClaudeCode, "third-question")
	if r.ProviderSessionID != "own-session-of-claude-code" || r.UsageBaseline == nil || r.UsageBaseline.SessionID != r.ProviderSessionID {
		t.Fatalf("resumed %q with %+v", r.ProviderSessionID, r.UsageBaseline)
	}
	if strings.Contains(r.Prompt, "first-question") || !strings.Contains(r.Prompt, "second-question") || !strings.Contains(r.Prompt, "done by codex") || !strings.HasSuffix(r.Prompt, "third-question") {
		t.Fatalf("told %q", r.Prompt)
	}
	// It has read that now. Nothing was missed since.
	if r := e.says(protocol.HarnessClaudeCode, "fourth-question"); r.Prompt != "fourth-question" || r.ProviderSessionID != "own-session-of-claude-code" {
		t.Fatalf("told %q in %q", r.Prompt, r.ProviderSessionID)
	}
	if r := e.says(protocol.HarnessCodex, "fifth-question"); r.ProviderSessionID != "own-session-of-codex" || strings.Contains(r.Prompt, "second-question") ||
		!strings.Contains(r.Prompt, "third-question") || !strings.Contains(r.Prompt, "fourth-question") {
		t.Fatalf("told %q in %q", r.Prompt, r.ProviderSessionID)
	}
}

// When its session is gone, the agent gets the whole conversation, and no turn twice.
func TestAnOwnSessionThatIsGone(t *testing.T) {
	e := newAgentsEnv(t)
	e.says(protocol.HarnessClaudeCode, "first-question")
	e.says(protocol.HarnessCodex, "second-question")
	e.gone["own-session-of-claude-code"] = true
	e.says(protocol.HarnessClaudeCode, "third-question")
	r := <-e.reqs
	if r.ProviderSessionID != "" || strings.Count(r.Prompt, "first-question") != 1 || strings.Count(r.Prompt, "second-question") != 1 || !strings.HasSuffix(r.Prompt, "third-question") {
		t.Fatalf("told %q in %q", r.Prompt, r.ProviderSessionID)
	}
}

// After a rewind behind its last turn, the session holds something that was taken back.
func TestAnOwnSessionThatHoldsATurnTakenBack(t *testing.T) {
	e := newAgentsEnv(t)
	ctx := context.Background()
	e.says(protocol.HarnessClaudeCode, "first-question")
	e.says(protocol.HarnessClaudeCode, "taken-back")
	turns, err := e.store.ListTurns(ctx, e.th.ID)
	if err != nil {
		t.Fatal(err)
	}
	e.says(protocol.HarnessCodex, "second-question")
	if _, err := e.c.RewindTurn(ctx, e.th.ID, turns[1].ID, false); err != nil {
		t.Fatal(err)
	}
	e.says(protocol.HarnessCodex, "other-question")
	if r := e.says(protocol.HarnessClaudeCode, "third-question"); strings.Contains(r.Prompt, "taken-back") || !strings.Contains(r.Prompt, "first-question") {
		t.Fatalf("told %q in %q", r.Prompt, r.ProviderSessionID)
	}
}

type plainSealer struct{}

func (plainSealer) Seal(plain, aad []byte) ([]byte, error) {
	return append(append([]byte{}, aad...), plain...), nil
}
func (plainSealer) Open(sealed, aad []byte) ([]byte, error) {
	if !strings.HasPrefix(string(sealed), string(aad)) {
		return nil, os.ErrPermission
	}
	return sealed[len(aad):], nil
}

// The copy that a sandbox leaves goes with its thread, and only the newest one opens.
func TestTheCopyOfASessionGoesWithItsThread(t *testing.T) {
	e := newAgentsEnv(t)
	ctx := context.Background()
	blobs, err := blobstore.NewLocalFS(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	e.c.SetBlobStore(blobs)
	e.c.SetSessionSealer(plainSealer{})
	e.says(protocol.HarnessClaudeCode, "first-question")
	disk, other := t.TempDir(), t.TempDir()
	const sid = "own-session-of-claude-code"
	file := filepath.Join(disk, "projects", "-w", sid+".jsonl")
	if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, []byte("the session"), 0o600); err != nil {
		t.Fatal(err)
	}
	s, err := e.store.AgentSession(ctx, e.th.ID, protocol.HarnessClaudeCode)
	if err != nil || s == nil {
		t.Fatalf("%+v, %v", s, err)
	}
	if err := e.store.PutThreadSessionOrigin(ctx, e.th.ID, protocol.SessionOrigin{Harness: protocol.HarnessClaudeCode, SessionID: sid, TargetID: e.th.TargetID, Cwd: "/w", ConfigDir: disk, LastTurnID: s.LastTurnID}); err != nil {
		t.Fatal(err)
	}
	e.c.CopySessionForTest(disk, e.th, s.LastTurnID)
	if s, err = e.store.AgentSession(ctx, e.th.ID, protocol.HarnessClaudeCode); err != nil || s.CopyKey == "" {
		t.Fatalf("no copy: %+v, %v", s, err)
	}
	if !e.c.RestoreCopyForTest(other, e.th, *s, "/new") {
		t.Fatal("the copy can't be used")
	}
	if got, err := os.ReadFile(filepath.Join(other, "projects", "-new", sid+".jsonl")); err != nil || string(got) != "the session" {
		t.Fatalf("%q, %v", got, err)
	}
	older := *s
	older.LastTurnID = "another turn"
	if e.c.RestoreCopyForTest(t.TempDir(), e.th, older, "/new") {
		t.Fatal("a copy of another state opened")
	}
	gone, err := e.store.DeleteThreadTree(ctx, e.th.ID, nil)
	if err != nil || !slices.Contains(gone.DriveBlobKeys, s.CopyKey) {
		t.Fatalf("the copy stays: %q, %v", gone.DriveBlobKeys, err)
	}
}
