package turn_test

import (
	"context"
	"testing"

	"github.com/SnowingFox/ton618/server/internal/harness"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/turn"
)

// Turn 1 ends with a background subagent still running (process exited): the row becomes
// interrupted + resumable. Turn 2 (resumed session) replays a notification for it: the harness
// resolves it through LookupTask and the coordinator updates the turn-1 block in place.
func TestPriorTaskInterruptedThenUpdatedInPlace(t *testing.T) {
	store := newMemStore()
	store.threads["thr-pt"] = protocol.Thread{ID: "thr-pt", WorkspaceID: "default", TargetID: "local-target",
		Title: "T", TitleSource: "user", Harness: protocol.HarnessClaudeCode, Status: protocol.ThreadStatusIdle}

	call := 0
	reg := harness.NewRegistry(nil)
	reg.Register(&fakeRunner{
		id: protocol.HarnessClaudeCode,
		run: func(_ context.Context, req harness.TurnRequest, cb harness.Callbacks) (*harness.TurnOutcome, error) {
			call++
			if call == 1 {
				cb.OnEvent(protocol.StreamEvent{Type: "task_started", TurnID: req.TurnID, TaskID: "toolu_A", CallID: "toolu_A",
					Task: &protocol.BackgroundTask{ID: "toolu_A", Kind: protocol.BackgroundTaskSubagent, Title: "Explore git", AgentID: "a158df415d67ee954", Status: protocol.BackgroundTaskRunning}})
				return &harness.TurnOutcome{FinalText: "waiting"}, nil
			}
			prior := cb.LookupTask("a158df415d67ee954", "")
			if prior == nil || prior.ID != "toolu_A" {
				t.Errorf("LookupTask by agent id failed: %+v", prior)
				return &harness.TurnOutcome{}, nil
			}
			if byTitle := cb.LookupTask("unknown-id", "Explore git"); byTitle == nil || byTitle.ID != "toolu_A" {
				t.Errorf("LookupTask by title failed: %+v", byTitle)
			}
			upd := *prior
			upd.Summary = "Didn't finish before the previous session ended"
			cb.UpdatePriorTask(upd, protocol.StreamEvent{Type: "task_completed", TaskID: upd.ID, Status: "stopped", Summary: upd.Summary, Task: &upd})
			return &harness.TurnOutcome{}, nil
		},
	})
	coord := turn.NewCoordinator(store, stubNodeResolver{rt: &stubNodeRuntime{tgt: &stubTarget{}}}, reg, nil, nil)

	t1, err := coord.StartTurn(context.Background(), "thr-pt", turn.StartTurnInput{Message: "one"})
	if err != nil {
		t.Fatal(err)
	}
	_ = coord.WaitThreadIdle(context.Background(), "thr-pt")

	findTask := func() protocol.ChatBlock {
		blocks, _ := store.ListBlocks(context.Background(), "thr-pt")
		var out []protocol.ChatBlock
		for _, b := range blocks {
			if b.Kind == protocol.BlockKindTask {
				out = append(out, b)
			}
		}
		if len(out) != 1 {
			t.Fatalf("expected exactly one task row, got %d: %+v", len(out), out)
		}
		return out[0]
	}
	blk := findTask()
	if blk.TurnID != t1.ID || blk.Task.Status != protocol.BackgroundTaskStopped || !blk.Task.Interrupted || !blk.Task.Resumable {
		t.Fatalf("open subagent at process exit should be stopped+interrupted+resumable: %+v", blk.Task)
	}

	if _, err := coord.StartTurn(context.Background(), "thr-pt", turn.StartTurnInput{Message: "two"}); err != nil {
		t.Fatal(err)
	}
	_ = coord.WaitThreadIdle(context.Background(), "thr-pt")
	blk = findTask()
	if blk.TurnID != t1.ID || blk.Task.Summary != "Didn't finish before the previous session ended" || !blk.Task.Resumable {
		t.Fatalf("prior task should be updated in place on its original turn: %+v", blk)
	}
}
