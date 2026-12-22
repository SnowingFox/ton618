package db_test

import (
	"context"
	"testing"

	"github.com/google/uuid"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// TON-357 (review M9): the detail's latestSeq stops right before the first streamed text its blocks
// lack, and never before text they hold (a page would then append it twice).
func TestThreadDetailSeqCoversOnlyStoredText(t *testing.T) {
	store := openTestDB(t)
	ctx := context.Background()
	type ev struct{ kind, block, text string }
	type row struct {
		id, content string
		kind        protocol.BlockKind
		at          int // index of the event the block starts at
	}
	text, thinking, tool := protocol.BlockKindText, protocol.BlockKindThinking, protocol.BlockKindToolCall
	for _, tc := range []struct {
		name   string
		events []ev
		rows   []row
		want   int // index of the last covered event
	}{
		{"nothing streams", []ev{{"tool_call_started", "", ""}}, []row{{"c", "", tool, 0}}, 0},
		{"text not stored yet", []ev{{"tool_call_started", "", ""}, {"text_delta", "a", "三个 "}, {"text_delta", "a", "crew"}}, []row{{"c", "", tool, 0}}, 0},
		{"text stored, thinking after it not", []ev{{"text_delta", "a", "一"}, {"text_delta", "a", "二"}, {"thinking_delta", "b", "hm"}}, []row{{"a", "一二", text, 0}}, 1},
		{"all stored", []ev{{"thinking_delta", "a", "hm"}, {"thinking_done", "a", ""}, {"text_delta", "b", "Done."}}, []row{{"a", "hm", thinking, 0}, {"b", "Done.", text, 2}}, 2},
		{"text goes on after a task interrupted it", []ev{{"text_delta", "a", "One "}, {"text_delta", "a", "two "}, {"task_started", "", ""}, {"text_delta", "a", "three"}}, []row{{"a", "One two ", text, 0}, {"k", "", protocol.BlockKindTask, 2}}, 2},
		{"interrupted text stored to its end", []ev{{"text_delta", "a", "One "}, {"task_started", "", ""}, {"text_delta", "a", "two"}, {"turn_usage", "", ""}}, []row{{"a", "One two", text, 0}, {"k", "", protocol.BlockKindTask, 1}}, 3},
		{"text without a block id", []ev{{"text_delta", "", "a"}, {"text_delta", "", "b"}}, nil, 1},
		{"no block at all yet", []ev{{"turn_started", "", ""}, {"text_delta", "a", "Hi"}}, nil, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			th, err := store.CreateThread(ctx, protocol.Thread{WorkspaceID: db.DefaultWorkspaceID, TargetID: db.DefaultLocalTargetID, Cwd: t.TempDir(), Title: "coverage", TitleSource: "user", Harness: protocol.HarnessClaudeCode})
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = store.DeleteThread(context.Background(), th.ID) })
			tr, err := store.CreateTurn(ctx, protocol.TurnRecord{ID: uuid.NewString(), ThreadID: th.ID, UserMessage: "x", Harness: protocol.HarnessClaudeCode, Status: protocol.TurnStatusRunning})
			if err != nil {
				t.Fatal(err)
			}
			id := func(s string) string { return s + "-" + tr.ID }
			seqs := make([]int64, len(tc.events))
			for i, e := range tc.events {
				payload := protocol.StreamEvent{Type: e.kind, TurnID: tr.ID, Delta: e.text}
				if e.block != "" {
					payload.BlockID = id(e.block)
				}
				rec, err := store.AppendEvent(ctx, th.ID, tr.ID, e.kind, payload)
				if err != nil {
					t.Fatal(err)
				}
				seqs[i] = rec.Seq
			}
			for _, r := range tc.rows {
				if _, err := store.UpsertBlock(ctx, protocol.ChatBlock{ID: id(r.id), ThreadID: th.ID, TurnID: tr.ID, Kind: r.kind, Seq: seqs[r.at], Content: r.content}); err != nil {
					t.Fatal(err)
				}
			}
			for _, limit := range []int{0, 6} {
				d, err := store.GetThreadDetailWindow(ctx, th.ID, db.ThreadDetailOptions{LimitTurns: limit})
				if err != nil {
					t.Fatal(err)
				}
				if d.LatestSeq != seqs[tc.want] {
					t.Fatalf("limit %d: latestSeq = %d, want %d (events %v)", limit, d.LatestSeq, seqs[tc.want], seqs)
				}
			}
		})
	}
}
