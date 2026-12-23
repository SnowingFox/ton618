package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/blobstore"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/drive"
	"github.com/SnowingFox/ton618/server/internal/harness"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// TON-428: a message holds only where a handed-over message or file is. Each read asks for the reader's rights on the
// source at that moment, so a change of its readers counts for old messages too.
func TestHandedOverThingsFollowTheirSource(t *testing.T) {
	f := newSharingFixture(t)
	ctx := t.Context()
	blobs, err := blobstore.NewLocalFS(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	f.srv.blobs = blobs
	f.srv.drive = drive.NewService(f.store, blobs, drive.Options{})
	const secret, driveText = "Synthetic request for review", "Synthetic Drive file"
	captain := f.thread("private", true)
	crew, err := f.store.CreateThread(ctx, protocol.Thread{WorkspaceID: f.teamWS.ID, TargetID: "tgt-" + f.teamWS.ID, CreatedByUserID: f.creator.ID, Visibility: "private",
		EditorUserIDs: []string{f.editor.ID}, Title: "Crew", Harness: protocol.HarnessClaudeCode, Status: protocol.ThreadStatusIdle, CaptainID: captain.ID})
	if err != nil {
		t.Fatal(err)
	}
	asked, err := f.store.CreateTurn(ctx, protocol.TurnRecord{ThreadID: captain.ID, UserID: f.creator.ID, Status: protocol.TurnStatusCompleted, UserMessage: secret})
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := f.srv.drive.PutFile(ctx, drive.PutFileInput{WorkspaceID: f.teamWS.ID, CaptainID: captain.ID, Path: "briefs/plan-x.txt", Body: strings.NewReader(driveText)}); err != nil {
		t.Fatal(err)
	}
	owner := auth.Principal{Kind: auth.PrincipalUser, WorkspaceID: f.teamWS.ID, UserID: f.creator.ID}
	req := httptest.NewRequestWithContext(auth.WithPrincipal(ctx, owner), http.MethodPost, "/", nil)
	shared, err := f.srv.prepareShares(req, captain, crew, messageShares{Quotes: []string{asked.ID}, Drive: []string{"briefs/plan-x.txt"}})
	if err != nil || len(shared) != 2 {
		t.Fatalf("prepareShares: %+v, %v", shared, err)
	}
	// Nothing of the source is in the message, nor in what a later turn or another harness gets from the history.
	stored, _ := json.Marshal(shared)
	for _, text := range []string{string(stored), harness.FormatPromptWithFileAttachments("Brief", shared)} {
		for _, leak := range []string{secret, driveText, "plan-x", "briefs", captain.Title, captain.Code} {
			if leak != "" && strings.Contains(text, leak) {
				t.Errorf("the message holds %q of its source: %s", leak, text)
			}
		}
	}
	src := &protocol.MessageSource{Kind: protocol.MessageSourceThread, ThreadID: captain.ID, TurnID: asked.ID, Relation: "captain"}
	if _, err := f.store.CreateTurn(ctx, protocol.TurnRecord{ThreadID: crew.ID, Status: protocol.TurnStatusCompleted, UserMessage: "Brief", Source: src, Attachments: shared}); err != nil {
		t.Fatal(err)
	}
	entry := strings.Split(shared[0].Ref, ":")
	quotePath := "/api/threads/" + captain.ID + "/chat?preview=1&ref=" + asked.ID
	filePath := "/api/drive/" + entry[0] + "/by-id/" + entry[1] + "?v=" + entry[2]
	get := func(tok, path string) (int, string) {
		rec := f.do(tok, f.teamWS.ID, http.MethodGet, path, nil)
		return rec.Code, rec.Body.String()
	}
	reads := func(when, tok string, want bool) {
		t.Helper()
		if code, body := get(tok, quotePath); (code == http.StatusOK && strings.Contains(body, secret)) != want || (!want && code != http.StatusNotFound) {
			t.Errorf("%s: quote %d %.120s", when, code, body)
		}
		code, body := get(tok, filePath)
		var file protocol.SharedDriveFile
		_ = json.Unmarshal([]byte(body), &file)
		if (code == http.StatusOK && file.Name == "plan-x.txt") != want || (!want && (code != http.StatusNotFound || strings.Contains(body, "plan-x"))) {
			t.Errorf("%s: file %d %.120s", when, code, body)
		}
		if want {
			if code, body := get(tok, file.URL); code != http.StatusOK || body != driveText {
				t.Errorf("%s: bytes %d %.80s", when, code, body)
			}
		}
	}
	context := func(when, userID string, want bool) {
		t.Helper()
		if got, ok := f.srv.sharedContextForCrew(ctx, crew, userID, src); ok != want || (want && (len(got.Asked) != 1 || got.Asked[0].Text != secret)) {
			t.Errorf("%s: context %v, %+v", when, ok, got.Asked)
		}
	}
	reads("owner at first", f.creatorTok, true)
	reads("editor at first", f.editorTok, true)
	reads("a member who never had access", f.viewerTok, false)
	reads("an admin who never had access", f.adminTok, false)
	context("a turn for the owner", f.creator.ID, true)
	context("a turn for somebody who can't open the captain", f.viewer.ID, false)

	if rec := f.do(f.creatorTok, f.teamWS.ID, http.MethodPatch, "/api/threads/"+captain.ID, map[string]any{"editorUserIds": []string{}}); rec.Code != http.StatusOK {
		t.Fatalf("remove the editor: %d %s", rec.Code, rec.Body)
	}
	reads("owner after the change", f.creatorTok, true)
	reads("editor after the change", f.editorTok, false)
	context("a later turn for the removed editor", f.editor.ID, false)
	for _, path := range []string{"/chat", "", "/history?beforeTurnIndex=1000"} { // the crew chat itself, which the editor may still read
		if code, body := get(f.editorTok, "/api/threads/"+crew.ID+path); code != http.StatusOK || strings.Contains(body, secret) || strings.Contains(body, "plan-x") {
			t.Errorf("crew%s for the removed editor: %d, holds the source: %v", path, code, strings.Contains(body, secret))
		}
	}

	// A moved file keeps its id. A deleted source is gone for everybody.
	if _, err := f.srv.drive.Move(ctx, f.teamWS.ID, captain.ID, "briefs/plan-x.txt", "old/plan-x.txt", false, db.DriveAuthor{Kind: "user", ID: f.creator.ID}); err != nil {
		t.Fatal(err)
	}
	reads("owner after a move", f.creatorTok, true)
	if rec := f.do(f.creatorTok, f.teamWS.ID, http.MethodDelete, "/api/threads/"+captain.ID, nil); rec.Code >= 300 {
		t.Fatalf("delete the captain: %d %s", rec.Code, rec.Body)
	}
	reads("owner after the source is deleted", f.creatorTok, false)
}
