package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/SnowingFox/ton618/server/internal/config"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// Only a page that asks for short outputs gets them, in the first answer and in older turns, and it can read the rest (TON-540).
func TestShortOutputsOnRequestAndTheRestOnOpening(t *testing.T) {
	store := openAPITestDB(t)
	router := NewServer(Dependencies{Config: config.Load(), DB: store}).Router()
	ctx := context.Background()
	th, err := store.CreateThread(ctx, protocol.Thread{WorkspaceID: db.DefaultWorkspaceID, TargetID: db.DefaultLocalTargetID, Title: "output", Harness: protocol.HarnessClaudeCode})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.DeleteThread(context.Background(), th.ID) })
	turn, err := store.CreateTurn(ctx, protocol.TurnRecord{ThreadID: th.ID, Harness: protocol.HarnessClaudeCode, Status: protocol.TurnStatusCompleted})
	if err != nil {
		t.Fatal(err)
	}
	whole, block := strings.Repeat("a line of output\n", 600), "tool-"+th.ID+"-call:1/2"
	if _, err := store.UpsertBlock(ctx, protocol.ChatBlock{ID: block, ThreadID: th.ID, TurnID: turn.ID, Seq: 1, Kind: protocol.BlockKindToolCall, ToolName: "Bash", Status: "completed", Output: whole}); err != nil {
		t.Fatal(err)
	}
	get := func(path string, into any) int {
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/threads/"+th.ID+path, nil))
		if rec.Code == http.StatusOK {
			if err := json.Unmarshal(rec.Body.Bytes(), into); err != nil {
				t.Fatal(err)
			}
		}
		return rec.Code
	}
	for path, short := range map[string]bool{"?limitTurns=6": false, "?limitTurns=6&shortOutput=1": true, "/history?beforeTurnIndex=9": false, "/history?beforeTurnIndex=9&shortOutput=1": true} {
		var got struct{ Blocks []protocol.ChatBlock }
		if code := get(path, &got); code != http.StatusOK || len(got.Blocks) != 1 {
			t.Fatalf("%s: %d, %d blocks", path, code, len(got.Blocks))
		}
		out, _ := got.Blocks[0].Output.(string)
		if (len(out) < len(whole)) != short || (got.Blocks[0].OutputBytes == len(whole)) != short {
			t.Errorf("%s: %d bytes of %d, outputBytes %d", path, len(out), len(whole), got.Blocks[0].OutputBytes)
		}
	}
	var rest struct{ Output string }
	if code := get("/turns/"+turn.ID+"/blocks/"+url.PathEscape(block)+"/output", &rest); code != http.StatusOK || rest.Output != whole {
		t.Errorf("the whole output: %d, %d bytes", code, len(rest.Output))
	}
	if code := get("/turns/"+turn.ID+"/blocks/other/output", &rest); code != http.StatusNotFound {
		t.Errorf("another step: %d", code)
	}
}
