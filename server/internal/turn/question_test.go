package turn_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/harness"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/turn"
)

func TestCoordinatorPendingQuestionResolvedSkippedOnCancel(t *testing.T) {
	store := newMemStore()
	store.threads["thr-q-cancel"] = protocol.Thread{
		ID:          "thr-q-cancel",
		WorkspaceID: "default",
		TargetID:    "local-target",
		Cwd:         "/tmp",
		Harness:     protocol.HarnessClaudeCode,
		Status:      protocol.ThreadStatusIdle,
	}

	questionPrompted := make(chan string, 1)
	questionUnblocked := make(chan struct{})

	reg := harness.NewRegistry(nil)
	reg.Register(&fakeRunner{
		id: protocol.HarnessClaudeCode,
		run: func(ctx context.Context, _ harness.TurnRequest, cb harness.Callbacks) (*harness.TurnOutcome, error) {
			go func() { questionPrompted <- "q-cancel-1" }()
			_, skipped, err := cb.OnQuestion(ctx, harness.QuestionRequest{
				QuestionID: "q-cancel-1",
				Questions: []protocol.QuestionItem{
					{
						ID:         "color",
						Header:     "Color",
						Prompt:     "Pick a color",
						AllowOther: true,
						Options:    []protocol.QuestionOption{{Label: "Red"}, {Label: "Green"}},
					},
				},
			})
			close(questionUnblocked)
			if !skipped || err == nil {
				return &harness.TurnOutcome{ErrorMessage: "expected question skipped on cancel"}, nil
			}
			return &harness.TurnOutcome{Cancelled: true}, nil
		},
	})

	coord := turn.NewCoordinator(store, stubNodeResolver{rt: &stubNodeRuntime{tgt: &stubTarget{}}}, reg, nil, nil)
	if _, err := coord.StartTurn(context.Background(), "thr-q-cancel", turn.StartTurnInput{Message: "Ask and cancel"}); err != nil {
		t.Fatalf("StartTurn failed: %v", err)
	}

	<-questionPrompted
	// Wait for thread status to enter awaiting_question.
	deadline := time.Now().Add(2 * time.Second)
	for {
		thr, _ := store.GetThread(context.Background(), "thr-q-cancel")
		if thr.Status == protocol.ThreadStatusAwaitingQuestion {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for awaiting_question, got %s", thr.Status)
		}
		time.Sleep(10 * time.Millisecond)
	}

	if err := coord.CancelTurn(context.Background(), "thr-q-cancel"); err != nil {
		t.Fatalf("CancelTurn failed: %v", err)
	}

	select {
	case <-questionUnblocked:
	case <-time.After(2 * time.Second):
		t.Fatal("pending OnQuestion callback was not unblocked on cancel")
	}

	if err := coord.WaitThreadIdle(context.Background(), "thr-q-cancel"); err != nil {
		t.Fatalf("WaitThreadIdle failed: %v", err)
	}

	thr, _ := store.GetThread(context.Background(), "thr-q-cancel")
	if thr.Status != protocol.ThreadStatusIdle {
		t.Fatalf("expected thread status idle after cancel, got %s", thr.Status)
	}

	// Verify both question_requested and question_answered(skipped) were emitted and the persisted block is skipped.
	events, _ := store.ListEventsAfterSeq(context.Background(), "thr-q-cancel", 0, 100)
	var sawRequested, sawSkippedAnswered bool
	for _, ev := range events {
		if ev.Type == "question_requested" && ev.Event.QuestionID == "q-cancel-1" {
			sawRequested = true
		}
		if ev.Type == "question_answered" && ev.Event.QuestionID == "q-cancel-1" && ev.Event.Status == string(protocol.QuestionSkipped) {
			sawSkippedAnswered = true
		}
	}
	if !sawRequested || !sawSkippedAnswered {
		t.Fatalf("expected question_requested and question_answered(skipped), got requested=%v skippedAnswered=%v", sawRequested, sawSkippedAnswered)
	}

	blocks, _ := store.ListBlocks(context.Background(), "thr-q-cancel")
	var foundBlock *protocol.ChatBlock
	for i := range blocks {
		if blocks[i].Kind == protocol.BlockKindQuestion && blocks[i].QuestionID == "q-cancel-1" {
			foundBlock = &blocks[i]
			break
		}
	}
	if foundBlock == nil || foundBlock.Status != string(protocol.QuestionSkipped) {
		t.Fatalf("expected persisted question block status=skipped, got %+v", foundBlock)
	}
}

func TestCoordinatorQuestionStatusTransitionsRunningThenIdle(t *testing.T) {
	store := newMemStore()
	store.threads["thr-q-status"] = protocol.Thread{
		ID:          "thr-q-status",
		WorkspaceID: "default",
		TargetID:    "local-target",
		Cwd:         "/tmp",
		Harness:     protocol.HarnessCodex,
		Status:      protocol.ThreadStatusIdle,
	}

	questionPrompted := make(chan string, 1)
	allowFinish := make(chan struct{})
	statusAfterAnswer := make(chan protocol.ThreadStatus, 1)

	reg := harness.NewRegistry(nil)
	reg.Register(&fakeRunner{
		id: protocol.HarnessCodex,
		run: func(ctx context.Context, _ harness.TurnRequest, cb harness.Callbacks) (*harness.TurnOutcome, error) {
			go func() { questionPrompted <- "q-status-1" }()
			ans, skipped, err := cb.OnQuestion(ctx, harness.QuestionRequest{
				QuestionID: "q-status-1",
				Questions: []protocol.QuestionItem{
					{ID: "color", Prompt: "Color?", Options: []protocol.QuestionOption{{Label: "Red"}, {Label: "Green"}}},
				},
			})
			if err != nil || skipped || len(ans["color"]) != 1 || ans["color"][0] != "Green" {
				return &harness.TurnOutcome{ErrorMessage: "unexpected answer"}, nil
			}
			thr, _ := store.GetThread(context.Background(), "thr-q-status")
			statusAfterAnswer <- thr.Status
			<-allowFinish
			return &harness.TurnOutcome{FinalText: "done"}, nil
		},
	})

	coord := turn.NewCoordinator(store, stubNodeResolver{rt: &stubNodeRuntime{tgt: &stubTarget{}}}, reg, nil, nil)
	if _, err := coord.StartTurn(context.Background(), "thr-q-status", turn.StartTurnInput{Message: "Ask"}); err != nil {
		t.Fatalf("StartTurn failed: %v", err)
	}

	qID := <-questionPrompted
	deadline := time.Now().Add(2 * time.Second)
	for {
		thr, _ := store.GetThread(context.Background(), "thr-q-status")
		if thr.Status == protocol.ThreadStatusAwaitingQuestion {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("expected awaiting_question, got %s", thr.Status)
		}
		time.Sleep(10 * time.Millisecond)
	}

	// The status changes a moment before the turn waits for the answer.
	for {
		err := coord.AnswerQuestion(context.Background(), "thr-q-status", qID, protocol.QuestionAnswers{"color": "Green"}, false)
		if err == nil {
			break
		}
		if !errors.Is(err, turn.ErrPendingNotFound) || time.Now().After(deadline) {
			t.Fatalf("AnswerQuestion failed: %v", err)
		}
		time.Sleep(10 * time.Millisecond)
	}

	st := <-statusAfterAnswer
	if st != protocol.ThreadStatusRunning {
		t.Fatalf("expected thread status running immediately after AnswerQuestion, got %s", st)
	}

	close(allowFinish)
	if err := coord.WaitThreadIdle(context.Background(), "thr-q-status"); err != nil {
		t.Fatalf("WaitThreadIdle failed: %v", err)
	}
	thr, _ := store.GetThread(context.Background(), "thr-q-status")
	if thr.Status != protocol.ThreadStatusIdle {
		t.Fatalf("expected thread status idle after turn end, got %s", thr.Status)
	}
}
