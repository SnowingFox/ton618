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
		"a message added to it": {block(protocol.BlockKindSteer, protocol.ChatBlock{Text: "Keep the examples"}), true},
		"a file added to it":    {block(protocol.BlockKindSteer, protocol.ChatBlock{Attachments: file}), true},
		"words of the agent":    {block(protocol.BlockKindText, protocol.ChatBlock{Content: "I start"}), false},
		"a step of the agent":   {block(protocol.BlockKindToolCall, protocol.ChatBlock{ToolName: "Bash"}), false},
		"a message without a block": {func(th, id string) {
			if _, err := store.AppendEvent(ctx, th, id, "turn_steered", protocol.StreamEvent{Type: "turn_steered", TurnID: id, Attachments: file}); err != nil {
				t.Fatal(err)
			}
		}, true},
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

// What was added to a failed turn goes over to the one that replaces it (TON-551): in order, whole, and only what its agent
// had. A person's Retry also takes away what the agent did, and runs a turn again that the server ended.
func TestAddedMessagesGoOverToTheNewTurn(t *testing.T) {
	store := openTestDB(t)
	ctx := context.Background()
	th := newWorkstreamRow(t, store, db.DefaultWorkspaceID)
	first, err := store.StartThreadTurn(ctx, protocol.TurnRecord{ThreadID: th.ID, UserMessage: "first", Status: protocol.TurnStatusCompleted}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	old, err := store.StartThreadTurn(ctx, protocol.TurnRecord{ThreadID: th.ID, UserMessage: "again", Status: protocol.TurnStatusRunning}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	crew := &protocol.MessageSource{Kind: protocol.MessageSourceThread, ThreadID: "crew", ThreadCode: "TH-7"}
	add := func(id string, ev protocol.StreamEvent) int64 {
		t.Helper()
		ev.Type, ev.TurnID, ev.SteerID, ev.SteerText = "turn_steered", old.ID, id, ev.Text
		rec, err := store.AppendEvent(ctx, th.ID, old.ID, "turn_steered", ev)
		if err != nil {
			t.Fatal(err)
		}
		return rec.Seq
	}
	file := []protocol.TurnAttachment{{ID: "f", Kind: "file", Name: "notes.txt", BlobID: "blob"}}
	seq := add("one", protocol.StreamEvent{Text: "Keep the examples", FromPerson: true, ReplyTo: &protocol.TurnReplyRef{TurnID: old.ID, SenderName: "Ada"}})
	if _, err := store.UpsertBlock(ctx, protocol.ChatBlock{ID: "steer-one", ThreadID: th.ID, TurnID: old.ID, Kind: protocol.BlockKindSteer, Seq: seq, SteerID: "one", Text: "Keep the examples",
		SteerText: "Keep the examples", FromPerson: true, ReplyTo: &protocol.TurnReplyRef{TurnID: old.ID, SenderName: "Ada"}}); err != nil {
		t.Fatal(err)
	}
	add("two", protocol.StreamEvent{Text: "a report", Source: crew, ReplyTo: &protocol.TurnReplyRef{TurnID: first.ID, SenderName: "Atlas"}}) // its block isn't stored yet
	add("three", protocol.StreamEvent{Attachments: file, FromPerson: true})
	// A note that this turn has taken, and whose agent never got it: it waits for the next turn.
	note, err := store.PutNote(ctx, db.Note{ThreadID: th.ID, WorkspaceID: db.DefaultWorkspaceID, Message: "waits"})
	if err != nil {
		t.Fatal(err)
	}
	add(note.ID, protocol.StreamEvent{Text: "waits"})
	if _, err := store.UpsertBlock(ctx, protocol.ChatBlock{ID: "said", ThreadID: th.ID, TurnID: old.ID, Kind: protocol.BlockKindText, Seq: seq + 9, Content: "I start"}); err != nil {
		t.Fatal(err)
	}
	if _, err := store.UpdateTurnStatus(ctx, old.ID, protocol.TurnStatusCancelled, "server_restarted", "", nil); err != nil {
		t.Fatal(err)
	}

	next := protocol.TurnRecord{ThreadID: th.ID, UserMessage: "again", Status: protocol.TurnStatusRunning, Replaces: old.ID}
	if _, err := store.StartThreadTurn(ctx, next, nil, nil); !errors.Is(err, db.ErrNotLastTurn) {
		t.Fatalf("by itself: %v", err)
	}
	if added, _ := store.AddedMessages(ctx, th.ID, old.ID); len(added) != 3 {
		t.Fatalf("a refused retry has left %+v", added)
	}
	next.ReplacesWork = true
	got, err := store.StartThreadTurn(ctx, next, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	added, err := store.AddedMessages(ctx, th.ID, got.ID)
	if err != nil || len(added) != 3 {
		t.Fatalf("added = %+v, %v", added, err)
	}
	if b := added[0]; b.SteerID != "one" || b.Text != "Keep the examples" || !b.FromPerson || b.ReplyTo.TurnID != got.ID || b.TurnID != got.ID {
		t.Errorf("first: %+v", b)
	}
	if b := added[1]; b.SteerID != "two" || b.Text != "a report" || b.Source == nil || b.Source.ThreadCode != "TH-7" || b.ReplyTo.TurnID != first.ID {
		t.Errorf("second: %+v", b)
	}
	if b := added[2]; b.SteerID != "three" || len(b.Attachments) != 1 || b.Attachments[0].BlobID != "blob" {
		t.Errorf("third: %+v", b)
	}
	blocks, _ := store.ListBlocks(ctx, th.ID)
	if len(blocks) != 3 {
		t.Errorf("blocks = %+v", blocks)
	}
	if list, _ := store.TakeNotes(ctx, th.ID, got.ID, "", nil, db.NoteChoice{}); len(list) != 1 || list[0].ID != note.ID {
		t.Errorf("the note = %+v", list)
	}
}
