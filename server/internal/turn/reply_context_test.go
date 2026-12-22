package turn_test

import (
	"context"
	"strings"
	"sync"
	"testing"

	"github.com/SnowingFox/ton618/server/internal/harness"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/turn"
)

func TestReplyToInjectedIntoPromptAndSteerWhileKeepingDisplayedMessageClean(t *testing.T) {
	store := newMemStore()
	store.threads["thr-reply"] = protocol.Thread{
		ID:          "thr-reply",
		WorkspaceID: "default",
		TargetID:    "local-target",
		Title:       "aaa",
		TitleSource: "user",
		IsCaptain:   true,
		Harness:     protocol.HarnessClaudeCode,
		Status:      protocol.ThreadStatusIdle,
	}

	var mu sync.Mutex
	var prompts []string
	release := make(chan struct{})
	started := make(chan struct{})
	var activeFake *steerableFakeTurn
	reg := harness.NewRegistry(nil)
	reg.Register(&steerableFakeRunner{
		id: protocol.HarnessClaudeCode,
		onTurn: func(_ context.Context, req harness.TurnRequest, cb harness.Callbacks) *steerableFakeTurn {
			mu.Lock()
			prompts = append(prompts, req.Prompt)
			fake := &steerableFakeTurn{
				steers:   map[string]string{},
				consumed: map[string]bool{},
				cb:       cb,
				turnID:   req.TurnID,
				done:     make(chan struct{}),
			}
			activeFake = fake
			mu.Unlock()
			go func() {
				<-release
				fake.out = &harness.TurnOutcome{}
				close(fake.done)
			}()
			close(started)
			return fake
		},
	})

	coord := turn.NewCoordinator(store, stubNodeResolver{rt: &stubNodeRuntime{tgt: &stubTarget{}}}, reg, nil, nil)
	ctx := context.Background()

	replyRef := &protocol.TurnReplyRef{
		TurnID:     "turn-prev",
		MessageKey: "assistant",
		SenderName: "aaa",
		Preview:    "TON-5 smoke test passed",
	}

	first, err := coord.SendOrSteer(ctx, "thr-reply", turn.StartTurnInput{
		Message: "cool",
		ReplyTo: replyRef,
	})
	if err != nil || first.Turn == nil {
		t.Fatalf("first SendOrSteer: %+v %v", first, err)
	}
	waitStarted(t, started)
	if first.Turn.UserMessage != "cool" {
		t.Fatalf("persisted UserMessage must stay clean, got %q", first.Turn.UserMessage)
	}
	if first.Turn.ReplyTo == nil || *first.Turn.ReplyTo != *replyRef {
		t.Fatalf("turn.ReplyTo=%+v, want %+v", first.Turn.ReplyTo, replyRef)
	}

	// Send a second message while the first turn is running: it becomes a steer carrying ReplyTo.
	steerRef := &protocol.TurnReplyRef{
		TurnID:     first.Turn.ID,
		MessageKey: "user",
		SenderName: "Alice",
		Preview:    "cool",
	}
	second, err := coord.SendOrSteer(ctx, "thr-reply", turn.StartTurnInput{
		Message: "also check dark mode",
		ReplyTo: steerRef,
	})
	if err != nil || second.Steer == nil {
		t.Fatalf("second SendOrSteer should steer: %+v %v", second, err)
	}

	mu.Lock()
	harnessSteerText := activeFake.steers[second.Steer.SteerID]
	fakeRef := activeFake
	mu.Unlock()
	if harnessSteerText != "[Replying to Alice: cool]\nalso check dark mode" {
		t.Fatalf("harness steer text = %q, want reply context prefix", harnessSteerText)
	}

	fakeRef.consume(second.Steer.SteerID)
	close(release)
	if err := coord.WaitThreadIdle(ctx, "thr-reply"); err != nil {
		t.Fatalf("WaitThreadIdle: %v", err)
	}

	mu.Lock()
	gotPrompts := append([]string(nil), prompts...)
	mu.Unlock()
	if len(gotPrompts) != 1 || !strings.Contains(gotPrompts[0], "[Replying to aaa: TON-5 smoke test passed]\ncool") {
		t.Fatalf("harness prompt missing reply context: %q", gotPrompts)
	}

	evs, _ := store.ListEventsAfterSeq(ctx, "thr-reply", 0, 100)
	var sawStarted, sawSteered bool
	for _, e := range evs {
		if e.Type == "turn_started" && e.Event.TurnID == first.Turn.ID {
			if e.Event.ReplyTo == nil || *e.Event.ReplyTo != *replyRef {
				t.Fatalf("turn_started ReplyTo=%+v, want %+v", e.Event.ReplyTo, replyRef)
			}
			if e.Event.UserMessage != "cool" {
				t.Fatalf("turn_started UserMessage=%q, want clean 'cool'", e.Event.UserMessage)
			}
			sawStarted = true
		}
		if e.Type == "turn_steered" && e.Event.SteerID == second.Steer.SteerID {
			if e.Event.ReplyTo == nil || *e.Event.ReplyTo != *steerRef {
				t.Fatalf("turn_steered ReplyTo=%+v, want %+v", e.Event.ReplyTo, steerRef)
			}
			if e.Event.Text != "also check dark mode" || e.Event.SteerText != "also check dark mode" {
				t.Fatalf("turn_steered text must stay clean, got text=%q steerText=%q", e.Event.Text, e.Event.SteerText)
			}
			sawSteered = true
		}
	}
	if !sawStarted || !sawSteered {
		t.Fatalf("missing events: sawStarted=%v sawSteered=%v", sawStarted, sawSteered)
	}

	blocks, _ := store.ListBlocks(ctx, "thr-reply")
	var sawSteerBlock bool
	for _, blk := range blocks {
		if blk.Kind == protocol.BlockKindSteer && blk.SteerID == second.Steer.SteerID {
			if blk.ReplyTo == nil || *blk.ReplyTo != *steerRef {
				t.Fatalf("steer block ReplyTo=%+v, want %+v", blk.ReplyTo, steerRef)
			}
			if blk.Text != "also check dark mode" {
				t.Fatalf("steer block text=%q, want clean text", blk.Text)
			}
			sawSteerBlock = true
		}
	}
	if !sawSteerBlock {
		t.Fatal("expected persisted steer block with ReplyTo")
	}
}

func TestWorkstreamQueuedReplyPreservesReplyToAndPromptContext(t *testing.T) {
	qStore := &queueMemStore{memStore: newMemStore()}
	qStore.threads["ws-reply"] = protocol.Thread{
		ID:              "ws-reply",
		WorkspaceID:     "default",
		TargetID:        "local-target",
		Title:           "Billing v2",
		TitleSource:     "user",
		IsCaptain:       true,
		CaptainKind:     protocol.CaptainKindWorkstream,
		CreatedByUserID: "u-alice",
		EditorUserIDs:   []string{"u-bob"},
		Harness:         protocol.HarnessClaudeCode,
		Status:          protocol.ThreadStatusIdle,
	}

	var mu sync.Mutex
	var prompts []string
	releaseFirst := make(chan struct{})
	secondStarted := make(chan struct{}, 1)
	callNum := 0
	reg := harness.NewRegistry(nil)
	reg.Register(&steerableFakeRunner{
		id: protocol.HarnessClaudeCode,
		onTurn: func(_ context.Context, req harness.TurnRequest, cb harness.Callbacks) *steerableFakeTurn {
			mu.Lock()
			callNum++
			n := callNum
			prompts = append(prompts, req.Prompt)
			mu.Unlock()
			fake := &steerableFakeTurn{
				steers:   map[string]string{},
				consumed: map[string]bool{},
				cb:       cb,
				turnID:   req.TurnID,
				done:     make(chan struct{}),
			}
			go func() {
				if n == 1 {
					<-releaseFirst
				} else {
					secondStarted <- struct{}{}
				}
				fake.out = &harness.TurnOutcome{}
				close(fake.done)
			}()
			return fake
		},
	})

	coord := turn.NewCoordinator(qStore, stubNodeResolver{rt: &stubNodeRuntime{tgt: &stubTarget{}}}, reg, nil, nil)
	coord.SetWorkstreamPeopleProvider(func(_ context.Context, _ protocol.Thread) []turn.WorkstreamPerson {
		return []turn.WorkstreamPerson{
			{UserID: "u-alice", Name: "Alice", Owner: true},
			{UserID: "u-bob", Name: "Bob"},
		}
	})
	ctx := context.Background()

	// Alice starts a turn.
	r1, err := coord.SendOrQueue(ctx, "ws-reply", turn.StartTurnInput{
		UserID:  "u-alice",
		Message: "kick off deploy",
	})
	if err != nil || r1.Turn == nil {
		t.Fatalf("alice SendOrQueue: %+v %v", r1, err)
	}

	// While Alice's turn runs, Bob replies to Alice's turn -> queued on the server.
	bobReply := &protocol.TurnReplyRef{
		TurnID:     r1.Turn.ID,
		MessageKey: "user",
		SenderName: "Alice",
		Preview:    "kick off deploy",
	}
	r2, err := coord.SendOrQueue(ctx, "ws-reply", turn.StartTurnInput{
		UserID:  "u-bob",
		Message: "hold on, run migrations first",
		ReplyTo: bobReply,
	})
	if err != nil || r2.Queued == nil {
		t.Fatalf("bob SendOrQueue should queue: %+v %v", r2, err)
	}
	if r2.Queued.ReplyTo == nil || *r2.Queued.ReplyTo != *bobReply {
		t.Fatalf("queued ReplyTo=%+v, want %+v", r2.Queued.ReplyTo, bobReply)
	}

	// Finish Alice's turn -> Bob's queued message drains as a new turn with ReplyTo + prompt context!
	close(releaseFirst)
	<-secondStarted
	if err := coord.WaitThreadIdle(ctx, "ws-reply"); err != nil {
		t.Fatalf("WaitThreadIdle: %v", err)
	}

	turns, _ := qStore.ListTurns(ctx, "ws-reply")
	if len(turns) != 2 {
		t.Fatalf("expected 2 turns, got %d", len(turns))
	}
	bobTurn := turns[1]
	if bobTurn.UserMessage != "hold on, run migrations first" {
		t.Fatalf("bobTurn.UserMessage=%q, want clean message", bobTurn.UserMessage)
	}
	if bobTurn.ReplyTo == nil || *bobTurn.ReplyTo != *bobReply {
		t.Fatalf("bobTurn.ReplyTo=%+v, want %+v", bobTurn.ReplyTo, bobReply)
	}

	mu.Lock()
	gotPrompts := append([]string(nil), prompts...)
	mu.Unlock()
	if len(gotPrompts) != 2 {
		t.Fatalf("expected 2 prompts, got %d", len(gotPrompts))
	}
	wantSuffix := "[from Bob]\n[Replying to Alice: kick off deploy]\nhold on, run migrations first"
	if !strings.Contains(gotPrompts[1], wantSuffix) {
		t.Fatalf("drained workstream prompt=%q, want %q", gotPrompts[1], wantSuffix)
	}
}
