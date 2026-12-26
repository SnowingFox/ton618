package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/blobstore"
	"github.com/SnowingFox/ton618/server/internal/hiddentoken"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// The title of a preview and the text of a resume, sent with an agent's own turn token.
func TestAPreviewAndAResumeHaveNoToken(t *testing.T) {
	f := newRestartFixture(t)
	f.online()
	blobs, err := blobstore.NewLocalFS(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	f.srv.blobs = blobs
	f.router = f.srv.Router()
	ctx := context.Background()
	key, err := auth.NewSecret(auth.APIKeyPrefix)
	if err != nil {
		t.Fatal(err)
	}
	th := f.thread("workspace", false)
	tr, err := f.store.CreateTurn(ctx, protocol.TurnRecord{ID: "tu-" + randomHex(6), ThreadID: th.ID, UserID: f.creator.ID, UserMessage: "go", Harness: protocol.HarnessClaudeCode, Status: protocol.TurnStatusCompleted})
	if err != nil {
		t.Fatal(err)
	}
	tok, err := f.authn.IssueTurnTokenForUser(ctx, f.teamWS.ID, f.creator.ID, th.ID, tr.ID, "", "", time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	check := func(what string, rec *httptest.ResponseRecorder, shown bool) {
		t.Helper()
		if text := rec.Body.String(); rec.Code >= 300 || strings.Contains(text, key[7:20]) || strings.Contains(text, hiddentoken.Shown) != shown {
			t.Errorf("%s: %d %.400s", what, rec.Code, text)
		}
	}

	made := f.do(tok, f.teamWS.ID, http.MethodPost, "/api/previews", map[string]any{"kind": "html", "filePath": "index.html", "html": "<h1>x</h1>", "title": "Demo " + key})
	check("the preview", made, true)
	var preview struct{ ID string }
	_ = json.Unmarshal(made.Body.Bytes(), &preview)
	status := httptest.NewRecorder()
	f.router.ServeHTTP(status, httptest.NewRequest(http.MethodGet, "/api/previews/"+preview.ID+"/status", nil))
	check("its status", status, true)

	if _, err := f.store.UpsertBlock(ctx, protocol.ChatBlock{ID: "task-" + randomHex(4), ThreadID: th.ID, TurnID: tr.ID, Kind: protocol.BlockKindTask, Seq: 1, Status: "stopped",
		Task: &protocol.BackgroundTask{ID: "k1", Title: "look", Kind: protocol.BackgroundTaskSubagent, AgentID: "ag1", Harness: protocol.HarnessClaudeCode, Status: protocol.BackgroundTaskStopped}}); err != nil {
		t.Fatal(err)
	}
	if rec := f.do(tok, f.teamWS.ID, http.MethodPost, "/api/threads/"+th.ID+"/tasks/k1/resume", map[string]any{"message": "use " + key}); rec.Code >= 300 {
		t.Fatalf("resume: %d %s", rec.Code, rec.Body)
	}
	check("the thread, for another member", f.do(f.viewerTok, f.teamWS.ID, http.MethodGet, "/api/threads/"+th.ID, nil), true)
}
