package turn_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/harness"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/turn"
)

// TON-349: a captain's reply to a crew thread is recorded in the captain's live turn as a
// hidden ton618_crew_reply block (the captain chat's update line reads it); with no live turn
// nothing is recorded.
func TestRecordCrewReplyAddsHiddenBlockToLiveCaptainTurn(t *testing.T) {
	store := newMemStore()
	store.threads["cap-1"] = protocol.Thread{
		ID: "cap-1", WorkspaceID: "default", TargetID: "local-target", Cwd: "/tmp/home",
		Title: "aaa", Harness: protocol.HarnessClaudeCode, IsCaptain: true, Status: protocol.ThreadStatusIdle,
	}

	release := make(chan struct{})
	reg := harness.NewRegistry(nil)
	reg.Register(&fakeRunner{
		id: protocol.HarnessClaudeCode,
		run: func(ctx context.Context, _ harness.TurnRequest, _ harness.Callbacks) (*harness.TurnOutcome, error) {
			select {
			case <-release:
			case <-ctx.Done():
			}
			return &harness.TurnOutcome{FinalText: "[no-reply]"}, nil
		},
	})
	coord := turn.NewCoordinator(store, stubNodeResolver{rt: &stubNodeRuntime{tgt: &stubTarget{}}}, reg, nil, nil)
	ctx := context.Background()

	if coord.RecordCrewReply(ctx, "cap-1", turn.CrewReply{ThreadID: "crew-1", Text: "early"}) {
		t.Fatal("recorded a crew reply with no live captain turn")
	}

	rec, err := coord.StartTurn(ctx, "cap-1", turn.StartTurnInput{
		Message:  "[crew update]\n- TH-7 \"Fix\" [completed] — done",
		AutoWake: true,
		Source:   &protocol.MessageSource{Kind: protocol.MessageSourceCrewUpdate},
	})
	if err != nil {
		t.Fatalf("StartTurn: %v", err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for coord.ActiveTurnID("cap-1") == "" && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}

	long := strings.Repeat("rebase ", 400)
	ok := coord.RecordCrewReply(ctx, "cap-1", turn.CrewReply{
		ThreadID: "crew-1", ThreadCode: "TH-7", Title: "  Fix   the\nbuild ", Via: "", Text: long,
	})
	if !ok {
		t.Fatal("RecordCrewReply on a live captain turn returned false")
	}
	close(release)
	if err := coord.WaitThreadIdle(ctx, "cap-1"); err != nil {
		t.Fatalf("WaitThreadIdle: %v", err)
	}

	blocks, _ := store.ListBlocks(ctx, "cap-1")
	var got *protocol.ChatBlock
	for i := range blocks {
		if blocks[i].Kind == protocol.BlockKindToolCall && blocks[i].ToolName == protocol.CrewReplyToolName {
			got = &blocks[i]
		}
	}
	if got == nil {
		t.Fatalf("no %s block in captain turn; blocks=%+v", protocol.CrewReplyToolName, blocks)
	}
	if got.TurnID != rec.ID {
		t.Fatalf("crew reply block on turn %q, want %q", got.TurnID, rec.ID)
	}
	if got.ToolKind != protocol.ToolKindCrewReply || got.Display != protocol.ToolDisplayHidden {
		t.Fatalf("crew reply stamped kind=%q display=%q, want crew_reply/hidden", got.ToolKind, got.Display)
	}
	if got.Input["threadId"] != "crew-1" || got.Input["threadCode"] != "TH-7" || got.Input["via"] != "tell" {
		t.Fatalf("crew reply input = %+v", got.Input)
	}
	if got.Input["title"] != "Fix the build" {
		t.Fatalf("title not collapsed: %q", got.Input["title"])
	}
	text, _ := got.Input["text"].(string)
	if n := len([]rune(text)); n > 1501 || !strings.HasSuffix(text, "…") {
		t.Fatalf("reply text not capped with an ellipsis (%d runes)", n)
	}
}
