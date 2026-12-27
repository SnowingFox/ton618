package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/SnowingFox/ton618/server/internal/config"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// Whoever asks for the last turns only (TON-540) still learns what waits or runs in the older ones, and how much there is.
func TestThreadWindowNamesWhatIsOpenInOlderTurns(t *testing.T) {
	store := openAPITestDB(t)
	router := NewServer(Dependencies{Config: config.Load(), DB: store}).Router()
	ctx := context.Background()
	th, err := store.CreateThread(ctx, protocol.Thread{WorkspaceID: db.DefaultWorkspaceID, TargetID: db.DefaultLocalTargetID, Title: "open", Harness: protocol.HarnessClaudeCode})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.DeleteThread(context.Background(), th.ID) })
	task := func(id string, status protocol.BackgroundTaskStatus) protocol.ChatBlock {
		return protocol.ChatBlock{ID: th.ID + id, Kind: protocol.BlockKindTask, Task: &protocol.BackgroundTask{ID: id, TaskID: id, ThreadID: th.ID, Kind: protocol.BackgroundTaskShell, Status: status}}
	}
	var seq int64
	for _, blocks := range [][]protocol.ChatBlock{
		{
			{ID: th.ID + "asked", Kind: protocol.BlockKindQuestion, QuestionID: "asked", Status: "pending"},
			{ID: th.ID + "answered", Kind: protocol.BlockKindQuestion, QuestionID: "answered", Status: "answered"},
			{ID: th.ID + "plan", Kind: protocol.BlockKindPlan, PlanID: "plan", Status: "proposed"},
			{ID: th.ID + "allowed", Kind: protocol.BlockKindApproval, ApprovalID: "allowed", Status: "approved"},
			task("runs", protocol.BackgroundTaskRunning), task("done", protocol.BackgroundTaskCompleted),
		},
		{{ID: th.ID + "text", Kind: protocol.BlockKindText, Content: "Hello"}, task("here", protocol.BackgroundTaskRunning)},
	} {
		turn, err := store.CreateTurn(ctx, protocol.TurnRecord{ThreadID: th.ID, UserMessage: "Go on", Harness: protocol.HarnessClaudeCode, Status: protocol.TurnStatusCompleted})
		if err != nil {
			t.Fatal(err)
		}
		for _, b := range blocks {
			seq++
			b.ThreadID, b.TurnID, b.Seq = th.ID, turn.ID, seq
			if _, err := store.UpsertBlock(ctx, b); err != nil {
				t.Fatal(err)
			}
		}
	}
	get := func(query string) (d protocol.ThreadDetail) {
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/threads/"+th.ID+query, nil))
		if rec.Code != http.StatusOK {
			t.Fatalf("%s: %d %s", query, rec.Code, rec.Body.String())
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &d); err != nil {
			t.Fatal(err)
		}
		return d
	}

	d := get("?limitTurns=1&includeOpen=1")
	var open []string
	for _, b := range d.OpenBlocks {
		open = append(open, b.ID[len(th.ID):])
	}
	if len(open) != 3 || open[0] != "asked" || open[1] != "plan" || open[2] != "runs" {
		t.Errorf("open in older turns: %v, want asked, plan, runs", open)
	}
	if len(d.Turns) != 1 || len(d.Blocks) != 2 || d.TotalTurns != 2 || d.TotalBlocks != 8 || d.TotalTasks != 3 {
		t.Errorf("%d turns, %d blocks of %d turns, %d blocks, %d tasks", len(d.Turns), len(d.Blocks), d.TotalTurns, d.TotalBlocks, d.TotalTasks)
	}
	if d := get("?limitTurns=1"); d.OpenBlocks != nil || d.TotalBlocks != 0 {
		t.Errorf("not asked for: %d open blocks, %d in total", len(d.OpenBlocks), d.TotalBlocks)
	}
	if d := get(""); len(d.Turns) != 2 || len(d.Blocks) != 8 {
		t.Errorf("without a limit: %d turns, %d blocks, want all", len(d.Turns), len(d.Blocks))
	}
}
