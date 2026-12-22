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

// The preview of a captain is the newest message its chat shows (TON-357). The chat's own rule runs on the same
// cases (crew-report-visibility.test.tsx), so the two can't drift apart.
func TestCaptainPreviewIsTheNewestMessageInItsChat(t *testing.T) {
	store := openTestDB(t)
	ctx := context.Background()
	raw, err := os.ReadFile("testdata/captain_chat_cases.json")
	if err != nil {
		t.Fatal(err)
	}
	var cases []struct {
		Name, Status, Last string
		Source             *protocol.MessageSource
		Blocks             [][]json.RawMessage
	}
	if err := json.Unmarshal(raw, &cases); err != nil {
		t.Fatal(err)
	}
	str := func(raw json.RawMessage) (s string) { _ = json.Unmarshal(raw, &s); return s }
	for i, tc := range cases {
		captain, err := store.CreateThread(ctx, protocol.Thread{WorkspaceID: db.DefaultWorkspaceID, TargetID: db.DefaultLocalTargetID,
			Title: tc.Name, Harness: protocol.HarnessClaudeCode, IsCaptain: true})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = store.DeleteThread(context.Background(), captain.ID) })
		var seq int64
		add := func(turnID string, b protocol.ChatBlock) {
			t.Helper()
			seq++
			b.ID, b.ThreadID, b.TurnID, b.Seq = fmt.Sprintf("%s-%d-%d", captain.ID, i, seq), captain.ID, turnID, seq
			if _, err := store.UpsertBlock(ctx, b); err != nil {
				t.Fatal(err)
			}
		}
		turnOf := func(status string, source *protocol.MessageSource) string {
			t.Helper()
			tr, err := store.CreateTurn(ctx, protocol.TurnRecord{ThreadID: captain.ID, UserMessage: "x", Status: protocol.TurnStatus(status), Source: source})
			if err != nil {
				t.Fatal(err)
			}
			return tr.ID
		}
		add(turnOf("completed", nil), protocol.ChatBlock{Kind: protocol.BlockKindText, Content: "Earlier."})
		status := tc.Status
		if status == "" {
			status = "completed"
		}
		turnID := turnOf(status, tc.Source)
		for _, b := range tc.Blocks {
			switch kind := str(b[0]); kind {
			case "text":
				add(turnID, protocol.ChatBlock{Kind: protocol.BlockKindText, Content: str(b[1])})
			case "thinking":
				add(turnID, protocol.ChatBlock{Kind: protocol.BlockKindThinking, Content: "hm"})
			case "tool":
				name := "Bash"
				if len(b) > 1 {
					name = str(b[1])
				}
				add(turnID, protocol.ChatBlock{Kind: protocol.BlockKindToolCall, ToolName: name, CallID: fmt.Sprint(seq)})
			case "mark":
				add(turnID, protocol.ChatBlock{Kind: protocol.BlockKindToolCall, ToolName: protocol.ForOwnerToolName, CallID: fmt.Sprint(seq), Input: map[string]any{"via": str(b[1])}})
			case "steer":
				var src *protocol.MessageSource
				if err := json.Unmarshal(b[1], &src); err != nil {
					t.Fatal(err)
				}
				add(turnID, protocol.ChatBlock{Kind: protocol.BlockKindSteer, Text: "news", Source: src, FromPerson: src == nil})
			default:
				t.Fatalf("%s: unknown block %q", tc.Name, kind)
			}
		}
		want := tc.Last
		if want == "" {
			want = "Earlier."
		}
		previews, err := store.ListLatestThreadPreviews(ctx, db.DefaultWorkspaceID)
		if err != nil {
			t.Fatal(err)
		}
		if got := previews[captain.ID]; got != want {
			t.Errorf("%s: preview %q, want %q", tc.Name, got, want)
		}
	}
}
