package db_test

import (
	"context"
	"fmt"
	"testing"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// The captain list doesn't preview what the captain wrote only for its crew (TON-398): a turn in which every
// message is routine and that the captain didn't mark. Nor does it show [no-reply].
func TestCaptainPreviewLeavesOutRoutineTurns(t *testing.T) {
	store := openTestDB(t)
	ctx := context.Background()
	from := func(report protocol.CrewReport) *protocol.MessageSource {
		return &protocol.MessageSource{Kind: protocol.MessageSourceThread, ThreadID: "crew-7", Report: report}
	}
	file := []protocol.TurnAttachment{{ID: "a1", Kind: "file", Name: "report.pdf"}}
	text := func(s string) protocol.ChatBlock { return protocol.ChatBlock{Kind: protocol.BlockKindText, Content: s} }
	steer := func(src *protocol.MessageSource, files ...protocol.TurnAttachment) protocol.ChatBlock {
		return protocol.ChatBlock{Kind: protocol.BlockKindSteer, Text: "news", Source: src, Attachments: files}
	}
	const routine, done = protocol.CrewReportRoutine, protocol.CrewReportDone
	for name, tc := range map[string]struct {
		turn    protocol.TurnRecord
		blocks  []protocol.ChatBlock
		want    string
		captain bool
	}{
		"routine":                         {protocol.TurnRecord{Source: from(routine)}, []protocol.ChatBlock{text("Told TH-7.")}, "Earlier.", true},
		"routine, still running":          {protocol.TurnRecord{Source: from(routine), Status: "running"}, []protocol.ChatBlock{text("Looking.")}, "Earlier.", true},
		"routine, then more of it":        {protocol.TurnRecord{Source: from(routine)}, []protocol.ChatBlock{text("Told TH-7."), steer(from(routine)), text("Told TH-8.")}, "Earlier.", true},
		"routine, then a finished job":    {protocol.TurnRecord{Source: from(routine)}, []protocol.ChatBlock{text("Told TH-7."), steer(from(done)), text("All are merged.")}, "All are merged.", true},
		"routine, then a person":          {protocol.TurnRecord{Source: from(routine)}, []protocol.ChatBlock{steer(nil), text("Two are merged.")}, "Two are merged.", true},
		"routine, then a file":            {protocol.TurnRecord{Source: from(routine)}, []protocol.ChatBlock{steer(from(routine), file...), text("I read it.")}, "I read it.", true},
		"routine with a file":             {protocol.TurnRecord{Source: from(routine), Attachments: file}, []protocol.ChatBlock{text("I read it.")}, "I read it.", true},
		"routine, marked for the owner":   {protocol.TurnRecord{Source: from(routine)}, []protocol.ChatBlock{{Kind: protocol.BlockKindToolCall, ToolName: protocol.ForOwnerToolName}, text("It is 7, not 9.")}, "It is 7, not 9.", true},
		"routine, and the captain failed": {protocol.TurnRecord{Source: from(routine), Status: "failed"}, []protocol.ChatBlock{text("Looking.")}, "Looking.", true},
		"routine, with a question":        {protocol.TurnRecord{Source: from(routine)}, []protocol.ChatBlock{{Kind: protocol.BlockKindQuestion}, text("I asked you.")}, "I asked you.", true},
		"a finished job":                  {protocol.TurnRecord{Source: from(done)}, []protocol.ChatBlock{text("PR 1 is ready.")}, "PR 1 is ready.", true},
		"a finished job, [no-reply]":      {protocol.TurnRecord{Source: from(done)}, []protocol.ChatBlock{text("`[No Reply]` ")}, "Earlier.", true},
		"a message without a mark":        {protocol.TurnRecord{Source: from("")}, []protocol.ChatBlock{text("Told TH-7.")}, "Told TH-7.", true},
		"a person":                        {protocol.TurnRecord{}, []protocol.ChatBlock{text("All good."), text("[no-reply]")}, "All good.", true},
		"another thread is as before":     {protocol.TurnRecord{Source: from(routine)}, []protocol.ChatBlock{text("Told TH-7.")}, "Told TH-7.", false},
	} {
		t.Run(name, func(t *testing.T) {
			th, err := store.CreateThread(ctx, protocol.Thread{WorkspaceID: db.DefaultWorkspaceID, TargetID: db.DefaultLocalTargetID,
				Title: name, Harness: protocol.HarnessClaudeCode, IsCaptain: tc.captain})
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = store.DeleteThread(context.Background(), th.ID) })
			var seq int64
			add := func(tr protocol.TurnRecord, blocks ...protocol.ChatBlock) {
				tr.ThreadID, tr.UserMessage = th.ID, "x"
				if tr.Status == "" {
					tr.Status = protocol.TurnStatusCompleted
				}
				rec, err := store.CreateTurn(ctx, tr)
				if err != nil {
					t.Fatal(err)
				}
				for _, b := range blocks {
					seq++
					b.ID, b.ThreadID, b.TurnID, b.Seq = fmt.Sprintf("%s-%d", th.ID, seq), th.ID, rec.ID, seq
					if _, err := store.UpsertBlock(ctx, b); err != nil {
						t.Fatal(err)
					}
				}
			}
			add(protocol.TurnRecord{}, text("Earlier."))
			add(tc.turn, tc.blocks...)
			previews, err := store.ListLatestThreadPreviews(ctx, db.DefaultWorkspaceID)
			if err != nil || previews[th.ID] != tc.want {
				t.Fatalf("preview %q, %v, want %q", previews[th.ID], err, tc.want)
			}
		})
	}
}
