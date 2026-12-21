package db_test

import (
	"context"
	"testing"

	"github.com/google/uuid"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// TON-332 H3: a turn_steered event whose steer block was never written (the block upsert is a
// separate write) is rebuilt from the event on every load. The rebuild must keep the evidence the
// transcript needs: a folded steer's mergedSteerIds (else its single surviving crew source draws
// the owner's text and image as a one-line crew row again) and who sent each steer.
func TestEventOnlySteersKeepFoldAndSenderOnEveryLoadPath(t *testing.T) {
	store := openTestDB(t)
	ctx := context.Background()

	th, err := store.CreateThread(ctx, protocol.Thread{
		ID: uuid.NewString(), WorkspaceID: db.DefaultWorkspaceID, TargetID: db.DefaultLocalTargetID,
		Title: "ton618", IsCaptain: true, Harness: protocol.HarnessClaudeCode, Status: protocol.ThreadStatusIdle,
	})
	if err != nil {
		t.Fatalf("CreateThread: %v", err)
	}
	newTurn := func(msg string) protocol.TurnRecord {
		tr, err := store.CreateTurn(ctx, protocol.TurnRecord{ThreadID: th.ID, UserMessage: msg, Harness: protocol.HarnessClaudeCode, Status: protocol.TurnStatusCompleted})
		if err != nil {
			t.Fatalf("CreateTurn: %v", err)
		}
		return tr
	}
	steered := newTurn("Ship wave 1")
	_ = newTurn("next") // a later turn so the history page can page back to `steered`

	crewSrc := &protocol.MessageSource{Kind: protocol.MessageSourceThread, ThreadID: "crew-12", ThreadCode: "TH-12", Title: "Review"}
	agentSrc := &protocol.MessageSource{Kind: protocol.MessageSourceThread, ThreadID: "crew-77", ThreadCode: "TH-77", Title: "Build"}
	img := protocol.TurnAttachment{ID: "att-shot", Kind: "image", Name: "shot.png", MimeType: "image/png", DataURL: "/api/threads/x/attachments/att-shot"}
	events := []protocol.StreamEvent{
		{ // folded by an older server: crew report + the owner's message and screenshot
			Type: "turn_steered", TurnID: steered.ID, SteerID: "b", MergedSteerIDs: []string{"a", "b"},
			Text: "[message from TH-12 \"Review\"]\nreport\n\nCheck the screenshot", SteerText: "[message from TH-12 \"Review\"]\nreport\n\nCheck the screenshot",
			Source: crewSrc, Attachments: []protocol.TurnAttachment{img},
		},
		{ // a person's own steer
			Type: "turn_steered", TurnID: steered.ID, SteerID: "c", Text: "fix the sidebar", SteerText: "fix the sidebar", FromPerson: true,
		},
		{ // a direct agent steer: no header, but its sender is recorded
			Type: "turn_steered", TurnID: steered.ID, SteerID: "d", Text: "Checking build output", SteerText: "Checking build output", Source: agentSrc,
		},
	}
	for _, ev := range events {
		if _, err := store.AppendEvent(ctx, th.ID, steered.ID, ev.Type, ev); err != nil {
			t.Fatalf("AppendEvent: %v", err)
		}
	}

	check := func(path string, blocks []protocol.ChatBlock) {
		t.Helper()
		byID := map[string]protocol.ChatBlock{}
		for _, b := range blocks {
			if b.Kind == protocol.BlockKindSteer && b.TurnID == steered.ID {
				byID[b.SteerID] = b
			}
		}
		if len(byID) != 3 {
			t.Fatalf("%s: want 3 rebuilt steer blocks, got %d", path, len(byID))
		}
		fold := byID["b"]
		if len(fold.MergedSteerIDs) != 2 || fold.MergedSteerIDs[0] != "a" || fold.MergedSteerIDs[1] != "b" {
			t.Fatalf("%s: folded steer lost mergedSteerIds: %v", path, fold.MergedSteerIDs)
		}
		if len(fold.Attachments) != 1 || fold.Source == nil || fold.Source.ThreadCode != "TH-12" {
			t.Fatalf("%s: folded steer = source %+v attachments %+v", path, fold.Source, fold.Attachments)
		}
		if own := byID["c"]; !own.FromPerson || own.Source != nil {
			t.Fatalf("%s: person steer = fromPerson %v source %+v", path, own.FromPerson, own.Source)
		}
		if agent := byID["d"]; agent.FromPerson || agent.Source == nil || agent.Source.ThreadCode != "TH-77" || len(agent.MergedSteerIDs) != 0 {
			t.Fatalf("%s: agent steer = fromPerson %v source %+v merged %v", path, agent.FromPerson, agent.Source, agent.MergedSteerIDs)
		}
	}

	full, err := store.GetThreadDetail(ctx, th.ID)
	if err != nil {
		t.Fatalf("GetThreadDetail: %v", err)
	}
	check("full detail", full.Blocks)

	window, err := store.GetThreadDetailWindow(ctx, th.ID, db.ThreadDetailOptions{LimitTurns: 10, CompactAttachments: true})
	if err != nil {
		t.Fatalf("GetThreadDetailWindow: %v", err)
	}
	check("window", window.Blocks)

	page, err := store.ListThreadHistoryPage(ctx, th.ID, steered.TurnIndex+1, 10, true)
	if err != nil {
		t.Fatalf("ListThreadHistoryPage: %v", err)
	}
	check("history page", page.Blocks)
}
