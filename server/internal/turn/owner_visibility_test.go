package turn

import (
	"testing"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

func routineFrom(threadID string) *protocol.MessageSource {
	return &protocol.MessageSource{Kind: protocol.MessageSourceThread, ThreadID: threadID, Report: protocol.CrewReportRoutine}
}

// A turn is hidden only when all of it is routine crew traffic. Each case changes one thing.
func TestHiddenReason(t *testing.T) {
	text := func(s string) protocol.ChatBlock { return protocol.ChatBlock{Kind: protocol.BlockKindText, Content: s} }
	steer := func(src *protocol.MessageSource) protocol.ChatBlock {
		return protocol.ChatBlock{Kind: protocol.BlockKindSteer, SteerID: "s", Text: "hi", Source: src}
	}
	update := func(report protocol.CrewReport, status string) *protocol.MessageSource {
		return &protocol.MessageSource{Kind: protocol.MessageSourceCrewUpdate, Report: report, Items: []protocol.MessageSourceItem{{ThreadID: "a", Status: status}}}
	}
	type change func(turn *protocol.TurnRecord, blocks *[]protocol.ChatBlock, asked *bool)
	source := func(src *protocol.MessageSource) change {
		return func(turn *protocol.TurnRecord, _ *[]protocol.ChatBlock, _ *bool) { turn.Source = src }
	}
	add := func(b protocol.ChatBlock) change {
		return func(_ *protocol.TurnRecord, blocks *[]protocol.ChatBlock, _ *bool) { *blocks = append(*blocks, b) }
	}
	record := func(fn func(*protocol.TurnRecord)) change {
		return func(turn *protocol.TurnRecord, _ *[]protocol.ChatBlock, _ *bool) { fn(turn) }
	}
	for _, tc := range []struct {
		name   string
		change change
		hidden bool
	}{
		{"routine crew message", record(func(*protocol.TurnRecord) {}), true},
		{"finished crew while others work", source(update(protocol.CrewReportRoutine, "completed")), true},
		{"crew question for the captain", source(update(protocol.CrewReportRoutine, "question_requested")), true},
		{"routine crew steer", add(steer(routineFrom("b"))), true},
		{"tasks and changed files", add(protocol.ChatBlock{Kind: protocol.BlockKindDiff}), true},
		{"a link in the text", add(text("See [the log](https://example.com/log).")), true},
		{"an ask quoted in a command", add(protocol.ChatBlock{Kind: protocol.BlockKindToolCall, ToolName: "Bash", Input: map[string]any{"command": `echo "ton issues ask"`}}), true},

		{"a person's message", source(nil), false},
		{"done report", source(&protocol.MessageSource{Kind: protocol.MessageSourceThread, ThreadID: "a", Report: protocol.CrewReportDone}), false},
		{"batch finished", source(update(protocol.CrewReportDone, "completed")), false},
		{"failed crew", source(update(protocol.CrewReportRoutine, "failed")), false},
		{"no mark, from an older server", source(&protocol.MessageSource{Kind: protocol.MessageSourceThread, ThreadID: "a"}), false},
		{"no sender", source(routineFrom(" ")), false},
		{"another captain", source(&protocol.MessageSource{Kind: protocol.MessageSourceThread, ThreadID: "c", IsBot: true, Report: protocol.CrewReportRoutine}), false},
		{"flow proposal", source(&protocol.MessageSource{Kind: protocol.MessageSourceFlowProposal, ThreadID: "a", Report: protocol.CrewReportRoutine}), false},
		{"timer", source(&protocol.MessageSource{Kind: protocol.MessageSourceTimer}), false},
		{"budget pause", source(&protocol.MessageSource{Kind: protocol.MessageSourceOutcome}), false},
		{"unknown source", source(&protocol.MessageSource{Kind: "later", ThreadID: "a", Report: protocol.CrewReportRoutine}), false},

		{"a person writes in between", add(protocol.ChatBlock{Kind: protocol.BlockKindSteer, FromPerson: true, Text: "stop"}), false},
		{"steer without a source", add(steer(nil)), false},
		{"several messages folded into one", add(protocol.ChatBlock{Kind: protocol.BlockKindSteer, Source: routineFrom("a"), MergedSteerIDs: []string{"1", "2"}}), false},
		{"steer with a file", add(protocol.ChatBlock{Kind: protocol.BlockKindSteer, Source: routineFrom("a"), Attachments: []protocol.TurnAttachment{{ID: "f"}}}), false},

		{"asked the owner", func(_ *protocol.TurnRecord, _ *[]protocol.ChatBlock, asked *bool) { *asked = true }, false},
		{"answered question", add(protocol.ChatBlock{Kind: protocol.BlockKindQuestion, Status: "answered"}), false},
		{"denied approval", add(protocol.ChatBlock{Kind: protocol.BlockKindApproval, Status: "denied"}), false},
		{"decided plan", add(protocol.ChatBlock{Kind: protocol.BlockKindPlan, Status: "approved"}), false},
		{"error", add(protocol.ChatBlock{Kind: protocol.BlockKindError}), false},
		{"unknown block", add(protocol.ChatBlock{Kind: "later"}), false},
		{"action card", add(protocol.ChatBlock{Kind: protocol.BlockKindToolCall, ToolName: protocol.ActionCardToolName}), false},
		{"image", add(text("![evidence](/api/drive/a/files/proof.png)")), false},
		{"image by reference", add(text("![evidence][1]")), false},
		{"file list", add(text("Here:\n```files\nreports/check.csv\n```")), false},

		{"failed turn", record(func(tr *protocol.TurnRecord) { tr.Status = protocol.TurnStatusFailed }), false},
		{"cancelled turn", record(func(tr *protocol.TurnRecord) { tr.Status = protocol.TurnStatusCancelled }), false},
		{"error on the turn", record(func(tr *protocol.TurnRecord) { tr.ErrorMessage = "x" }), false},
		{"attachment", record(func(tr *protocol.TurnRecord) { tr.Attachments = []protocol.TurnAttachment{{ID: "f"}} }), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			turn := protocol.TurnRecord{Status: protocol.TurnStatusCompleted, Source: routineFrom("a")}
			blocks := []protocol.ChatBlock{{Kind: protocol.BlockKindThinking, Content: "hm"}, text("Still looking.")}
			asked := false
			tc.change(&turn, &blocks, &asked)
			if got := hiddenReason(turn, blocks, asked); (got != "") != tc.hidden {
				t.Errorf("hidden reason %q, want hidden = %v", got, tc.hidden)
			}
		})
	}
}
