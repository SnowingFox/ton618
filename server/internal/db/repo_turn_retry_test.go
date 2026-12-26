package db_test

import (
	"context"
	"errors"
	"slices"
	"sync"
	"testing"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// TON-535: a failed turn runs again in its place, and nothing newer is ever removed for it.
func TestAFailedTurnIsReplacedOnlyWhileItIsTheLast(t *testing.T) {
	store := openTestDB(t)
	ctx := context.Background()
	turnOf := func(th, text string, status protocol.TurnStatus) protocol.TurnRecord {
		t.Helper()
		tr, err := store.StartThreadTurn(ctx, protocol.TurnRecord{ThreadID: th, UserMessage: text, Status: status}, nil, nil)
		if err != nil {
			t.Fatal(err)
		}
		return tr
	}
	block := func(kind protocol.BlockKind, b protocol.ChatBlock) func(string, string) {
		return func(th, id string) {
			b.ID, b.ThreadID, b.TurnID, b.Kind, b.Seq = "b-"+id, th, id, kind, 5
			if _, err := store.UpsertBlock(ctx, b); err != nil {
				t.Fatal(err)
			}
		}
	}
	file := []protocol.TurnAttachment{{ID: "f", Kind: "file", Name: "notes.txt"}}
	for name, tc := range map[string]struct {
		holds func(th, turnID string)
		ok    bool
	}{
		"why it failed":         {block(protocol.BlockKindError, protocol.ChatBlock{Message: "disabled"}), true},
		"that turns came along": {block(protocol.BlockKindToolCall, protocol.ChatBlock{ToolName: protocol.CarryoverToolName}), true},
		"a message added to it": {block(protocol.BlockKindSteer, protocol.ChatBlock{Text: "Keep the examples"}), false},
		"a file added to it":    {block(protocol.BlockKindSteer, protocol.ChatBlock{Attachments: file}), false},
		"words of the agent":    {block(protocol.BlockKindText, protocol.ChatBlock{Content: "I start"}), false},
		"a step of the agent":   {block(protocol.BlockKindToolCall, protocol.ChatBlock{ToolName: "Bash"}), false},
		"a message without a block": {func(th, id string) {
			if _, err := store.AppendEvent(ctx, th, id, "turn_steered", protocol.StreamEvent{Type: "turn_steered", TurnID: id, Attachments: file}); err != nil {
				t.Fatal(err)
			}
		}, false},
	} {
		th := newWorkstreamRow(t, store, db.DefaultWorkspaceID)
		old := turnOf(th.ID, "again", protocol.TurnStatusFailed)
		tc.holds(th.ID, old.ID)
		_, err := store.StartThreadTurn(ctx, protocol.TurnRecord{ThreadID: th.ID, UserMessage: "again", Status: protocol.TurnStatusRunning, Replaces: old.ID}, nil, nil)
		_, gone := store.GetTurn(ctx, old.ID)
		if tc.ok && (err != nil || !errors.Is(gone, db.ErrNotFound)) || !tc.ok && (!errors.Is(err, db.ErrTurnHasMore) || gone != nil) {
			t.Errorf("a turn that holds %s: %v, the old one %v", name, err, gone)
		}
	}
	for name, tc := range map[string]struct {
		last  protocol.TurnStatus
		after func(th string)
		ok    bool
	}{
		"it is the last":       {protocol.TurnStatusFailed, func(string) {}, true},
		"a newer turn runs":    {protocol.TurnStatusFailed, func(th string) { turnOf(th, "newer", protocol.TurnStatusRunning) }, false},
		"a newer turn is done": {protocol.TurnStatusFailed, func(th string) { turnOf(th, "newer", protocol.TurnStatusCompleted) }, false},
		"it didn't fail":       {protocol.TurnStatusCompleted, func(string) {}, false},
		"a message waits behind it": {protocol.TurnStatusFailed, func(th string) {
			if _, err := store.EnqueueThreadMessage(ctx, protocol.QueuedMessage{ThreadID: th, SenderUserID: "u-bob", Message: "newer"}, db.DefaultWorkspaceID); err != nil {
				t.Fatal(err)
			}
		}, false},
	} {
		th := newWorkstreamRow(t, store, db.DefaultWorkspaceID)
		turnOf(th.ID, "first", protocol.TurnStatusCompleted)
		old := turnOf(th.ID, "again", tc.last)
		tc.after(th.ID)
		before, _ := store.ListTurns(ctx, th.ID)
		got, err := store.StartThreadTurn(ctx, protocol.TurnRecord{ThreadID: th.ID, UserMessage: "again", Status: protocol.TurnStatusRunning, Replaces: old.ID}, nil, nil)
		after, _ := store.ListTurns(ctx, th.ID)
		ids := func(list []protocol.TurnRecord) (out []string) {
			for _, tr := range list {
				out = append(out, tr.ID+" "+string(tr.Status))
			}
			return out
		}
		if !tc.ok {
			if !errors.Is(err, db.ErrNotLastTurn) || !slices.Equal(ids(before), ids(after)) {
				t.Errorf("%s: %v, turns %v, before %v", name, err, ids(after), ids(before))
			}
			continue
		}
		if err != nil || got.TurnIndex != old.TurnIndex || len(after) != 2 || after[1].ID != got.ID {
			t.Errorf("%s: %+v, %v, turns %v", name, got, err, ids(after))
		}
		if now, _ := store.GetThread(ctx, th.ID); now.LastTurnID != got.ID || now.MessageCount != 2 || now.Status != protocol.ThreadStatusRunning {
			t.Errorf("%s: thread %+v", name, now)
		}
	}
}

// Two pages, or a page and a new message on another server, at the same moment: one of them wins and nothing is lost.
func TestARetryAndANewMessageAtOnce(t *testing.T) {
	store := openTestDB(t)
	ctx := context.Background()
	for range 12 {
		th := newWorkstreamRow(t, store, db.DefaultWorkspaceID)
		old, err := store.StartThreadTurn(ctx, protocol.TurnRecord{ThreadID: th.ID, UserMessage: "again", Status: protocol.TurnStatusFailed}, nil, nil)
		if err != nil {
			t.Fatal(err)
		}
		var wg sync.WaitGroup
		var retries [2]error
		var sent error
		for i := range retries {
			wg.Go(func() {
				_, retries[i] = store.StartThreadTurn(ctx, protocol.TurnRecord{ThreadID: th.ID, UserMessage: "again", Status: protocol.TurnStatusRunning, Replaces: old.ID}, nil, nil)
			})
		}
		wg.Go(func() {
			_, sent = store.StartThreadTurn(ctx, protocol.TurnRecord{ThreadID: th.ID, UserMessage: "newer", Status: protocol.TurnStatusRunning}, nil, nil)
		})
		wg.Wait()
		won := 0
		for _, err := range retries {
			if err == nil {
				won++
			} else if !errors.Is(err, db.ErrNotLastTurn) {
				t.Fatal(err)
			}
		}
		turns, _ := store.ListTurns(ctx, th.ID)
		if sent != nil || won > 1 || len(turns) != 2 || !slices.ContainsFunc(turns, func(tr protocol.TurnRecord) bool { return tr.UserMessage == "newer" }) {
			t.Fatalf("sent %v, %d retries won, turns %+v", sent, won, turns)
		}
	}
}
