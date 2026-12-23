package db_test

import (
	"context"
	"testing"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// A server is lost during a hot reload. Its turns end, and nothing else in those threads or in others.
func TestALostServersTurnsEndAndNoOthers(t *testing.T) {
	store := openTestDB(t)
	ctx := context.Background()
	start := func(th protocol.Thread, message string) string {
		t.Helper()
		tr, err := store.StartThreadTurn(ctx, protocol.TurnRecord{ThreadID: th.ID, UserMessage: message, Status: protocol.TurnStatusRunning}, nil, nil)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := store.UpsertBlock(ctx, protocol.ChatBlock{ID: "tool-" + tr.ID, ThreadID: th.ID, TurnID: tr.ID, Kind: protocol.BlockKindToolCall, Status: "running"}); err != nil {
			t.Fatal(err)
		}
		return tr.ID
	}
	want := func(what string, th protocol.Thread, status protocol.ThreadStatus, turns map[string]protocol.TurnStatus) {
		t.Helper()
		got, err := store.GetThread(ctx, th.ID)
		if err != nil || got.Status != status {
			t.Errorf("%s: the thread is %s, want %s (%v)", what, got.Status, status, err)
		}
		blocks, err := store.ListBlocks(ctx, th.ID)
		if err != nil {
			t.Fatal(err)
		}
		tools := map[string]string{}
		for _, b := range blocks {
			tools[b.TurnID] = b.Status
		}
		for id, status := range turns {
			tool := map[protocol.TurnStatus]string{protocol.TurnStatusRunning: "running", protocol.TurnStatusCancelled: "cancelled"}[status]
			if tr, err := store.GetTurn(ctx, id); err != nil || tr.Status != status || tools[id] != tool {
				t.Errorf("%s: %q is %s with a tool that is %s, want %s (%v)", what, tr.UserMessage, tr.Status, tools[id], status, err)
			}
		}
	}

	busy, plain, other, empty := newWorkstreamRow(t, store, db.DefaultWorkspaceID), newWorkstreamRow(t, store, db.DefaultWorkspaceID), newWorkstreamRow(t, store, db.DefaultWorkspaceID), newWorkstreamRow(t, store, db.DefaultWorkspaceID)
	lost, newer := start(busy, "the lost server's"), start(busy, "newer")
	last, elsewhere := start(plain, "only its thread is known"), start(other, "another server's")
	// A thread that says running and has no turn at all must not match every other one like it.
	if err := store.UpdateThreadStatus(ctx, empty.ID, protocol.ThreadStatusRunning); err != nil {
		t.Fatal(err)
	}
	nothing := newWorkstreamRow(t, store, db.DefaultWorkspaceID)

	stats, err := store.ReconcileOrphanedTurns(ctx, map[string]string{busy.ID: lost, plain.ID: "", nothing.ID: ""})
	if err != nil || stats.TurnsCancelled != 2 || stats.ThreadsReset != 1 || stats.ToolCallsStopped != 2 {
		t.Errorf("stats %+v, %v", stats, err)
	}
	want("a newer turn runs", busy, protocol.ThreadStatusRunning, map[string]protocol.TurnStatus{lost: protocol.TurnStatusCancelled, newer: protocol.TurnStatusRunning})
	want("its last turn was lost", plain, protocol.ThreadStatusIdle, map[string]protocol.TurnStatus{last: protocol.TurnStatusCancelled})
	want("another thread", other, protocol.ThreadStatusRunning, map[string]protocol.TurnStatus{elsewhere: protocol.TurnStatusRunning})
	want("a thread without turns", empty, protocol.ThreadStatusRunning, nil)
	if stats, err := store.ReconcileOrphanedTurns(ctx, nil); err != nil || stats.TurnsCancelled != 0 {
		t.Errorf("no turns: %+v, %v", stats, err)
	}
}
