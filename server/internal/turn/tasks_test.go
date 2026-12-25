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

func TestAnEarlierTasksUpdateHasNoToken(t *testing.T) {
	store := newMemStore()
	store.threads["th"] = protocol.Thread{ID: "th", WorkspaceID: "default", TargetID: "local-target", Title: "T", TitleSource: "user", Harness: protocol.HarnessClaudeCode, Status: protocol.ThreadStatusIdle}
	reg := harness.NewRegistry(nil)
	reg.Register(&fakeRunner{id: protocol.HarnessClaudeCode, run: func(_ context.Context, req harness.TurnRequest, cb harness.Callbacks) (*harness.TurnOutcome, error) {
		prior := cb.LookupTask("k", "")
		if prior == nil {
			cb.OnEvent(protocol.StreamEvent{Type: "task_started", TurnID: req.TurnID, TaskID: "k", Task: &protocol.BackgroundTask{ID: "k", Title: "build", Status: protocol.BackgroundTaskRunning}})
			return &harness.TurnOutcome{}, nil
		}
		prior.Summary = "it is " + ownToken
		cb.UpdatePriorTask(*prior, protocol.StreamEvent{Type: "task_completed", TaskID: "k", Status: "stopped", Summary: prior.Summary, Task: prior})
		return &harness.TurnOutcome{}, nil
	}})
	c := turn.NewCoordinator(store, stubNodeResolver{rt: &stubNodeRuntime{tgt: &stubTarget{}}}, reg, nil, nil)
	for _, message := range []string{"one", "two"} {
		if _, err := c.StartTurn(context.Background(), "th", turn.StartTurnInput{Message: message}); err != nil {
			t.Fatal(err)
		}
		_ = c.WaitThreadIdle(context.Background(), "th")
	}
	hidden(t, "the earlier task", seen(t, store, "th"))
}

func TestResumeTaskStartsTurnWithSendMessagePrompt(t *testing.T) {
	store := newMemStore()
	store.threads["thr-rs"] = protocol.Thread{ID: "thr-rs", WorkspaceID: "default", TargetID: "local-target",
		Title: "T", TitleSource: "user", Harness: protocol.HarnessClaudeCode, Status: protocol.ThreadStatusIdle}
	ctx := context.Background()
	mkTask := func(id string, task protocol.BackgroundTask) {
		task.ID = id
		_, _ = store.UpsertBlock(ctx, protocol.ChatBlock{ID: "task-" + id, ThreadID: "thr-rs", TurnID: "turn-old",
			Kind: protocol.BlockKindTask, Task: &task})
	}
	mkTask("toolu_A", protocol.BackgroundTask{Kind: protocol.BackgroundTaskSubagent, Title: "Explore git",
		AgentID: "a158", Status: protocol.BackgroundTaskStopped, Interrupted: true, Resumable: true})
	mkTask("toolu_B", protocol.BackgroundTask{Kind: protocol.BackgroundTaskSubagent, Title: "No id", Status: protocol.BackgroundTaskStopped})
	mkTask("toolu_C", protocol.BackgroundTask{Kind: protocol.BackgroundTaskShell, Title: "npm test", AgentID: "x", Status: protocol.BackgroundTaskStopped})

	var prompts []string
	reg := harness.NewRegistry(nil)
	reg.Register(&fakeRunner{
		id: protocol.HarnessClaudeCode,
		run: func(_ context.Context, req harness.TurnRequest, _ harness.Callbacks) (*harness.TurnOutcome, error) {
			prompts = append(prompts, req.Prompt)
			return &harness.TurnOutcome{}, nil
		},
	})
	coord := turn.NewCoordinator(store, stubNodeResolver{rt: &stubNodeRuntime{tgt: &stubTarget{}}}, reg, nil, nil)

	for _, id := range []string{"toolu_B", "toolu_C"} {
		if _, err := coord.ResumeTask(ctx, "thr-rs", id, ""); !errors.Is(err, turn.ErrTaskNotResumable) {
			t.Fatalf("%s: expected ErrTaskNotResumable, got %v", id, err)
		}
	}
	if _, err := coord.ResumeTask(ctx, "thr-rs", "nope", ""); !errors.Is(err, turn.ErrTaskNotFound) {
		t.Fatalf("expected ErrTaskNotFound, got %v", err)
	}

	// A bare row an older build keyed by the agent id (restart replay) must not shadow the
	// real task that owns the agent id.
	_, _ = store.UpsertBlock(ctx, protocol.ChatBlock{ID: "task-a158", ThreadID: "thr-rs", TurnID: "turn-replay",
		Kind: protocol.BlockKindTask, Task: &protocol.BackgroundTask{ID: "a158", TaskID: "a158",
			Kind: protocol.BackgroundTaskSubagent, Title: "Subagent", Status: protocol.BackgroundTaskStopped}})

	// Resolvable by the native agent id as well as the task id.
	res, err := coord.ResumeTask(ctx, "thr-rs", "a158", "also check the tests")
	if err != nil {
		t.Fatal(err)
	}
	_ = coord.WaitThreadIdle(ctx, "thr-rs")
	if res.TaskID != "toolu_A" || res.Send.Turn == nil || res.Send.Steer != nil {
		t.Fatalf("expected a new turn for task toolu_A, got %+v", res)
	}
	want := `Resume the background subagent "Explore git" (agentId a158) using the SendMessage tool (to: "a158") and continue its work: also check the tests.`
	if len(prompts) != 1 || !strings.Contains(prompts[0], want) {
		t.Fatalf("unexpected resume prompt: %q", prompts)
	}
}

// A nested child subagent still running when the harness process exits is finalized like a
// top-level one: stopped, interrupted, resumable (it has an agent id), still linked to its parent.
func TestNestedChildTaskInterruptedOnExit(t *testing.T) {
	store := newMemStore()
	store.threads["thr-nc"] = protocol.Thread{ID: "thr-nc", WorkspaceID: "default", TargetID: "local-target",
		Title: "T", TitleSource: "user", Harness: protocol.HarnessClaudeCode, Status: protocol.ThreadStatusIdle}
	reg := harness.NewRegistry(nil)
	reg.Register(&fakeRunner{
		id: protocol.HarnessClaudeCode,
		run: func(_ context.Context, req harness.TurnRequest, cb harness.Callbacks) (*harness.TurnOutcome, error) {
			cb.OnEvent(protocol.StreamEvent{Type: "task_started", TurnID: req.TurnID, TaskID: "toolu_P", CallID: "toolu_P", BlockID: "task-toolu_P",
				Task: &protocol.BackgroundTask{ID: "toolu_P", Kind: protocol.BackgroundTaskSubagent, Title: "Parent", AgentID: "aP", Status: protocol.BackgroundTaskRunning}})
			cb.OnEvent(protocol.StreamEvent{Type: "task_started", TurnID: req.TurnID, TaskID: "toolu_C", CallID: "toolu_C", BlockID: "task-toolu_C",
				Task: &protocol.BackgroundTask{ID: "toolu_C", Kind: protocol.BackgroundTaskSubagent, Title: "Child", AgentID: "aC",
					ParentTaskID: "toolu_P", Status: protocol.BackgroundTaskRunning}})
			return &harness.TurnOutcome{FinalText: "waiting"}, nil
		},
	})
	coord := turn.NewCoordinator(store, stubNodeResolver{rt: &stubNodeRuntime{tgt: &stubTarget{}}}, reg, nil, nil)
	if _, err := coord.StartTurn(context.Background(), "thr-nc", turn.StartTurnInput{Message: "go"}); err != nil {
		t.Fatal(err)
	}
	_ = coord.WaitThreadIdle(context.Background(), "thr-nc")
	blocks, _ := store.ListBlocks(context.Background(), "thr-nc")
	var child *protocol.BackgroundTask
	for _, b := range blocks {
		if b.Kind == protocol.BlockKindTask && b.Task != nil && b.Task.ID == "toolu_C" {
			child = b.Task
		}
	}
	if child == nil || child.Status != protocol.BackgroundTaskStopped || !child.Interrupted || !child.Resumable || child.ParentTaskID != "toolu_P" {
		t.Fatalf("nested child not finalized like a top-level subagent: %+v", child)
	}
}
