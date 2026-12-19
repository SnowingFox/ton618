package api

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

func TestThreadCodeSegments(t *testing.T) {
	for _, tc := range []struct {
		path string
		want string
	}{
		{"/api/threads/TH-12", "/api/threads/ID12"},
		{"/api/threads/th-12/messages", "/api/threads/ID12/messages"},
		{"/api/threads/TH-12/turns/tu-1/edit", "/api/threads/ID12/turns/tu-1/edit"},
		{"/api/bots/TH-3/crew/th-12", "/api/bots/ID3/crew/ID12"},
		{"/api/captains/TH-3/crew/TH-12", "/api/captains/ID3/crew/ID12"},
		{"/api/captains/TH-3", "/api/captains/ID3"},
		// Not thread ids: left alone.
		{"/api/threads", "/api/threads"},
		{"/api/threads/abe88bb5-1234", "/api/threads/abe88bb5-1234"},
		{"/api/threads/TH-12x", "/api/threads/TH-12x"},
		{"/api/issues/TH-12", "/api/issues/TH-12"},
		{"/api/threads/ID3/turns/TH-12/edit", "/api/threads/ID3/turns/TH-12/edit"},
		{"/api/bots/ID3/soul", "/api/bots/ID3/soul"},
		// chi's RoutePath under /api.
		{"/threads/TH-12/cancel", "/threads/ID12/cancel"},
	} {
		got := swapThreadCodes(tc.path, map[string]string{"TH-12": "ID12", "TH-3": "ID3"})
		if got != tc.want {
			t.Errorf("swapThreadCodes(%q) = %q, want %q", tc.path, got, tc.want)
		}
	}
}

// TestThreadRoutesAcceptCodes (TON-211): every thread route takes a thread code where it takes
// an id, in the caller's workspace and visibility. A crew's turn token messages its captain and
// fellow crew by code; unknown codes, other workspaces' codes and private threads are the same
// 404 naming the code.
func TestThreadRoutesAcceptCodes(t *testing.T) {
	f := newSharingFixture(t)

	bot := f.thread("workspace", true)
	mkCrew := func(title string) protocol.Thread {
		t.Helper()
		th, err := f.store.CreateThread(f.ctx, protocol.Thread{
			WorkspaceID: f.teamWS.ID, TargetID: "tgt-" + f.teamWS.ID, CreatedByUserID: f.creator.ID,
			Visibility: "workspace", Title: title, Harness: protocol.HarnessClaudeCode,
			Status: protocol.ThreadStatusIdle, CaptainID: bot.ID,
		})
		if err != nil {
			t.Fatal(err)
		}
		return th
	}
	crew := mkCrew("crew")
	sibling := mkCrew("sibling")
	private, err := f.store.CreateThread(f.ctx, protocol.Thread{
		WorkspaceID: f.teamWS.ID, TargetID: "tgt-" + f.teamWS.ID, CreatedByUserID: f.editor.ID,
		Visibility: "private", Title: "editor's private", Harness: protocol.HarnessClaudeCode, Status: protocol.ThreadStatusIdle,
	})
	if err != nil {
		t.Fatal(err)
	}
	foreign, err := f.store.CreateThread(f.ctx, protocol.Thread{
		WorkspaceID: f.otherWS.ID, TargetID: "tgt-" + f.otherWS.ID, CreatedByUserID: f.outsider.ID,
		Visibility: "workspace", Title: "foreign", Harness: protocol.HarnessClaudeCode, Status: protocol.ThreadStatusIdle,
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, th := range []protocol.Thread{bot, crew, sibling, private, foreign} {
		if !threadCodeRe.MatchString(th.Code) {
			t.Fatalf("thread %s has code %q", th.Title, th.Code)
		}
	}

	threadOf := func(rec interface{ Bytes() []byte }) protocol.Thread {
		var d struct {
			Thread protocol.Thread `json:"thread"`
		}
		_ = json.Unmarshal(rec.Bytes(), &d)
		return d.Thread
	}

	// show: GET /threads/{code}, any case.
	for _, code := range []string{crew.Code, strings.ToLower(crew.Code)} {
		rec := f.do(f.creatorTok, f.teamWS.ID, "GET", "/api/threads/"+code, nil)
		if rec.Code != http.StatusOK || threadOf(rec.Body).ID != crew.ID {
			t.Fatalf("GET /threads/%s: %d %s", code, rec.Code, rec.Body)
		}
	}
	// update: PATCH /threads/{code}.
	if rec := f.do(f.creatorTok, f.teamWS.ID, "PATCH", "/api/threads/"+crew.Code, map[string]any{"title": "crew renamed"}); rec.Code != http.StatusOK {
		t.Fatalf("PATCH by code: %d %s", rec.Code, rec.Body)
	}
	if got, _ := f.store.GetThread(f.ctx, crew.ID); got.Title != "crew renamed" {
		t.Fatalf("PATCH by code renamed %q", got.Title)
	}
	// cancel: POST /threads/{code}/cancel (no live turn: 204).
	if rec := f.do(f.creatorTok, f.teamWS.ID, "POST", "/api/threads/"+crew.Code+"/cancel", nil); rec.Code != http.StatusNoContent {
		t.Fatalf("cancel by code: %d %s", rec.Code, rec.Body)
	}

	// A crew's turn token: tell its captain and a fellow crew thread by code. The coordinator has
	// no runtime for the target, so the turn itself may fail to start; what matters is that the
	// allowlist and the handler accept the code (no 403/404).
	crewTok, err := f.authn.IssueTurnTokenForUser(f.ctx, f.teamWS.ID, f.creator.ID, crew.ID, "tu-crew-"+randomHex(3), "", "", time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	for _, to := range []protocol.Thread{bot, sibling} {
		for _, code := range []string{to.Code, strings.ToLower(to.Code)} {
			rec := f.do(crewTok, "", "POST", "/api/threads/"+code+"/messages", map[string]any{"message": "ready for review"})
			if rec.Code == http.StatusForbidden || rec.Code == http.StatusNotFound {
				t.Fatalf("crew tells %s (%s): %d %s", to.Title, code, rec.Code, rec.Body)
			}
		}
	}
	// ...and still not a thread outside its crew, by code or id.
	if rec := f.do(crewTok, "", "POST", "/api/threads/"+private.Code+"/messages", map[string]any{"message": "x"}); rec.Code != http.StatusNotFound {
		t.Fatalf("crew tells a private thread by code: %d %s", rec.Code, rec.Body)
	}
	loose := f.thread("workspace", false)
	if rec := f.do(crewTok, "", "POST", "/api/threads/"+loose.Code+"/messages", map[string]any{"message": "x"}); rec.Code != http.StatusForbidden {
		t.Fatalf("crew tells an unrelated thread by code: %d %s", rec.Code, rec.Body)
	}

	// The bot's turn token: release and recruit its crew by code (path and body).
	botTok, err := f.authn.IssueTurnTokenForUser(f.ctx, f.teamWS.ID, f.creator.ID, bot.ID, "tu-bot-"+randomHex(3), "", "", time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if rec := f.do(botTok, "", "DELETE", "/api/bots/"+bot.Code+"/crew/"+strings.ToLower(sibling.Code), nil); rec.Code != http.StatusNoContent {
		t.Fatalf("release by code: %d %s", rec.Code, rec.Body)
	}
	if got, _ := f.store.GetThread(f.ctx, sibling.ID); !got.Archived || got.CaptainID != bot.ID {
		t.Fatalf("released by code = archived %v captain %q", got.Archived, got.CaptainID)
	}
	if rec := f.do(botTok, "", "POST", "/api/captains/"+bot.ID+"/crew", map[string]any{"threadId": sibling.Code}); rec.Code != http.StatusOK {
		t.Fatalf("recruit by code: %d %s", rec.Code, rec.Body)
	}

	// Unknown, foreign and private codes: the same 404, naming the code, never the thread.
	notFound := func(name, tok, method, path, code string, body any) {
		t.Helper()
		rec := f.do(tok, f.teamWS.ID, method, path, body)
		if rec.Code != http.StatusNotFound || codeOf(rec) != "not_found" {
			t.Fatalf("%s: %d %s", name, rec.Code, rec.Body)
		}
		var e struct {
			Error string `json:"error"`
		}
		_ = json.Unmarshal(rec.Body.Bytes(), &e)
		if e.Error != "thread "+strings.ToUpper(code)+" not found" {
			t.Fatalf("%s: error %q, want it to name %s only", name, e.Error, code)
		}
	}
	notFound("unknown code", f.creatorTok, "GET", "/api/threads/TH-99999999", "TH-99999999", nil)
	notFound("unknown code tell", crewTok, "POST", "/api/threads/th-99999999/messages", "TH-99999999", map[string]any{"message": "x"})
	notFound("viewer reads the editor's private thread", f.viewerTok, "GET", "/api/threads/"+private.Code, private.Code, nil)
	notFound("viewer cancels it", f.viewerTok, "POST", "/api/threads/"+private.Code+"/cancel", private.Code, nil)
	notFound("recruit an unknown code", botTok, "POST", "/api/bots/"+bot.ID+"/crew", "TH-99999999", map[string]any{"threadId": "TH-99999999"})
	// Another workspace's thread: its code means nothing here (it may name a team thread instead,
	// so only check it never resolves to the foreign one).
	rec := f.do(f.creatorTok, f.teamWS.ID, "GET", "/api/threads/"+foreign.Code, nil)
	if rec.Code == http.StatusOK && threadOf(rec.Body).ID == foreign.ID {
		t.Fatalf("foreign code leaked the foreign thread: %s", rec.Body)
	}
	// The outsider can't reach team codes either.
	rec = f.do(f.outsideTok, "", "GET", "/api/threads/"+crew.Code, nil)
	if rec.Code == http.StatusOK && threadOf(rec.Body).ID == crew.ID {
		t.Fatalf("outsider resolved a team code: %s", rec.Body)
	}
	// The editor (creator of the private thread) does see it by code.
	if rec := f.do(f.editorTok, f.teamWS.ID, "GET", "/api/threads/"+private.Code, nil); rec.Code != http.StatusOK || threadOf(rec.Body).ID != private.ID {
		t.Fatalf("editor reads own private thread by code: %d %s", rec.Code, rec.Body)
	}
}
