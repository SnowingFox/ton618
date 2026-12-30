package turn_test

import (
	"context"
	"errors"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/harness"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/target"
	"github.com/SnowingFox/ton618/server/internal/turn"
)

type captureBroadcaster struct {
	mu       sync.Mutex
	threadEv []protocol.ThreadEventRecord
	wsEv     []protocol.WorkspaceEvent
}

func (b *captureBroadcaster) BroadcastThreadEvent(rec protocol.ThreadEventRecord) {
	b.mu.Lock()
	b.threadEv = append(b.threadEv, rec)
	b.mu.Unlock()
}

func (b *captureBroadcaster) BroadcastWorkspaceEvent(ev protocol.WorkspaceEvent) {
	b.mu.Lock()
	b.wsEv = append(b.wsEv, ev)
	b.mu.Unlock()
}

type steerableFakeTurn struct {
	mu        sync.Mutex
	steers    map[string]string
	consumed  map[string]bool
	cb        harness.Callbacks
	turnID    string
	done      chan struct{}
	out       *harness.TurnOutcome
	sideReply string
}

func (a *steerableFakeTurn) Steer(ctx context.Context, text string) error {
	_, err := a.SteerWithOptions(ctx, harness.SteerInput{SteerID: "s-auto", Text: text})
	return err
}

func (a *steerableFakeTurn) SteerWithOptions(_ context.Context, in harness.SteerInput) (harness.SteerReceipt, error) {
	a.mu.Lock()
	a.steers[in.SteerID] = in.Text
	a.mu.Unlock()
	return harness.SteerReceipt{SteerID: in.SteerID, Status: "queued"}, nil
}

func (a *steerableFakeTurn) CancelSteer(_ context.Context, steerID string) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.consumed[steerID] {
		return harness.ErrSteerAlreadyDelivered
	}
	if _, ok := a.steers[steerID]; !ok {
		return harness.ErrSteerNotFound
	}
	delete(a.steers, steerID)
	return nil
}

func (a *steerableFakeTurn) consume(steerID string) {
	a.mu.Lock()
	txt := a.steers[steerID]
	a.consumed[steerID] = true
	a.mu.Unlock()
	a.cb.OnEvent(protocol.StreamEvent{
		Type:      "turn_steered",
		TurnID:    a.turnID,
		SteerID:   steerID,
		Text:      txt,
		SteerText: txt,
	})
}

func (a *steerableFakeTurn) AskSideQuestion(_ context.Context, _ string) (string, error) {
	return a.sideReply, nil
}

func (a *steerableFakeTurn) Cancel(_ context.Context) error { return nil }
func (a *steerableFakeTurn) Wait() (*harness.TurnOutcome, error) {
	<-a.done
	return a.out, nil
}

type steerableFakeRunner struct {
	id     protocol.HarnessID
	onTurn func(ctx context.Context, req harness.TurnRequest, cb harness.Callbacks) *steerableFakeTurn
	// silent: it doesn't say that it has the prompt, as an agent that is stopped right after its start.
	silent func(req harness.TurnRequest) bool
}

func (r *steerableFakeRunner) ID() protocol.HarnessID { return r.id }
func (r *steerableFakeRunner) StartTurn(ctx context.Context, _ target.ExecutionTarget, req harness.TurnRequest, cb harness.Callbacks) (harness.ActiveTurn, error) {
	if cb.OnPromptTaken != nil && (r.silent == nil || !r.silent(req)) {
		cb.OnPromptTaken()
	}
	return r.onTurn(ctx, req, cb), nil
}

func TestSteerReceiptCancelAndMidTurnBtw(t *testing.T) {
	store := newMemStore()
	store.threads["thr-st"] = protocol.Thread{
		ID:          "thr-st",
		WorkspaceID: "default",
		TargetID:    "local-target",
		Title:       "Custom User Title",
		TitleSource: "user",
		Harness:     protocol.HarnessClaudeCode,
		Status:      protocol.ThreadStatusIdle,
	}

	bcast := &captureBroadcaster{}
	var activeFake *steerableFakeTurn
	ready := make(chan struct{})
	release := make(chan struct{})

	reg := harness.NewRegistry(nil)
	reg.Register(&steerableFakeRunner{
		id: protocol.HarnessClaudeCode,
		onTurn: func(_ context.Context, req harness.TurnRequest, cb harness.Callbacks) *steerableFakeTurn {
			ft := &steerableFakeTurn{
				steers:    make(map[string]string),
				consumed:  make(map[string]bool),
				cb:        cb,
				turnID:    req.TurnID,
				done:      make(chan struct{}),
				sideReply: "Mid-turn BTW answer",
			}
			activeFake = ft
			close(ready)
			go func() {
				defer close(ft.done)
				<-release
				ft.out = &harness.TurnOutcome{
					SessionID:          "sess-st",
					FinalText:          "Finished",
					UserMessageID:      "u-msg-1",
					AssistantMessageID: "a-msg-1",
				}
			}()
			return ft
		},
	})

	coord := turn.NewCoordinator(store, stubNodeResolver{rt: &stubNodeRuntime{tgt: &stubTarget{}}}, reg, bcast, nil)
	turnRec, err := coord.StartTurn(context.Background(), "thr-st", turn.StartTurnInput{Message: "Long running task"})
	if err != nil {
		t.Fatalf("StartTurn failed: %v", err)
	}
	<-ready

	// 1. Steer returns SteerReceipt {steerId, turnId, status:"queued"}
	r1, err := coord.SteerTurnWithAttachments(context.Background(), "thr-st", "First steer", nil)
	if err != nil || r1.Status != "queued" || r1.TurnID != turnRec.ID || r1.SteerID == "" {
		t.Fatalf("unexpected receipt r1: %+v err=%v", r1, err)
	}
	r2, err := coord.SteerTurnWithAttachments(context.Background(), "thr-st", "Second steer to cancel", nil)
	if err != nil || r2.Status != "queued" {
		t.Fatalf("unexpected receipt r2: %+v err=%v", r2, err)
	}

	// 2. Cancel r2 before harness consumes it -> succeeds & emits steer_cancelled.
	if err := coord.CancelSteer(context.Background(), "thr-st", r2.SteerID); err != nil {
		t.Fatalf("CancelSteer r2 failed: %v", err)
	}

	// 3. Consume r1 -> emits turn_steered with steerId, and subsequent cancel returns ErrSteerAlreadyDelivered.
	activeFake.consume(r1.SteerID)
	if err := coord.CancelSteer(context.Background(), "thr-st", r1.SteerID); !errors.Is(err, harness.ErrSteerAlreadyDelivered) {
		t.Fatalf("expected ErrSteerAlreadyDelivered for consumed steer, got %v", err)
	}

	// 4. Ask /btw while turn is STILL running -> answered via in-band SideQuestionProvider without new turn!
	btw, err := coord.AskBtw(context.Background(), "thr-st", "Quick question?", nil)
	if err != nil || btw.Answer != "Mid-turn BTW answer" || btw.ThreadID != "thr-st" {
		t.Fatalf("unexpected mid-turn btw: %+v err=%v", btw, err)
	}

	// /btw rejects an unsupported image with the same validation as turns, before touching any harness.
	badImg := protocol.TurnAttachment{ID: "a1", Kind: "image", Name: "x.svg", MimeType: "image/svg+xml", DataURL: "data:image/svg+xml;base64,PHN2Zz4="}
	if _, err := coord.AskBtw(context.Background(), "thr-st", "What is this?", []protocol.TurnAttachment{badImg}); err == nil || !strings.Contains(err.Error(), "unsupported image") {
		t.Fatalf("expected unsupported image error from /btw, got %v", err)
	}

	close(release)
	_ = coord.WaitThreadIdle(context.Background(), "thr-st")

	// Verify only 1 turn exists (btw did NOT create a turn) and steer events are recorded.
	turns, _ := store.ListTurns(context.Background(), "thr-st")
	if len(turns) != 1 || turns[0].HarnessUserMessageID != "u-msg-1" || turns[0].HarnessAssistantMessageID != "a-msg-1" {
		t.Fatalf("unexpected turns after btw & completion: %+v", turns)
	}

	evs, _ := store.ListEventsAfterSeq(context.Background(), "thr-st", 0, 100)
	var sawSteered, sawCancelled bool
	for _, e := range evs {
		if e.Type == "turn_steered" && e.Event.SteerID == r1.SteerID {
			sawSteered = true
		}
		if e.Type == "steer_cancelled" && e.Event.SteerID == r2.SteerID {
			sawCancelled = true
		}
	}
	if !sawSteered || !sawCancelled {
		t.Fatalf("missing steer events: sawSteered=%v sawCancelled=%v", sawSteered, sawCancelled)
	}
}

func TestRewindTurnTruncatesSetsResumeCheckpointAndForksNextTurn(t *testing.T) {
	store := newMemStore()
	store.threads["thr-rw"] = protocol.Thread{
		ID:          "thr-rw",
		WorkspaceID: "default",
		TargetID:    "local-target",
		Title:       "Rewind Thread",
		TitleSource: "user",
		Harness:     protocol.HarnessClaudeCode,
		Status:      protocol.ThreadStatusIdle,
	}

	var mu sync.Mutex
	var reqs []harness.TurnRequest
	reg := harness.NewRegistry(nil)
	reg.Register(&fakeRunner{
		id: protocol.HarnessClaudeCode,
		run: func(_ context.Context, req harness.TurnRequest, cb harness.Callbacks) (*harness.TurnOutcome, error) {
			mu.Lock()
			reqs = append(reqs, req)
			n := len(reqs)
			mu.Unlock()
			sid := "sess-orig"
			if req.ForkSession {
				sid = "sess-forked"
			}
			cb.OnSessionID(sid)
			cb.OnEvent(protocol.StreamEvent{Type: "text_delta", TurnID: req.TurnID, Delta: "reply"})
			return &harness.TurnOutcome{
				SessionID:          sid,
				FinalText:          "reply",
				UserMessageID:      "u-msg-" + string(rune('0'+n)),
				AssistantMessageID: "a-msg-" + string(rune('0'+n)),
			}, nil
		},
	})

	bcast := &captureBroadcaster{}
	coord := turn.NewCoordinator(store, stubNodeResolver{rt: &stubNodeRuntime{tgt: &stubTarget{}}}, reg, bcast, nil)

	// Run 3 turns.
	t1, _ := coord.StartTurn(context.Background(), "thr-rw", turn.StartTurnInput{Message: "Turn one"})
	_ = coord.WaitThreadIdle(context.Background(), "thr-rw")
	t2, _ := coord.StartTurn(context.Background(), "thr-rw", turn.StartTurnInput{Message: "Turn two original"})
	_ = coord.WaitThreadIdle(context.Background(), "thr-rw")
	t3, _ := coord.StartTurn(context.Background(), "thr-rw", turn.StartTurnInput{Message: "Turn three"})
	_ = coord.WaitThreadIdle(context.Background(), "thr-rw")

	// Rewind to t2 -> removes t2 and t3, preserves t1, sets ResumeSessionAt = a-msg-1, returns t2.UserMessage.
	res, err := coord.RewindTurn(context.Background(), "thr-rw", t2.ID, false)
	if err != nil {
		t.Fatalf("RewindTurn failed: %v", err)
	}
	if res.TurnID != t2.ID || res.UserMessage != "Turn two original" || len(res.RemovedTurnIDs) != 2 || res.RemovedTurnIDs[0] != t2.ID || res.RemovedTurnIDs[1] != t3.ID {
		t.Fatalf("unexpected RewindTurnResult: %+v", res)
	}

	remaining, _ := store.ListTurns(context.Background(), "thr-rw")
	if len(remaining) != 1 || remaining[0].ID != t1.ID {
		t.Fatalf("expected only t1 remaining, got %+v", remaining)
	}
	thr, _ := store.GetThread(context.Background(), "thr-rw")
	if thr.ResumeSessionAt != "a-msg-1" || thr.HarnessSessionID != "sess-orig" {
		t.Fatalf("expected ResumeSessionAt=a-msg-1 on sess-orig, got at=%q sid=%q", thr.ResumeSessionAt, thr.HarnessSessionID)
	}

	// Next turn MUST resume-session-at a-msg-1 with ForkSession=true and store the forked session ID.
	if _, err := coord.StartTurn(context.Background(), "thr-rw", turn.StartTurnInput{Message: "Turn two rewritten"}); err != nil {
		t.Fatalf("StartTurn after rewind failed: %v", err)
	}
	_ = coord.WaitThreadIdle(context.Background(), "thr-rw")

	mu.Lock()
	forkReq := reqs[3]
	mu.Unlock()
	if forkReq.ProviderSessionID != "sess-orig" || forkReq.ResumeSessionAt != "a-msg-1" || !forkReq.ForkSession {
		t.Fatalf("expected next turn to fork at a-msg-1, got %+v", forkReq)
	}
	thrAfter, _ := store.GetThread(context.Background(), "thr-rw")
	if thrAfter.HarnessSessionID != "sess-forked" || thrAfter.ResumeSessionAt != "" {
		t.Fatalf("expected forked session stored and ResumeSessionAt cleared, got sid=%q at=%q", thrAfter.HarnessSessionID, thrAfter.ResumeSessionAt)
	}
}

func TestRewoundAttachmentsAreComposerReady(t *testing.T) {
	size := int64(42)
	in := []protocol.TurnAttachment{
		{ID: "img-up", Kind: "image", Name: "shot.png", MimeType: "image/png", BlobID: "blob 1", DataURL: "/api/threads/thr/attachments/img-up"},
		{ID: "file-up", Kind: "file", Name: "log.txt", BlobID: "blob-2", DataURL: "data:text/plain;base64,aGk=", Size: &size},
		{ID: "img-inline", Kind: "image", Name: "old.png", MimeType: "image/png", DataURL: "data:image/png;base64,iVBORw0KGgo="},
		{ID: "skill:review", Kind: "skill", Name: "review"},
		{ID: "issue:TON-1", Kind: "issue", Name: "TON-1", Ref: "TON-1"},
	}
	out := turn.RewoundAttachments(in)
	if len(out) != 4 {
		t.Fatalf("want 4 attachments (skill dropped), got %+v", out)
	}
	// The turn row is gone after a rewind: an uploaded image points at its blob, never at the
	// removed turn's attachment URL.
	if out[0].DataURL != "/api/attachments/blob%201" || out[0].BlobID != "blob 1" {
		t.Fatalf("uploaded image: %+v", out[0])
	}
	if out[1].DataURL != "" || out[1].BlobID != "blob-2" {
		t.Fatalf("uploaded file keeps only its blobId: %+v", out[1])
	}
	if out[2].DataURL != in[2].DataURL {
		t.Fatalf("inline image keeps its bytes: %+v", out[2])
	}
	if out[3].Kind != "issue" {
		t.Fatalf("mention kept: %+v", out[3])
	}
	if turn.RewoundAttachments(nil) != nil {
		t.Fatalf("no attachments -> nil")
	}
}

func TestRewindReturnsPromptAttachmentsAndPlanMode(t *testing.T) {
	store := newMemStore()
	store.threads["thr-rwa"] = protocol.Thread{
		ID:          "thr-rwa",
		WorkspaceID: "default",
		TargetID:    "local-target",
		Title:       "Rewind attachments",
		TitleSource: "user",
		Harness:     protocol.HarnessClaudeCode,
		Status:      protocol.ThreadStatusIdle,
	}
	reg := harness.NewRegistry(nil)
	reg.Register(&fakeRunner{
		id: protocol.HarnessClaudeCode,
		run: func(_ context.Context, req harness.TurnRequest, cb harness.Callbacks) (*harness.TurnOutcome, error) {
			cb.OnSessionID("sess")
			return &harness.TurnOutcome{SessionID: "sess", FinalText: "ok"}, nil
		},
	})
	coord := turn.NewCoordinator(store, stubNodeResolver{rt: &stubNodeRuntime{tgt: &stubTarget{}}}, reg, &captureBroadcaster{}, nil)

	planMode := true
	t1, err := coord.StartTurn(context.Background(), "thr-rwa", turn.StartTurnInput{
		Message:  "Design the rewind flow",
		PlanMode: &planMode,
		Attachments: []protocol.TurnAttachment{
			{ID: "img-1", Kind: "image", Name: "shot.png", MimeType: "image/png", DataURL: "data:image/png;base64,iVBORw0KGgo="},
		},
	})
	if err != nil {
		t.Fatalf("StartTurn: %v", err)
	}
	_ = coord.WaitThreadIdle(context.Background(), "thr-rwa")

	res, err := coord.RewindTurn(context.Background(), "thr-rwa", t1.ID, false)
	if err != nil {
		t.Fatalf("RewindTurn: %v", err)
	}
	if res.UserMessage != "Design the rewind flow" || !res.PlanMode {
		t.Fatalf("want message + planMode back, got %+v", res)
	}
	if len(res.Attachments) != 1 || res.Attachments[0].ID != "img-1" || res.Attachments[0].DataURL == "" {
		t.Fatalf("want the image back for the composer, got %+v", res.Attachments)
	}
}

func TestAutoTitleRulesAndCleanGeneratedTitle(t *testing.T) {
	// CleanGeneratedTitle rules: <= 6 words, no quotes, no trailing punctuation, preserves language.
	cases := map[string]string{
		`"Fix stale running background tasks."`: "Fix stale running background tasks",
		"Title: One two three four five six seven eight!": "One two three four five six",
		"「修复后台任务一直显示运行中的问题。」": "修复后台任务一直显示运行中的问题",
	}
	for in, want := range cases {
		if got := turn.CleanGeneratedTitle(in); got != want {
			t.Errorf("CleanGeneratedTitle(%q) = %q, want %q", in, got, want)
		}
	}

	// 1. Default thread gets auto-titled asynchronously and emits thread.updated.
	store := newMemStore()
	store.threads["thr-default"] = protocol.Thread{
		ID:          "thr-default",
		WorkspaceID: "default",
		TargetID:    "local-target",
		Title:       "New Thread",
		TitleSource: "default",
		Harness:     protocol.HarnessClaudeCode,
		Status:      protocol.ThreadStatusIdle,
	}
	// 2. User-named thread must NEVER be overwritten by auto-title.
	store.threads["thr-user"] = protocol.Thread{
		ID:          "thr-user",
		WorkspaceID: "default",
		TargetID:    "local-target",
		Title:       "My Manual Title",
		TitleSource: "user",
		Harness:     protocol.HarnessClaudeCode,
		Status:      protocol.ThreadStatusIdle,
	}

	reg := harness.NewRegistry(nil)
	reg.Register(&fakeRunner{
		id: protocol.HarnessClaudeCode,
		run: func(_ context.Context, req harness.TurnRequest, _ harness.Callbacks) (*harness.TurnOutcome, error) {
			return &harness.TurnOutcome{FinalText: "ok"}, nil
		},
	})

	bcast := &captureBroadcaster{}
	coord := turn.NewCoordinator(store, stubNodeResolver{rt: &stubNodeRuntime{tgt: &stubTarget{}}}, reg, bcast, nil)
	titleDone := make(chan struct{}, 2)
	coord.SetTitleGenerator(func(_ context.Context, _ protocol.Thread, _ target.ExecutionTarget, _ harness.TurnRequest, _ string) (string, error) {
		defer func() { titleDone <- struct{}{} }()
		return `"Debug auth token refresh."`, nil
	})

	if _, err := coord.StartTurn(context.Background(), "thr-default", turn.StartTurnInput{Message: "Why does auth token refresh fail?"}); err != nil {
		t.Fatalf("StartTurn default failed: %v", err)
	}
	_ = coord.WaitThreadIdle(context.Background(), "thr-default")

	select {
	case <-titleDone:
	case <-time.After(2 * time.Second):
		t.Fatalf("timed out waiting for auto title generator")
	}
	// Poll briefly for store write + broadcast after titleGenFn returns.
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		thr, _ := store.GetThread(context.Background(), "thr-default")
		if thr.Title == "Debug auth token refresh" && thr.TitleSource == "auto" {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	thrDef, _ := store.GetThread(context.Background(), "thr-default")
	if thrDef.Title != "Debug auth token refresh" || thrDef.TitleSource != "auto" {
		t.Fatalf("expected auto-generated title applied, got title=%q source=%q", thrDef.Title, thrDef.TitleSource)
	}

	// Verify user-titled thread is untouched.
	if _, err := coord.StartTurn(context.Background(), "thr-user", turn.StartTurnInput{Message: "Something else"}); err != nil {
		t.Fatalf("StartTurn user failed: %v", err)
	}
	_ = coord.WaitThreadIdle(context.Background(), "thr-user")
	time.Sleep(50 * time.Millisecond)
	thrUser, _ := store.GetThread(context.Background(), "thr-user")
	if thrUser.Title != "My Manual Title" || thrUser.TitleSource != "user" {
		t.Fatalf("expected manual title preserved, got title=%q source=%q", thrUser.Title, thrUser.TitleSource)
	}

	// Verify thread.updated workspace event emitted with the new auto title.
	bcast.mu.Lock()
	sawAutoTitleEvent := false
	for _, ev := range bcast.wsEv {
		if ev.Type == "thread.updated" && ev.ThreadID == "thr-default" && ev.Thread != nil && ev.Thread.Title == "Debug auth token refresh" {
			sawAutoTitleEvent = true
			break
		}
	}
	bcast.mu.Unlock()
	if !sawAutoTitleEvent {
		t.Fatalf("expected workspace thread.updated broadcast with auto title")
	}
	_ = strings.TrimSpace("")
}

// TON-130 F4: a title generator that answers with stream JSON never becomes the thread title,
// and the thread keeps its default title so a later pass can retry.
func TestAutoTitleRejectsJSONOutput(t *testing.T) {
	for _, in := range []string{
		`{"type": "system", "subtype": "init", "session_id": "abc"}`,
		"{\"type\":\"system\",\"subtype\":\"init\"}\n{\"type\":\"result\",\"result\":\"x\"}",
		`["a","b"]`,
	} {
		if got := turn.CleanGeneratedTitle(in); got != "" {
			t.Fatalf("CleanGeneratedTitle(%q) = %q, want rejected", in, got)
		}
	}
	if !turn.LooksLikeJSONOutput("note\n{\"type\":\"assistant\"}") || turn.LooksLikeJSONOutput("Fix {braces} in parser") {
		t.Fatal("LooksLikeJSONOutput misclassifies")
	}

	store := newMemStore()
	store.threads["thr-json"] = protocol.Thread{
		ID: "thr-json", WorkspaceID: "default", TargetID: "local-target",
		Title: "New Thread", TitleSource: "default", Harness: protocol.HarnessClaudeCode, Status: protocol.ThreadStatusIdle,
	}
	reg := harness.NewRegistry(nil)
	reg.Register(&fakeRunner{id: protocol.HarnessClaudeCode, run: func(_ context.Context, _ harness.TurnRequest, _ harness.Callbacks) (*harness.TurnOutcome, error) {
		return &harness.TurnOutcome{FinalText: "ok"}, nil
	}})
	coord := turn.NewCoordinator(store, stubNodeResolver{rt: &stubNodeRuntime{tgt: &stubTarget{}}}, reg, &captureBroadcaster{}, nil)
	var calls atomic.Int32
	coord.SetTitleGenerator(func(context.Context, protocol.Thread, target.ExecutionTarget, harness.TurnRequest, string) (string, error) {
		calls.Add(1)
		return `{"type": "system", "subtype": "init", "session_id": "abc"}`, nil
	})
	if _, err := coord.StartTurn(context.Background(), "thr-json", turn.StartTurnInput{Message: "Why does auth token refresh fail?"}); err != nil {
		t.Fatal(err)
	}
	_ = coord.WaitThreadIdle(context.Background(), "thr-json")
	deadline := time.Now().Add(2 * time.Second)
	for calls.Load() == 0 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	time.Sleep(150 * time.Millisecond)
	thr, _ := store.GetThread(context.Background(), "thr-json")
	if thr.TitleSource != "default" || strings.Contains(thr.Title, "{") {
		t.Fatalf("JSON title applied or thread locked: title=%q source=%q", thr.Title, thr.TitleSource)
	}
}

// TON-130 F9: a first turn generates its title once, even when generation outlasts the turn.
func TestAutoTitleRunsOncePerFirstTurn(t *testing.T) {
	store := newMemStore()
	store.threads["thr-once"] = protocol.Thread{
		ID: "thr-once", WorkspaceID: "default", TargetID: "local-target",
		Title: "New Thread", TitleSource: "default", Harness: protocol.HarnessClaudeCode, Status: protocol.ThreadStatusIdle,
	}
	reg := harness.NewRegistry(nil)
	reg.Register(&fakeRunner{id: protocol.HarnessClaudeCode, run: func(_ context.Context, _ harness.TurnRequest, _ harness.Callbacks) (*harness.TurnOutcome, error) {
		return &harness.TurnOutcome{FinalText: "ok"}, nil
	}})
	coord := turn.NewCoordinator(store, stubNodeResolver{rt: &stubNodeRuntime{tgt: &stubTarget{}}}, reg, &captureBroadcaster{}, nil)
	var calls atomic.Int32
	coord.SetTitleGenerator(func(context.Context, protocol.Thread, target.ExecutionTarget, harness.TurnRequest, string) (string, error) {
		calls.Add(1)
		time.Sleep(300 * time.Millisecond) // slower than the turn: the post-turn pass sees it in flight
		return "Debug token refresh", nil
	})
	if _, err := coord.StartTurn(context.Background(), "thr-once", turn.StartTurnInput{Message: "Why does auth token refresh fail?"}); err != nil {
		t.Fatal(err)
	}
	_ = coord.WaitThreadIdle(context.Background(), "thr-once")
	time.Sleep(700 * time.Millisecond)
	if n := calls.Load(); n != 1 {
		t.Fatalf("title generated %d times for one first turn, want 1", n)
	}
	if thr, _ := store.GetThread(context.Background(), "thr-once"); thr.Title != "Debug token refresh" || thr.TitleSource != "auto" {
		t.Fatalf("title=%q source=%q", thr.Title, thr.TitleSource)
	}
}
