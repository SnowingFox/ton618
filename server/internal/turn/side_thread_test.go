package turn_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/SnowingFox/ton618/server/internal/harness"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/turn"
)

// TON-163: a side thread's turns run where its parent runs (target, working directory,
// worktree), start with the parent's conversation, and are read-only whatever was asked.
func TestSideThreadTurnInheritsParentAndIsReadOnly(t *testing.T) {
	store := newContinuityStore()
	store.threads["th-parent"] = protocol.Thread{
		ID: "th-parent", WorkspaceID: "default", TargetID: "local-target",
		Cwd: "/repo", Branch: "feat/x", WorktreePath: "/repo-wt/feat-x",
		Harness: protocol.HarnessClaudeCode, ModelKey: "claude-opus-5-5", RouteID: "default",
	}
	seedChineseHistory(store.memStore, "th-parent", 3, protocol.HarnessClaudeCode)
	// Created before the parent moved into its worktree: the turn follows the parent now.
	store.threads["th-side"] = protocol.Thread{
		ID: "th-side", WorkspaceID: "default", TargetID: "local-target", Cwd: "/repo",
		Harness: protocol.HarnessClaudeCode, ModelKey: "claude-sonnet-5-5", RouteID: "default",
		ParentThreadID: "th-parent", PermissionMode: "bypassPermissions",
	}

	var got harness.TurnRequest
	reg := harness.NewRegistry(nil)
	reg.Register(&fakeRunner{id: protocol.HarnessClaudeCode, run: func(_ context.Context, req harness.TurnRequest, cb harness.Callbacks) (*harness.TurnOutcome, error) {
		got = req
		// The agent tries to change something: the coordinator refuses without asking anyone.
		if cb.OnApproval != nil {
			decision, _ := cb.OnApproval(context.Background(), harness.ApprovalRequest{ApprovalID: "a1", ToolName: "Write"})
			if decision != string(protocol.ApprovalDecisionDeny) {
				t.Errorf("a side thread's write approval must be denied, got %q", decision)
			}
		}
		return &harness.TurnOutcome{SessionID: "side-session", FinalText: "ok"}, nil
	}})
	coord := turn.NewCoordinator(store, stubNodeResolver{rt: &stubNodeRuntime{tgt: &stubTarget{}}}, reg, nil, nil)

	planMode := true
	if _, err := coord.StartTurn(context.Background(), "th-side", turn.StartTurnInput{
		Message: "这个分支在做什么？", PlanMode: &planMode, ModelKey: "claude-sonnet-5-5",
	}); err != nil {
		t.Fatalf("StartTurn: %v", err)
	}
	if err := coord.WaitThreadIdle(context.Background(), "th-side"); err != nil {
		t.Fatalf("WaitThreadIdle: %v", err)
	}
	if !got.ReadOnly || got.Mode == "plan" {
		t.Fatalf("side thread turn must be read-only (no plan review): ReadOnly=%v Mode=%q", got.ReadOnly, got.Mode)
	}
	if got.Cwd != "/repo-wt/feat-x" {
		t.Fatalf("side thread runs in its parent's worktree, got cwd %q", got.Cwd)
	}
	if got.Model != "claude-sonnet-5-5" {
		t.Fatalf("side thread keeps its own model, got %q", got.Model)
	}
	if !strings.HasPrefix(got.Prompt, "## Prior conversation (carried over)") || !strings.Contains(got.Prompt, "第3个问题") ||
		!strings.HasSuffix(got.Prompt, "这个分支在做什么？") {
		t.Fatalf("first side turn must start with the parent's conversation:\n%.300s…", got.Prompt)
	}
	if !strings.Contains(got.SystemInstructions, "read-only") || strings.Contains(got.SystemInstructions, "Co-Authored-By") {
		t.Fatalf("side thread instructions must say read-only and carry no commit note:\n%s", got.SystemInstructions)
	}
	side, err := store.GetThread(context.Background(), "th-side")
	if err != nil {
		t.Fatalf("GetThread th-side: %v", err)
	}
	if side.WorktreePath != "/repo-wt/feat-x" || side.Branch != "feat/x" || side.PlanMode {
		t.Fatalf("side thread should follow the parent's worktree and never keep plan mode: %+v", side)
	}
	if _, ok := carryoverBlock(store.memStore, "th-side", got.TurnID); !ok {
		t.Fatal("the side turn shows the quiet carry-over line")
	}

	// A follow-up resumes the side thread's own session: no second carry-over.
	got = harness.TurnRequest{}
	if _, err := coord.StartTurn(context.Background(), "th-side", turn.StartTurnInput{Message: "再看一下测试"}); err != nil {
		t.Fatalf("StartTurn #2: %v", err)
	}
	if err := coord.WaitThreadIdle(context.Background(), "th-side"); err != nil {
		t.Fatalf("WaitThreadIdle #2: %v", err)
	}
	if got.ProviderSessionID != "side-session" || strings.Contains(got.Prompt, "Prior conversation") || !got.ReadOnly {
		t.Fatalf("follow-up should resume the side session read-only: session=%q readOnly=%v prompt=%.120q", got.ProviderSessionID, got.ReadOnly, got.Prompt)
	}
}

// The harness of a side thread is its parent's: a turn asking for another one is refused, and
// the thread is left as it was.
func TestSideThreadHarnessIsLocked(t *testing.T) {
	store := newMemStore()
	store.threads["th-parent"] = protocol.Thread{ID: "th-parent", WorkspaceID: "default", TargetID: "local-target", Harness: protocol.HarnessClaudeCode}
	store.threads["th-side"] = protocol.Thread{
		ID: "th-side", WorkspaceID: "default", TargetID: "local-target", Harness: protocol.HarnessClaudeCode,
		ParentThreadID: "th-parent",
	}
	reg := harness.NewRegistry(nil)
	reg.Register(&fakeRunner{id: protocol.HarnessCodex, run: func(context.Context, harness.TurnRequest, harness.Callbacks) (*harness.TurnOutcome, error) {
		t.Fatal("no turn may start on another harness")
		return nil, nil
	}})
	coord := turn.NewCoordinator(store, stubNodeResolver{rt: &stubNodeRuntime{tgt: &stubTarget{}}}, reg, nil, nil)
	_, err := coord.StartTurn(context.Background(), "th-side", turn.StartTurnInput{Message: "hi", Harness: protocol.HarnessCodex})
	if !errors.Is(err, turn.ErrSideThreadHarnessLocked) {
		t.Fatalf("want ErrSideThreadHarnessLocked, got %v", err)
	}
	if h := store.threads["th-side"].Harness; h != protocol.HarnessClaudeCode {
		t.Fatalf("harness changed to %q", h)
	}
	if coord.IsTurnActive("th-side") {
		t.Fatal("the refused turn must not hold the thread's slot")
	}
}

// Attachments work in a side thread like in any thread: an image sent with a side question
// reaches the harness, and the turn records it for the transcript.
func TestSideThreadTurnCarriesAttachments(t *testing.T) {
	store := newMemStore()
	store.threads["th-parent"] = protocol.Thread{ID: "th-parent", WorkspaceID: "default", TargetID: "local-target", Harness: protocol.HarnessClaudeCode}
	store.threads["th-side"] = protocol.Thread{
		ID: "th-side", WorkspaceID: "default", TargetID: "local-target", Harness: protocol.HarnessClaudeCode,
		ParentThreadID: "th-parent",
	}
	const png = "data:image/png;base64,iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mNk+A8AAQUBAScY42YAAAAASUVORK5CYII="
	var got harness.TurnRequest
	reg := harness.NewRegistry(nil)
	reg.Register(&fakeRunner{id: protocol.HarnessClaudeCode, run: func(_ context.Context, req harness.TurnRequest, _ harness.Callbacks) (*harness.TurnOutcome, error) {
		got = req
		return &harness.TurnOutcome{SessionID: "s", FinalText: "a red pixel"}, nil
	}})
	coord := turn.NewCoordinator(store, stubNodeResolver{rt: &stubNodeRuntime{tgt: &stubTarget{}}}, reg, nil, nil)
	rec, err := coord.StartTurn(context.Background(), "th-side", turn.StartTurnInput{
		Message:     "what is in this screenshot?",
		Attachments: []protocol.TurnAttachment{{ID: "img-1", Kind: "image", Name: "shot.png", MimeType: "image/png", DataURL: png}},
	})
	if err != nil {
		t.Fatalf("StartTurn: %v", err)
	}
	if err := coord.WaitThreadIdle(context.Background(), "th-side"); err != nil {
		t.Fatalf("WaitThreadIdle: %v", err)
	}
	if len(got.Attachments) != 1 || got.Attachments[0].Kind != "image" || got.Attachments[0].DataURL == "" || !got.ReadOnly {
		t.Fatalf("side turn should pass the image to the read-only harness: %+v readOnly=%v", got.Attachments, got.ReadOnly)
	}
	if stored := store.turns[rec.ID]; len(stored.Attachments) != 1 || stored.Attachments[0].Name != "shot.png" {
		t.Fatalf("turn record should keep the attachment: %+v", stored.Attachments)
	}
}
