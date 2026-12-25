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
		"a finished job, wide blanks":     {protocol.TurnRecord{Source: from(done)}, []protocol.ChatBlock{text("\u00a0[no\u00a0reply]\u3000\ufeff")}, "Earlier.", true},
		"only wide blanks":                {protocol.TurnRecord{}, []protocol.ChatBlock{text("\u00a0\u2003")}, "Earlier.", true},
		"a message without a mark":        {protocol.TurnRecord{Source: from("")}, []protocol.ChatBlock{text("Told TH-7.")}, "Told TH-7.", true},
		"a person":                        {protocol.TurnRecord{}, []protocol.ChatBlock{text("All good."), text("[no-reply]")}, "All good.", true},
		"a note to itself":                {protocol.TurnRecord{Source: from(done)}, []protocol.ChatBlock{text("All is out.\n\n[no-reply]")}, "Earlier.", true},
		"a failed crew, dealt with":       {protocol.TurnRecord{Source: from(done)}, []protocol.ChatBlock{text("It was stopped."), {Kind: protocol.BlockKindToolCall, ToolName: "Bash"}, text("I use another one."), text("[no-reply]"), steer(from(done)), text("[no-reply]")}, "Earlier.", true},
		"an answer, then a silent end":    {protocol.TurnRecord{Source: from(done)}, []protocol.ChatBlock{text("PR 1 is ready."), steer(from(done)), text("Told TH-8."), text("[no-reply]")}, "PR 1 is ready.", true},
		"a note, a person only got that":  {protocol.TurnRecord{}, []protocol.ChatBlock{text("Looking."), text("All is out.\n\n[no-reply]")}, "All is out.", true},
		"a note after a person's answer":  {protocol.TurnRecord{}, []protocol.ChatBlock{text("Yes."), steer(from(done)), text("All is out.\n[no-reply]")}, "Yes.", true},
		"a note, a person wrote later":    {protocol.TurnRecord{Source: from(done)}, []protocol.ChatBlock{text("PR 1 is ready."), steer(nil), text("All is out.\n[no-reply]")}, "All is out.", true},
		"a note, marked for the owner":    {protocol.TurnRecord{Source: from(routine)}, []protocol.ChatBlock{{Kind: protocol.BlockKindToolCall, ToolName: protocol.ForOwnerToolName}, text("It is 7.\n[no-reply]")}, "It is 7.", true},
		"a mention of the marker":         {protocol.TurnRecord{Source: from(done)}, []protocol.ChatBlock{text("I end with [no-reply]")}, "I end with [no-reply]", true},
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
			add := func(tr protocol.TurnRecord, blocks ...protocol.ChatBlock) string {
				tr.ThreadID, tr.UserMessage = th.ID, "x"
				if tr.Status == "" {
					tr.Status = protocol.TurnStatusCompleted
				}
				rec, err := store.CreateTurn(ctx, tr)
				if err != nil {
					t.Fatal(err)
				}
				for i := range blocks {
					seq++
					blocks[i].ID, blocks[i].ThreadID, blocks[i].TurnID, blocks[i].Seq = fmt.Sprintf("%s-%d", th.ID, seq), th.ID, rec.ID, seq
				}
				if err := store.StoreTurnBlocks(ctx, rec.ID, blocks, seq, tr.Status != protocol.TurnStatusRunning); err != nil {
					t.Fatal(err)
				}
				return rec.ID
			}
			check := func(when, want string) {
				t.Helper()
				previews, err := store.ListLatestThreadPreviews(ctx, db.DefaultWorkspaceID)
				if err != nil || previews[th.ID] != want {
					t.Fatalf("%spreview %q, %v, want %q", when, previews[th.ID], err, want)
				}
			}
			add(protocol.TurnRecord{}, text("Earlier."))
			turnID := add(tc.turn, tc.blocks...)
			check("", tc.want)
			if name != "routine" {
				return
			}
			// The turn ended and its last blocks could not be stored: a mark may be missing, so it shows.
			if err := store.StoreTurnBlocks(ctx, turnID, nil, seq, false); err != nil {
				t.Fatal(err)
			}
			check("with blocks missing: ", "Told TH-7.")
		})
	}
}
