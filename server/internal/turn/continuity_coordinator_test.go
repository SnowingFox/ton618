package turn_test

import (
	"context"
	"encoding/base64"
	"fmt"
	"strings"
	"sync"
	"testing"
	"unicode/utf8"

	"github.com/SnowingFox/ton618/server/internal/harness"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/target"
	"github.com/SnowingFox/ton618/server/internal/turn"
)

// continuityStore adds the carry-over stores (summary, session origin) to memStore.
type continuityStore struct {
	*memStore
	cmu     sync.Mutex
	summary *protocol.ThreadContextSummary
	origins map[string]protocol.SessionOrigin
}

func newContinuityStore() *continuityStore {
	return &continuityStore{memStore: newMemStore(), origins: map[string]protocol.SessionOrigin{}}
}

func (s *continuityStore) GetThreadContextSummary(context.Context, string) (*protocol.ThreadContextSummary, error) {
	s.cmu.Lock()
	defer s.cmu.Unlock()
	if s.summary == nil {
		return nil, nil
	}
	cp := *s.summary
	return &cp, nil
}

func (s *continuityStore) PutThreadContextSummary(_ context.Context, sum protocol.ThreadContextSummary) error {
	s.cmu.Lock()
	defer s.cmu.Unlock()
	s.summary = &sum
	return nil
}

func (s *continuityStore) GetThreadSessionOrigin(_ context.Context, threadID string) (*protocol.SessionOrigin, error) {
	s.cmu.Lock()
	defer s.cmu.Unlock()
	o, ok := s.origins[threadID]
	if !ok {
		return nil, nil
	}
	return &o, nil
}

func (s *continuityStore) PutThreadSessionOrigin(_ context.Context, threadID string, o protocol.SessionOrigin) error {
	s.cmu.Lock()
	defer s.cmu.Unlock()
	s.origins[threadID] = o
	return nil
}

// seedChineseHistory gives thread th n finished turns with long Chinese text and tool calls.
func seedChineseHistory(s *memStore, th string, n int, h protocol.HarnessID) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.blocks[th] == nil {
		s.blocks[th] = map[string]protocol.ChatBlock{}
	}
	for i := 1; i <= n; i++ {
		id := fmt.Sprintf("%s-turn-%03d", th, i)
		s.turns[id] = protocol.TurnRecord{
			ID: id, ThreadID: th, TurnIndex: i, Status: protocol.TurnStatusCompleted, Harness: h,
			ModelKey: "claude-opus-5-5", UserMessage: fmt.Sprintf("第%d个问题：", i) + strings.Repeat("请继续完善会话延续。", 30),
		}
		s.blocks[th][id+"-tool"] = protocol.ChatBlock{
			ID: id + "-tool", TurnID: id, Seq: int64(i*10 + 1), Kind: protocol.BlockKindToolCall, ToolName: "Bash", Status: "completed",
			Input: map[string]any{"command": fmt.Sprintf("go test ./... # 第%d轮", i)}, Output: strings.Repeat("通过 ", 3000),
		}
		s.blocks[th][id+"-text"] = protocol.ChatBlock{
			ID: id + "-text", TurnID: id, Seq: int64(i*10 + 2), Kind: protocol.BlockKindText,
			Content: fmt.Sprintf("第%d轮的回答：", i) + strings.Repeat("已经修复并验证。", 200),
		}
	}
	thr := s.threads[th]
	thr.MessageCount = n
	s.threads[th] = thr
}

func carryoverBlock(s *memStore, th, turnID string) (protocol.ChatBlock, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, b := range s.blocks[th] {
		if b.TurnID == turnID && b.Kind == protocol.BlockKindToolCall && b.ToolName == protocol.CarryoverToolName {
			return b, true
		}
	}
	return protocol.ChatBlock{}, false
}

// A thread that switched agent (no native session) carries its whole conversation into the new
// session as a delimited prior-conversation section of the first message, and the turn shows
// one quiet carry-over line.
func TestHarnessSwitchCarriesTheFullConversation(t *testing.T) {
	store := newContinuityStore()
	store.threads["th-switch"] = protocol.Thread{
		ID: "th-switch", WorkspaceID: "default", TargetID: "local-target",
		Harness: protocol.HarnessCodex, ModelKey: "gpt-6.3-astra", RouteID: "default",
	}
	seedChineseHistory(store.memStore, "th-switch", 12, protocol.HarnessClaudeCode)

	var got harness.TurnRequest
	reg := harness.NewRegistry(nil)
	reg.Register(&fakeRunner{id: protocol.HarnessCodex, run: func(_ context.Context, req harness.TurnRequest, cb harness.Callbacks) (*harness.TurnOutcome, error) {
		got = req
		cb.OnEvent(protocol.StreamEvent{Type: "text_delta", TurnID: req.TurnID, BlockID: "txt", Delta: "继续。"})
		return &harness.TurnOutcome{SessionID: "codex-thread-1", FinalText: "继续。"}, nil
	}})
	coord := turn.NewCoordinator(store, stubNodeResolver{rt: &stubNodeRuntime{tgt: &stubTarget{}}}, reg, nil, nil)
	coord.SetContextSummarizer(func(context.Context, protocol.Thread, string) (string, error) {
		t.Fatal("12 turns fit the budget: no summary needed")
		return "", nil
	})

	rec, err := coord.StartTurn(context.Background(), "th-switch", turn.StartTurnInput{Message: "现在接着做下一步"})
	if err != nil {
		t.Fatalf("StartTurn: %v", err)
	}
	if err := coord.WaitThreadIdle(context.Background(), "th-switch"); err != nil {
		t.Fatalf("WaitThreadIdle: %v", err)
	}
	if got.ProviderSessionID != "" {
		t.Fatalf("a harness switch starts a fresh session, got %q", got.ProviderSessionID)
	}
	if !strings.HasPrefix(got.Prompt, "## Prior conversation (carried over)") || !strings.HasSuffix(got.Prompt, "现在接着做下一步") {
		t.Fatalf("prompt must be the prior conversation followed by the new message:\n%.300s…", got.Prompt)
	}
	if !utf8.ValidString(got.Prompt) {
		t.Fatal("carried prompt is not valid UTF-8")
	}
	for i := 1; i <= 12; i++ {
		if !strings.Contains(got.Prompt, fmt.Sprintf("第%d个问题", i)) || !strings.Contains(got.Prompt, fmt.Sprintf("第%d轮的回答", i)) ||
			!strings.Contains(got.Prompt, fmt.Sprintf("go test ./... # 第%d轮", i)) {
			t.Fatalf("turn %d is missing from the carried conversation", i)
		}
	}
	// The old recap kept 8 turns and cut replies at 800 bytes; the whole reply comes now.
	if !strings.Contains(got.Prompt, "第1轮的回答："+strings.Repeat("已经修复并验证。", 200)) {
		t.Fatal("assistant replies must be carried in full")
	}
	if strings.Contains(got.SystemInstructions, "Prior Conversation") {
		t.Fatal("the conversation is carried as conversation context, not a terse system note")
	}
	blk, ok := carryoverBlock(store.memStore, "th-switch", rec.ID)
	if !ok {
		t.Fatal("the turn should record a carry-over status line")
	}
	if blk.Display != protocol.ToolDisplayQuiet || blk.ToolKind != protocol.ToolKindCarryover {
		t.Fatalf("carry-over line kind=%q display=%q", blk.ToolKind, blk.Display)
	}
	if blk.Input["mode"] != protocol.CarryoverModeTranscript || fmt.Sprint(blk.Input["turns"]) != "12" || blk.Input["reason"] != "harness" {
		t.Fatalf("carry-over input = %+v", blk.Input)
	}
	// Its native session is remembered for a later machine move.
	if o := store.origins["th-switch"]; o.SessionID != "codex-thread-1" || o.TargetID != "local-target" || o.LastTurnID != rec.ID {
		t.Fatalf("session origin = %+v", o)
	}
}

// A long conversation on a small model is compacted: the oldest turns are summarized once by
// the summarizer, the newest go verbatim, and the summary is stored for the next carry-over.
func TestCarryoverCompactsWhenTheConversationDoesNotFit(t *testing.T) {
	store := newContinuityStore()
	store.threads["th-long"] = protocol.Thread{
		ID: "th-long", WorkspaceID: "default", TargetID: "local-target",
		Harness: protocol.HarnessClaudeCode, ModelKey: "claude-haiku-5-5", RouteID: "default",
	}
	seedChineseHistory(store.memStore, "th-long", 150, protocol.HarnessClaudeCode)

	var prompts []string
	reg := harness.NewRegistry(nil)
	reg.Register(&fakeRunner{id: protocol.HarnessClaudeCode, run: func(_ context.Context, req harness.TurnRequest, _ harness.Callbacks) (*harness.TurnOutcome, error) {
		prompts = append(prompts, req.Prompt)
		return &harness.TurnOutcome{}, nil
	}})
	coord := turn.NewCoordinator(store, stubNodeResolver{rt: &stubNodeRuntime{tgt: &stubTarget{}}}, reg, nil, nil)
	summaries := 0
	coord.SetContextSummarizer(func(_ context.Context, _ protocol.Thread, prompt string) (string, error) {
		summaries++
		if !strings.Contains(prompt, "第1个问题") {
			t.Error("the summary must cover the oldest turns")
		}
		return "## 之前的进展\n修复了会话注入，增加了测试。", nil
	})

	rec, err := coord.StartTurn(context.Background(), "th-long", turn.StartTurnInput{Message: "继续"})
	if err != nil {
		t.Fatalf("StartTurn: %v", err)
	}
	_ = coord.WaitThreadIdle(context.Background(), "th-long")
	if summaries != 1 || len(prompts) != 1 {
		t.Fatalf("summaries=%d runs=%d", summaries, len(prompts))
	}
	p := prompts[0]
	if !strings.Contains(p, "修复了会话注入，增加了测试。") || !strings.Contains(p, "第150轮的回答") {
		t.Fatal("compacted carry-over must hold the summary and the newest turns")
	}
	if strings.Contains(p, "第1轮的回答") {
		t.Fatal("the oldest turns are replaced by the summary")
	}
	if store.summary == nil || store.summary.ThreadID != "th-long" || store.summary.ThroughTurnIndex <= 0 {
		t.Fatalf("summary not stored: %+v", store.summary)
	}
	blk, ok := carryoverBlock(store.memStore, "th-long", rec.ID)
	if !ok || blk.Input["mode"] != protocol.CarryoverModeCompacted || fmt.Sprint(blk.Input["summarized"]) != fmt.Sprint(store.summary.ThroughTurnIndex) {
		t.Fatalf("carry-over line = %+v", blk.Input)
	}
}

// A thread with a live native session resumes it: nothing is carried, and the transcript is
// rendered only if the harness reports the session gone.
func TestNativeSessionIsPreferred(t *testing.T) {
	store := newContinuityStore()
	store.threads["th-native"] = protocol.Thread{
		ID: "th-native", WorkspaceID: "default", TargetID: "local-target",
		Harness: protocol.HarnessCodex, ModelKey: "gpt-6.3-astra", RouteID: "default", HarnessSessionID: "codex-live",
	}
	seedChineseHistory(store.memStore, "th-native", 5, protocol.HarnessCodex)

	var got harness.TurnRequest
	var fallback string
	reg := harness.NewRegistry(nil)
	reg.Register(&fakeRunner{id: protocol.HarnessCodex, run: func(_ context.Context, req harness.TurnRequest, _ harness.Callbacks) (*harness.TurnOutcome, error) {
		got = req
		if req.ResumeFallback != nil {
			// Codex could not find the thread and started a fresh one.
			fallback = req.ResumeFallback()
		}
		return &harness.TurnOutcome{SessionID: "codex-fresh", SessionFallback: true}, nil
	}})
	coord := turn.NewCoordinator(store, stubNodeResolver{rt: &stubNodeRuntime{tgt: &stubTarget{}}}, reg, nil, nil)
	rec, err := coord.StartTurn(context.Background(), "th-native", turn.StartTurnInput{Message: "下一步"})
	if err != nil {
		t.Fatalf("StartTurn: %v", err)
	}
	_ = coord.WaitThreadIdle(context.Background(), "th-native")
	if got.ProviderSessionID != "codex-live" || got.Prompt != "下一步" {
		t.Fatalf("native resume expected, got session %q prompt %.80q", got.ProviderSessionID, got.Prompt)
	}
	if !strings.Contains(fallback, "第5轮的回答") || !strings.HasPrefix(fallback, "## Prior conversation (carried over)") {
		t.Fatal("the resume fallback renders the carried conversation")
	}
	blk, ok := carryoverBlock(store.memStore, "th-native", rec.ID)
	if !ok || blk.Input["reason"] != "session_lost" {
		t.Fatalf("a used fallback shows the carry-over line, got %+v", blk.Input)
	}
}

// sessionFileTarget is a stub machine with a file system for native session files.
type sessionFileTarget struct {
	stubTarget
	mu    sync.Mutex
	name  string
	files map[string][]byte // session id -> bytes
	reqs  []target.ExecRequest
}

func (t *sessionFileTarget) ExecOnce(_ context.Context, req target.ExecRequest) (*target.ExecResult, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.reqs = append(t.reqs, req)
	switch {
	case strings.Contains(req.Command, "base64 <"):
		for id, data := range t.files {
			if strings.Contains(req.Command, id) {
				return &target.ExecResult{Stdout: "projects/-old-cwd/" + id + ".jsonl\n" + b64(data)}, nil
			}
		}
		return &target.ExecResult{ExitCode: 3}, nil
	case strings.Contains(req.Command, "base64 -d"):
		for _, id := range []string{"claude-sess-1"} {
			if strings.Contains(req.Command, id) {
				t.files[id] = unb64(string(req.Stdin))
			}
		}
		return &target.ExecResult{}, nil
	}
	return &target.ExecResult{}, nil
}

// multiNode returns a different stub machine per target.
type multiNode struct {
	stubNodeRuntime
	byTarget map[string]target.ExecutionTarget
}

func (n *multiNode) Target(cfg protocol.ExecutionTarget) (target.ExecutionTarget, error) {
	return n.byTarget[cfg.ID], nil
}

// Switching a Claude Code thread to another machine moves its session file there, and the next
// turn resumes it natively (no transcript replay).
func TestRuntimeSwitchMovesTheNativeSessionFile(t *testing.T) {
	store := newContinuityStore()
	store.targets["mac"] = protocol.ExecutionTarget{ID: "mac", NodeID: "local-node", Name: "MacBook", Kind: protocol.TargetKindLocal, Status: protocol.TargetStatusOnline, DefaultCwd: "/tmp"}
	store.targets["box"] = protocol.ExecutionTarget{ID: "box", NodeID: "local-node", Name: "Devbox", Kind: protocol.TargetKindLocal, Status: protocol.TargetStatusOnline, DefaultCwd: "/tmp"}
	store.threads["th-move"] = protocol.Thread{
		ID: "th-move", WorkspaceID: "default", TargetID: "box", Cwd: "/work/repo",
		Harness: protocol.HarnessClaudeCode, ModelKey: "claude-opus-5-5", RouteID: "default",
	}
	seedChineseHistory(store.memStore, "th-move", 3, protocol.HarnessClaudeCode)
	store.origins["th-move"] = protocol.SessionOrigin{
		Harness: protocol.HarnessClaudeCode, SessionID: "claude-sess-1", TargetID: "mac", Cwd: "/old/cwd", LastTurnID: "th-move-turn-003",
	}
	session := []byte(`{"type":"user","message":"第1个问题"}` + "\n" + `{"type":"assistant","message":"回答"}` + "\n")
	mac := &sessionFileTarget{name: "mac", files: map[string][]byte{"claude-sess-1": session}}
	box := &sessionFileTarget{name: "box", files: map[string][]byte{}}
	nodes := &multiNode{byTarget: map[string]target.ExecutionTarget{"mac": mac, "box": box}}

	var got harness.TurnRequest
	reg := harness.NewRegistry(nil)
	reg.Register(&fakeRunner{id: protocol.HarnessClaudeCode, run: func(_ context.Context, req harness.TurnRequest, _ harness.Callbacks) (*harness.TurnOutcome, error) {
		got = req
		return &harness.TurnOutcome{SessionID: req.ProviderSessionID}, nil
	}})
	coord := turn.NewCoordinator(store, stubNodeResolver{rt: nodes}, reg, nil, nil)
	rec, err := coord.StartTurn(context.Background(), "th-move", turn.StartTurnInput{Message: "在新机器上继续"})
	if err != nil {
		t.Fatalf("StartTurn: %v", err)
	}
	_ = coord.WaitThreadIdle(context.Background(), "th-move")
	if got.ProviderSessionID != "claude-sess-1" || got.Prompt != "在新机器上继续" {
		t.Fatalf("expected a native resume of the moved session, got session %q prompt %.80q", got.ProviderSessionID, got.Prompt)
	}
	box.mu.Lock()
	movedBytes := string(box.files["claude-sess-1"])
	var wrote string
	for _, r := range box.reqs {
		if strings.Contains(r.Command, "base64 -d") {
			wrote = r.Command
		}
	}
	box.mu.Unlock()
	if movedBytes != string(session) {
		t.Fatal("the session file must be written on the new machine byte for byte")
	}
	if !strings.Contains(wrote, "/projects/'-work-repo'/'claude-sess-1.jsonl'") {
		t.Fatalf("claude session must land under the destination cwd's project dir: %s", wrote)
	}
	blk, ok := carryoverBlock(store.memStore, "th-move", rec.ID)
	if !ok || blk.Input["mode"] != protocol.CarryoverModeSessionMoved || blk.Input["from"] != "MacBook" {
		t.Fatalf("expected a 'Moved session from MacBook' line, got %+v", blk.Input)
	}
	movedThread, err := store.GetThread(context.Background(), "th-move")
	if err != nil || movedThread.HarnessSessionID != "claude-sess-1" {
		t.Fatal("the thread keeps the moved session id")
	}
	if o := store.origins["th-move"]; o.TargetID != "box" || o.LastTurnID != rec.ID {
		t.Fatalf("origin should now point at the new machine: %+v", o)
	}
}

// When turns ran elsewhere since the session was written, the file is behind: the transcript is
// carried instead of moving a stale session.
func TestStaleSessionFileIsNotMoved(t *testing.T) {
	store := newContinuityStore()
	store.targets["mac"] = protocol.ExecutionTarget{ID: "mac", NodeID: "local-node", Name: "MacBook", Kind: protocol.TargetKindLocal, Status: protocol.TargetStatusOnline}
	store.threads["th-stale-move"] = protocol.Thread{
		ID: "th-stale-move", WorkspaceID: "default", TargetID: "local-target",
		Harness: protocol.HarnessClaudeCode, ModelKey: "claude-opus-5-5", RouteID: "default",
	}
	seedChineseHistory(store.memStore, "th-stale-move", 4, protocol.HarnessClaudeCode)
	store.origins["th-stale-move"] = protocol.SessionOrigin{
		Harness: protocol.HarnessClaudeCode, SessionID: "claude-sess-1", TargetID: "mac", LastTurnID: "th-stale-move-turn-002",
	}
	var got harness.TurnRequest
	reg := harness.NewRegistry(nil)
	reg.Register(&fakeRunner{id: protocol.HarnessClaudeCode, run: func(_ context.Context, req harness.TurnRequest, _ harness.Callbacks) (*harness.TurnOutcome, error) {
		got = req
		return &harness.TurnOutcome{}, nil
	}})
	coord := turn.NewCoordinator(store, stubNodeResolver{rt: &stubNodeRuntime{tgt: &stubTarget{}}}, reg, nil, nil)
	if _, err := coord.StartTurn(context.Background(), "th-stale-move", turn.StartTurnInput{Message: "继续"}); err != nil {
		t.Fatalf("StartTurn: %v", err)
	}
	_ = coord.WaitThreadIdle(context.Background(), "th-stale-move")
	if got.ProviderSessionID != "" || !strings.Contains(got.Prompt, "第4轮的回答") {
		t.Fatalf("expected a transcript carry-over, got session %q", got.ProviderSessionID)
	}
}

func b64(data []byte) string { return base64.StdEncoding.EncodeToString(data) }

func unb64(s string) []byte {
	out, _ := base64.StdEncoding.DecodeString(strings.TrimSpace(s))
	return out
}
