package db_test

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"testing"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// TON-484: `ton threads chat` and the previews leave out a text whose last line is only the marker, unless a person
// would get no answer without it. They never show the marker.
func TestThreadChatLeavesOutSilentAnswers(t *testing.T) {
	store := openTestDB(t)
	ctx := context.Background()
	crew := &protocol.MessageSource{Kind: protocol.MessageSourceThread, ThreadID: "crew-7", Report: protocol.CrewReportDone}
	text := func(s string) protocol.ChatBlock { return protocol.ChatBlock{Kind: protocol.BlockKindText, Content: s} }
	steer := func(src *protocol.MessageSource) protocol.ChatBlock {
		return protocol.ChatBlock{Kind: protocol.BlockKindSteer, Text: "news", Source: src}
	}
	const note = "All is out.\n\n[no-reply]"
	for name, tc := range map[string]struct {
		source *protocol.MessageSource
		blocks []protocol.ChatBlock
		want   string
	}{
		"an answer":                    {nil, []protocol.ChatBlock{text("Looking."), text("Yes.")}, "Yes."},
		"only the marker":              {crew, []protocol.ChatBlock{text("`[No Reply]`")}, ""},
		"a note to itself":             {crew, []protocol.ChatBlock{text(note)}, ""},
		"a person only got a note":     {nil, []protocol.ChatBlock{text(note)}, "All is out."},
		"a person was answered before": {nil, []protocol.ChatBlock{text("Yes."), steer(crew), text(note)}, "Yes."},
		"a person wrote in between":    {crew, []protocol.ChatBlock{text("Merged."), steer(nil), text(note)}, "All is out."},
		"a mention of the marker":      {crew, []protocol.ChatBlock{text("I end with [no-reply]")}, "I end with [no-reply]"},
	} {
		t.Run(name, func(t *testing.T) {
			th, err := store.CreateThread(ctx, protocol.Thread{WorkspaceID: db.DefaultWorkspaceID, TargetID: db.DefaultLocalTargetID, Title: name, Harness: protocol.HarnessClaudeCode, IsCaptain: true})
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = store.DeleteThread(context.Background(), th.ID) })
			rec, err := store.CreateTurn(ctx, protocol.TurnRecord{ThreadID: th.ID, UserMessage: "x", Source: tc.source, Status: protocol.TurnStatusCompleted})
			if err != nil {
				t.Fatal(err)
			}
			for i := range tc.blocks {
				b := &tc.blocks[i]
				b.ID, b.ThreadID, b.TurnID, b.Seq = fmt.Sprintf("%s-%d", th.ID, i), th.ID, rec.ID, int64(i+1)
			}
			if err := store.StoreTurnBlocks(ctx, rec.ID, tc.blocks, int64(len(tc.blocks)), true); err != nil {
				t.Fatal(err)
			}
			chat, err := store.ThreadChat(ctx, th, db.ChatQuery{Turns: 5})
			if err != nil {
				t.Fatal(err)
			}
			got := ""
			for _, m := range chat.Messages {
				if m.From == "self" {
					got += m.Text
				}
			}
			previews, err := store.ListLatestThreadPreviews(ctx, db.DefaultWorkspaceID)
			if err != nil || got != tc.want || previews[th.ID] != tc.want {
				t.Fatalf("chat %q, preview %q, %v, want %q", got, previews[th.ID], err, tc.want)
			}
		})
	}
}

// Postgres knows the marker by the same cases as the server and the page.
func TestSilentReplyInPostgres(t *testing.T) {
	store := openTestDB(t)
	ctx := context.Background()
	raw, err := os.ReadFile("../protocol/testdata/silent_replies.json")
	if err != nil {
		t.Fatal(err)
	}
	var cases []struct {
		Text   string
		Silent bool
		Note   string
	}
	if err := json.Unmarshal(raw, &cases); err != nil || len(cases) == 0 {
		t.Fatalf("%d cases, %v", len(cases), err)
	}
	for _, tc := range cases {
		var silent, alone bool
		if err := store.Pool().QueryRow(ctx, `SELECT $1::text ~* $2, $1::text ~* $3`, tc.Text, db.SilentReplyPattern, db.OnlyMarkerPattern).Scan(&silent, &alone); err != nil {
			t.Fatal(err)
		}
		if silent != tc.Silent || alone != (tc.Silent && tc.Note == "") {
			t.Errorf("%q: silent %v, only the marker %v, want %v and note %q", tc.Text, silent, alone, tc.Silent, tc.Note)
		}
	}
}
