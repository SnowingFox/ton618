package api

import (
	"fmt"
	"testing"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// TON-484: a reply to a captain's turn that names no text quotes the turn's answer, never a note to itself.
func TestReplyPreviewIsTheAnswer(t *testing.T) {
	f := newSharingFixture(t)
	ctx := t.Context()
	crew := &protocol.MessageSource{Kind: protocol.MessageSourceThread, ThreadID: "crew-7", Report: protocol.CrewReportDone}
	text := func(s string) protocol.ChatBlock { return protocol.ChatBlock{Kind: protocol.BlockKindText, Content: s} }
	news := protocol.ChatBlock{Kind: protocol.BlockKindSteer, Source: crew, Text: "It is out."}
	note := text("Told TH-7.\n\n[no-reply]")
	for name, tc := range map[string]struct {
		source *protocol.MessageSource
		blocks []protocol.ChatBlock
		want   string
	}{
		"a note after the answer":  {nil, []protocol.ChatBlock{text("Yes."), news, note}, "Yes."},
		"only a note for a person": {nil, []protocol.ChatBlock{note}, "Told TH-7."},
		"only a note to itself":    {crew, []protocol.ChatBlock{note}, ""},
	} {
		t.Run(name, func(t *testing.T) {
			th := f.thread("workspace", true)
			rec, err := f.store.CreateTurn(ctx, protocol.TurnRecord{ThreadID: th.ID, UserMessage: "status?", Source: tc.source, Status: protocol.TurnStatusCompleted})
			if err != nil {
				t.Fatal(err)
			}
			for i := range tc.blocks {
				b := &tc.blocks[i]
				b.ID, b.ThreadID, b.TurnID, b.Seq = fmt.Sprintf("%s-%d", rec.ID, i), th.ID, rec.ID, int64(i+1)
			}
			if err := f.store.StoreTurnBlocks(ctx, rec.ID, tc.blocks, int64(len(tc.blocks)), true); err != nil {
				t.Fatal(err)
			}
			got, status, _, _ := f.srv.resolveTurnReplyTo(ctx, th, &protocol.TurnReplyRef{TurnID: rec.ID, MessageKey: "assistant"})
			if status != 0 || got.Preview != tc.want {
				t.Fatalf("status %d, %+v, want %q", status, got, tc.want)
			}
		})
	}
}
