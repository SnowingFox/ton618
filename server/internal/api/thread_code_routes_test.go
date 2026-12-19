package api

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/automations"
	"github.com/SnowingFox/ton618/server/internal/config"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/harness"
	"github.com/SnowingFox/ton618/server/internal/kv"
	"github.com/SnowingFox/ton618/server/internal/node"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/realtime"
	"github.com/SnowingFox/ton618/server/internal/target"
	"github.com/SnowingFox/ton618/server/internal/turn"
)

func TestThreadCodeSegments(t *testing.T) {
	for _, tc := range []struct {
		path string
		want string
	}{
		{"/api/threads/TH-12", "/api/threads/ID12"},
		{"/api/threads/th-12/messages", "/api/threads/ID12/messages"},
		{"/api/threads/TH%2D12/messages", "/api/threads/ID12/messages"},
		{"/api/threads/TH-12/turns/tu-1/edit", "/api/threads/ID12/turns/tu-1/edit"},
		{"/api/bots/TH-3/crew/th-12", "/api/bots/ID3/crew/ID12"},
		{"/api/captains/TH-3/crew/TH-12", "/api/captains/ID3/crew/ID12"},
		{"/api/captains/TH-3", "/api/captains/ID3"},
		// Not thread ids or encoded-slash smuggling: left alone.
		{"/api/threads", "/api/threads"},
		{"/api/threads/abe88bb5-1234", "/api/threads/abe88bb5-1234"},
		{"/api/threads/TH-12x", "/api/threads/TH-12x"},
		{"/api/bots/TH-3%2Fcrew%2FTH-12", "/api/bots/TH-3%2Fcrew%2FTH-12"},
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
	f.srv.SetAutomations(automations.NewService(f.store, f.srv.AutomationHooks(), automations.Options{Logf: func(string, ...any) {}}))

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

	// show: GET /threads/{code}, any case, and percent-encoded hyphen.
	encodedCrewCode := strings.Replace(crew.Code, "-", "%2D", 1)
	for _, code := range []string{crew.Code, strings.ToLower(crew.Code), encodedCrewCode} {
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

	// A crew's turn token: tell its captain and a fellow crew thread by code.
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

	// Query and body captainId / threadId filters resolve codes cleanly and hide private/unknown codes.
	rec := f.do(f.creatorTok, f.teamWS.ID, "GET", "/api/threads?archived=true&captainId="+strings.ToLower(bot.Code), nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("list threads by captain code: %d %s", rec.Code, rec.Body)
	}
	var crewList []protocol.Thread
	_ = json.Unmarshal(rec.Body.Bytes(), &crewList)
	if len(crewList) != 2 {
		t.Fatalf("list threads by captain code = %d threads, want 2", len(crewList))
	}
	for _, hiddenCode := range []string{private.Code, "TH-99999999"} {
		rec = f.do(f.viewerTok, f.teamWS.ID, "GET", "/api/threads?captainId="+hiddenCode, nil)
		var empty []protocol.Thread
		_ = json.Unmarshal(rec.Body.Bytes(), &empty)
		if rec.Code != http.StatusOK || len(empty) != 0 {
			t.Fatalf("list threads by hidden captain code %s: %d len=%d", hiddenCode, rec.Code, len(empty))
		}
	}
	iss, err := f.store.CreateIssue(f.ctx, protocol.Issue{
		WorkspaceID: f.teamWS.ID, CaptainID: bot.ID, Title: "Track by bot code", Status: protocol.IssueStatusTodo, Priority: protocol.IssuePriorityNormal,
	})
	if err != nil {
		t.Fatal(err)
	}
	rec = f.do(f.creatorTok, f.teamWS.ID, "GET", "/api/issues?captainId="+strings.ToLower(bot.Code), nil)
	var issList []protocol.Issue
	_ = json.Unmarshal(rec.Body.Bytes(), &issList)
	if rec.Code != http.StatusOK || len(issList) != 1 || issList[0].ID != iss.ID {
		t.Fatalf("list issues by captain code: %d %+v", rec.Code, issList)
	}
	rec = f.do(f.viewerTok, f.teamWS.ID, "GET", "/api/issues?captainId="+private.Code, nil)
	issList = nil
	_ = json.Unmarshal(rec.Body.Bytes(), &issList)
	if rec.Code != http.StatusOK || len(issList) != 0 {
		t.Fatalf("list issues by hidden captain code: %d %+v", rec.Code, issList)
	}
	rec = f.do(f.creatorTok, f.teamWS.ID, "POST", "/api/threads", map[string]any{
		"targetId": "tgt-" + f.teamWS.ID, "captainId": strings.ToLower(bot.Code), "title": "spawned by code",
	})
	var spawned protocol.Thread
	_ = json.Unmarshal(rec.Body.Bytes(), &spawned)
	if rec.Code != http.StatusCreated || spawned.CaptainID != bot.ID {
		t.Fatalf("create thread with captain code: %d %s", rec.Code, rec.Body)
	}
	if rec := f.do(f.creatorTok, f.teamWS.ID, "PATCH", "/api/threads/"+loose.Code, map[string]any{"captainId": bot.Code}); rec.Code != http.StatusOK {
		t.Fatalf("patch thread captainId by code: %d %s", rec.Code, rec.Body)
	}
	if got, _ := f.store.GetThread(f.ctx, loose.ID); got.CaptainID != bot.ID {
		t.Fatalf("patch thread captainId by code = %q, want %q", got.CaptainID, bot.ID)
	}
	if rec := f.do(f.creatorTok, f.teamWS.ID, "GET", "/api/wakeups?threadId="+strings.ToLower(crew.Code), nil); rec.Code != http.StatusOK {
		t.Fatalf("list wakeups by code: %d %s", rec.Code, rec.Body)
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
	notFound("viewer lists wakeups for private thread", f.viewerTok, "GET", "/api/wakeups?threadId="+private.Code, private.Code, nil)
	notFound("viewer spawns under private code", f.viewerTok, "POST", "/api/threads", private.Code, map[string]any{
		"targetId": "tgt-" + f.teamWS.ID, "captainId": private.Code, "title": "x",
	})
	notFound("spawn under non-captain thread code", f.creatorTok, "POST", "/api/threads", crew.Code, map[string]any{
		"targetId": "tgt-" + f.teamWS.ID, "captainId": crew.Code, "title": "x",
	})
	notFound("patch captainId to non-captain thread code", f.creatorTok, "PATCH", "/api/threads/"+loose.Code, crew.Code, map[string]any{
		"captainId": crew.Code,
	})
	notFound("recruit an unknown code", botTok, "POST", "/api/bots/"+bot.ID+"/crew", "TH-99999999", map[string]any{"threadId": "TH-99999999"})

	// Encoded-slash smuggling and unconditionally forbidden turn-token routes must return 403
	// (audited), never route to DELETE /bots/{id} or leak 404.
	if rec := f.do(botTok, "", "DELETE", "/api/bots/"+bot.Code+"%2Fcrew%2F"+sibling.Code, nil); rec.Code != http.StatusForbidden {
		t.Fatalf("bot encoded-slash delete: %d %s, want 403", rec.Code, rec.Body)
	}
	if _, err := f.store.GetThread(f.ctx, bot.ID); err != nil {
		t.Fatalf("bot must still exist after encoded-slash attempt: %v", err)
	}
	otherBot := f.thread("workspace", true)
	for _, tc := range []struct {
		name, tok, method, path string
		body                    any
	}{
		{"crew delete unknown code", crewTok, "DELETE", "/api/threads/TH-99999999", nil},
		{"crew approve private code", crewTok, "POST", "/api/threads/" + private.Code + "/approvals/a1/decide", map[string]any{"decision": "approve"}},
		{"crew release by code", crewTok, "DELETE", "/api/bots/" + bot.Code + "/crew/" + sibling.Code, nil},
		{"bot release on another bot UUID with unknown crew code", botTok, "DELETE", "/api/bots/" + otherBot.ID + "/crew/TH-99999999", nil},
		{"bot release on another bot UUID with private crew code", botTok, "DELETE", "/api/bots/" + otherBot.ID + "/crew/" + private.Code, nil},
	} {
		if rec := f.do(tc.tok, "", tc.method, tc.path, tc.body); rec.Code != http.StatusForbidden {
			t.Fatalf("%s: %d %s, want 403", tc.name, rec.Code, rec.Body)
		}
	}

	// Private thread cannot be probed through GET /api/issues?mentions=, ?assignee=, or ?threadId=
	// by either its code or its UUID.
	secretIss, err := f.store.CreateIssue(f.ctx, protocol.Issue{
		WorkspaceID: f.teamWS.ID, Title: "Mentions secret title", Description: "cc @editor's private",
		AssignedThreadID: private.ID, Status: protocol.IssueStatusTodo, Priority: protocol.IssuePriorityNormal,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.store.AddIssueLink(f.ctx, protocol.IssueLink{
		IssueID: secretIss.ID, Kind: protocol.IssueLinkThread, ThreadID: private.ID,
	}); err != nil {
		t.Fatal(err)
	}
	for _, query := range []string{
		"mentions=" + private.Code,
		"assignee=" + private.Code,
		"assignee=" + private.ID,
		"threadId=" + private.Code,
		"threadId=" + private.ID,
	} {
		rec = f.do(f.viewerTok, f.teamWS.ID, "GET", "/api/issues?"+query, nil)
		var leaked []protocol.Issue
		_ = json.Unmarshal(rec.Body.Bytes(), &leaked)
		for _, item := range leaked {
			if item.ID == secretIss.ID {
				t.Fatalf("viewer probed private thread via /api/issues?%s: got %+v", query, leaked)
			}
		}
	}

	// Subroute params after a rewritten TH-n code still arrive unescaped in chi's RoutePath.
	{
		req := httptest.NewRequest(http.MethodGet, "/api/threads/"+crew.Code+"/attachments/my%20file.png", nil)
		rctx := chi.NewRouteContext()
		rctx.RoutePath = "/threads/" + crew.Code + "/attachments/my%20file.png"
		req = req.WithContext(context.WithValue(req.Context(), chi.RouteCtxKey, rctx))
		p := auth.Principal{Kind: auth.PrincipalUser, WorkspaceID: f.teamWS.ID, UserID: f.creator.ID, Role: auth.RoleOwner, Scopes: []auth.Scope{auth.ScopeAll}}
		rec := httptest.NewRecorder()
		rewritten, ok := f.srv.resolveThreadCodeRoute(rec, req, p)
		if !ok {
			t.Fatalf("resolveThreadCodeRoute failed: %d %s", rec.Code, rec.Body)
		}
		if want := "/threads/" + crew.ID + "/attachments/my file.png"; rctx.RoutePath != want {
			t.Fatalf("rctx.RoutePath = %q, want %q (u.Path=%q, u.RawPath=%q)", rctx.RoutePath, want, rewritten.URL.Path, rewritten.URL.RawPath)
		}
	}

	// API keys lacking the route's scope get 403 before thread code lookup (no 404 existence oracle).
	ownerP := auth.Principal{
		Kind: auth.PrincipalUser, WorkspaceID: f.teamWS.ID, UserID: f.creator.ID,
		Role: auth.RoleOwner, Scopes: []auth.Scope{auth.ScopeAll},
	}
	gwKey, err := f.authn.CreateAPIKey(f.ctx, ownerP, auth.CreateAPIKeyInput{Name: "gw-only", Scopes: []auth.Scope{auth.ScopeGateway}})
	if err != nil {
		t.Fatal(err)
	}
	readKey, err := f.authn.CreateAPIKey(f.ctx, ownerP, auth.CreateAPIKeyInput{Name: "read-only", Scopes: []auth.Scope{auth.ScopeRead}})
	if err != nil {
		t.Fatal(err)
	}
	for _, code := range []string{crew.Code, "TH-99999999"} {
		if rec := f.do(gwKey.Secret, "", "GET", "/api/threads/"+code, nil); rec.Code != http.StatusForbidden || codeOf(rec) != "insufficient_scope" {
			t.Fatalf("gateway key GET %s: %d %s, want 403 insufficient_scope", code, rec.Code, rec.Body)
		}
		if rec := f.do(readKey.Secret, "", "POST", "/api/threads/"+code+"/cancel", nil); rec.Code != http.StatusForbidden || codeOf(rec) != "insufficient_scope" {
			t.Fatalf("read key POST cancel %s: %d %s, want 403 insufficient_scope", code, rec.Code, rec.Body)
		}
	}

	// Another workspace's thread: its code means nothing here (it may name a team thread instead,
	// so only check it never resolves to the foreign one).
	rec = f.do(f.creatorTok, f.teamWS.ID, "GET", "/api/threads/"+foreign.Code, nil)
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

type recordedTellEvent struct {
	kind     string // "turn" | "steer"
	threadID string
	text     string
}

type steerableCodeTestRunner struct {
	mu      sync.Mutex
	holdFor map[string]chan struct{}
	events  chan recordedTellEvent
}

func (r *steerableCodeTestRunner) ID() protocol.HarnessID { return protocol.HarnessClaudeCode }

func (r *steerableCodeTestRunner) StartTurn(_ context.Context, _ target.ExecutionTarget, req harness.TurnRequest, _ harness.Callbacks) (harness.ActiveTurn, error) {
	r.mu.Lock()
	hold := r.holdFor[req.ThreadID]
	r.mu.Unlock()
	r.events <- recordedTellEvent{kind: "turn", threadID: req.ThreadID, text: req.Prompt}
	return &steerableCodeTestTurn{threadID: req.ThreadID, hold: hold, events: r.events}, nil
}

type steerableCodeTestTurn struct {
	threadID string
	hold     chan struct{}
	events   chan recordedTellEvent
	cancelCh sync.Once
	closed   chan struct{}
}

func (a *steerableCodeTestTurn) Steer(_ context.Context, text string) error {
	a.events <- recordedTellEvent{kind: "steer", threadID: a.threadID, text: text}
	return nil
}

func (a *steerableCodeTestTurn) SteerWithOptions(_ context.Context, in harness.SteerInput) (harness.SteerReceipt, error) {
	a.events <- recordedTellEvent{kind: "steer", threadID: a.threadID, text: in.Text}
	return harness.SteerReceipt{SteerID: in.SteerID, Status: "queued"}, nil
}

func (a *steerableCodeTestTurn) CancelSteer(context.Context, string) error { return nil }

func (a *steerableCodeTestTurn) Cancel(context.Context) error {
	if a.hold != nil {
		a.cancelCh.Do(func() {
			select {
			case <-a.hold:
			default:
				close(a.hold)
			}
		})
	}
	return nil
}

func (a *steerableCodeTestTurn) Wait() (*harness.TurnOutcome, error) {
	if a.hold != nil {
		<-a.hold
	}
	return &harness.TurnOutcome{FinalText: "ok"}, nil
}

// TestCrewTellAndSteerByCodeDeliversToExactRecipient verifies end-to-end on an isolated fake
// harness + embedded node (no live models) that tell/steer by TH-n code delivers strictly to the
// intended thread (captain, sibling, crew), steers live turns, works past page 1, and never
// misdirects or delivers on refused/unknown/private codes.
func TestCrewTellAndSteerByCodeDeliversToExactRecipient(t *testing.T) {
	store := openAPITestDB(t)
	ctx := context.Background()
	base := t.TempDir()
	tag := randomHex(4)

	owner, ws, err := store.ProvisionUserWithPersonalWorkspace(ctx, db.ProvisionUserInput{
		Email: "tell-owner-" + tag + "@example.com", Name: "Owner", EmailVerified: true,
		Provider: "email", ProviderUserID: "tell-owner-" + tag + "@example.com",
	})
	if err != nil {
		t.Fatal(err)
	}
	member, memberWS, err := store.ProvisionUserWithPersonalWorkspace(ctx, db.ProvisionUserInput{
		Email: "tell-member-" + tag + "@example.com", Name: "Member", EmailVerified: true,
		Provider: "email", ProviderUserID: "tell-member-" + tag + "@example.com",
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := store.AddWorkspaceMember(ctx, ws.ID, member.ID, "member"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		c := context.Background()
		_, _ = store.Pool().Exec(c, `DELETE FROM workspaces WHERE id = ANY($1)`, []string{ws.ID, memberWS.ID})
		_, _ = store.Pool().Exec(c, `DELETE FROM users WHERE id = ANY($1)`, []string{owner.ID, member.ID})
	})

	nodeID := "node-tell-" + tag
	if _, err := store.UpsertNode(ctx, protocol.NodeInfo{
		ID: nodeID, WorkspaceID: ws.ID, Name: "Isolated", Kind: "daemon", Access: "shared", Status: protocol.NodeStatusOnline,
	}); err != nil {
		t.Fatal(err)
	}
	tgt, err := store.CreateTarget(ctx, protocol.ExecutionTarget{
		ID: "tgt-tell-" + tag, WorkspaceID: ws.ID, NodeID: nodeID, Name: "Isolated", Kind: protocol.TargetKindLocal,
		Status: protocol.TargetStatusOnline, DefaultCwd: base,
	})
	if err != nil {
		t.Fatal(err)
	}

	mk := func(th protocol.Thread) protocol.Thread {
		t.Helper()
		th.WorkspaceID, th.TargetID, th.Cwd = ws.ID, tgt.ID, base
		th.Harness, th.Status, th.TitleSource = protocol.HarnessClaudeCode, protocol.ThreadStatusIdle, "user"
		if th.CreatedByUserID == "" {
			th.CreatedByUserID = owner.ID
		}
		created, err := store.CreateThread(ctx, th)
		if err != nil {
			t.Fatal(err)
		}
		return created
	}
	captain := mk(protocol.Thread{Title: "galaxia", IsCaptain: true, BotHome: filepath.Join(base, "bot-home")})
	// Advance next_thread_number past 500 so crew/sibling codes simulate threads well past page 1.
	if _, err := store.Pool().Exec(ctx, `UPDATE workspaces SET next_thread_number = 2660 WHERE id = $1`, ws.ID); err != nil {
		t.Fatal(err)
	}
	crew := mk(protocol.Thread{Title: "crew-a", CaptainID: captain.ID})
	sibling := mk(protocol.Thread{Title: "crew-b", CaptainID: captain.ID})
	loose := mk(protocol.Thread{Title: "unrelated"})
	private := mk(protocol.Thread{Title: "member-private", CreatedByUserID: member.ID, Visibility: "private"})
	if sibling.Code != "TH-2661" {
		t.Fatalf("expected high code TH-2661, got %q", sibling.Code)
	}

	events := make(chan recordedTellEvent, 16)
	runner := &steerableCodeTestRunner{holdFor: map[string]chan struct{}{}, events: events}
	hub := node.NewNodeHub(ws.ID, nil)
	hub.RegisterEmbedded(node.NewEmbeddedLocalNode(nodeID, ws.ID, "", filepath.Join(base, "wt")))
	reg := harness.NewRegistry(nil)
	reg.Register(runner)
	coord := turn.NewCoordinator(store, hub, reg, nil, nil)
	coord.SetCrewWakeDebounce(10 * time.Second)
	coord.SetStrictNodeTenancy(true)
	t.Cleanup(func() {
		shutCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		coord.Shutdown(shutCtx)
	})

	cfg := config.Load()
	cfg.AuthMode = "jwt"
	kvMem := kv.NewMemory()
	authSvc := auth.NewService(store, kvMem, cfg, auth.Options{})
	authSvc.SetSessionStore(store)
	coord.SetTurnTokenIssuer(authSvc)
	router := NewServer(Dependencies{
		Config: cfg, DB: store, Auth: authSvc, KV: kvMem, NodeHub: hub, Coordinator: coord, RealtimeHub: realtime.NewHub(store),
	}).Router()

	ownerTok, _, _, err := authSvc.CreateSessionWithKind(ctx, ws.ID, owner.ID, "test", "desktop")
	if err != nil {
		t.Fatal(err)
	}
	crewTok, err := authSvc.IssueTurnTokenForUser(ctx, ws.ID, owner.ID, crew.ID, "tu-crew-"+tag, "", "", time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	botTok, err := authSvc.IssueTurnTokenForUser(ctx, ws.ID, owner.ID, captain.ID, "tu-bot-"+tag, "", "", time.Hour)
	if err != nil {
		t.Fatal(err)
	}

	do := func(tok, method, path string, body any) *httptest.ResponseRecorder {
		t.Helper()
		var buf bytes.Buffer
		if body != nil {
			_ = json.NewEncoder(&buf).Encode(body)
		}
		req := httptest.NewRequest(method, path, &buf)
		req.Header.Set("Authorization", "Bearer "+tok)
		if body != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		return rec
	}

	expectEvent := func(wantKind, wantThreadID, wantSubstr string) {
		t.Helper()
		select {
		case ev := <-events:
			if ev.kind != wantKind || ev.threadID != wantThreadID || !strings.Contains(ev.text, wantSubstr) {
				t.Fatalf("got event %+v, want kind=%s thread=%s containing %q", ev, wantKind, wantThreadID, wantSubstr)
			}
		case <-time.After(5 * time.Second):
			t.Fatalf("timed out waiting for %s event on thread %s", wantKind, wantThreadID)
		}
	}
	expectNoEvent := func() {
		t.Helper()
		select {
		case ev := <-events:
			t.Fatalf("unexpected delivery event: %+v", ev)
		default:
		}
	}

	// 1. Crew tells its captain by lowercase code and percent-encoded hyphen -> 201 and exact delivery to captain.ID.
	for _, code := range []string{strings.ToLower(captain.Code), strings.Replace(captain.Code, "-", "%2D", 1)} {
		if rec := do(crewTok, "POST", "/api/threads/"+code+"/messages", map[string]any{"message": "ping captain"}); rec.Code != http.StatusCreated {
			t.Fatalf("crew tell captain (%s): %d %s", code, rec.Code, rec.Body)
		}
		expectEvent("turn", captain.ID, "[message from "+crew.Code+` "crew-a"]`+"\nping captain")
		_ = coord.WaitThreadIdle(ctx, captain.ID)
	}

	// 2. Crew tells sibling crew by high code (TH-2661) -> 201 and exact delivery to sibling.ID.
	if rec := do(crewTok, "POST", "/api/threads/"+sibling.Code+"/messages", map[string]any{"message": "sync branch"}); rec.Code != http.StatusCreated {
		t.Fatalf("crew tell sibling: %d %s", rec.Code, rec.Body)
	}
	expectEvent("turn", sibling.ID, "[message from "+crew.Code+` "crew-a"]`+"\nsync branch")
	_ = coord.WaitThreadIdle(ctx, sibling.ID)

	// 3. Captain tells crew by code -> 201 and exact delivery to crew.ID.
	if rec := do(botTok, "POST", "/api/threads/"+crew.Code+"/messages", map[string]any{"message": "ship it"}); rec.Code != http.StatusCreated {
		t.Fatalf("bot tell crew: %d %s", rec.Code, rec.Body)
	}
	expectEvent("turn", crew.ID, "[message from "+captain.Code+` "galaxia"]`+"\nship it")
	_ = coord.WaitThreadIdle(ctx, crew.ID)

	// 4. Live turn on captain: tell by code steers (202) and direct POST /steer by code steers (200),
	//    both strictly on captain.ID.
	hold := make(chan struct{})
	runner.mu.Lock()
	runner.holdFor[captain.ID] = hold
	runner.mu.Unlock()
	if rec := do(ownerTok, "POST", "/api/threads/"+captain.Code+"/turns", map[string]any{"message": "long work"}); rec.Code != http.StatusCreated {
		t.Fatalf("start live turn by code: %d %s", rec.Code, rec.Body)
	}
	expectEvent("turn", captain.ID, "long work")

	if rec := do(crewTok, "POST", "/api/threads/"+captain.Code+"/messages", map[string]any{"message": "mid-turn update"}); rec.Code != http.StatusAccepted {
		t.Fatalf("crew steer captain by code: %d %s", rec.Code, rec.Body)
	}
	expectEvent("steer", captain.ID, "[message from "+crew.Code+` "crew-a"]`+"\nmid-turn update")

	if rec := do(ownerTok, "POST", "/api/threads/"+strings.ToLower(captain.Code)+"/steer", map[string]any{"text": "owner steer"}); rec.Code != http.StatusOK {
		t.Fatalf("owner steer by code: %d %s", rec.Code, rec.Body)
	}
	expectEvent("steer", captain.ID, "owner steer")

	if rec := do(ownerTok, "POST", "/api/threads/"+captain.Code+"/cancel", nil); rec.Code != http.StatusNoContent {
		t.Fatalf("cancel live turn by code: %d %s", rec.Code, rec.Body)
	}
	_ = coord.WaitThreadIdle(ctx, captain.ID)

	// 5. Refused / unknown / private targets deliver nothing.
	for _, tc := range []struct {
		name string
		code string
		want int
	}{
		{"self", crew.Code, http.StatusForbidden},
		{"unrelated", loose.Code, http.StatusForbidden},
		{"private", private.Code, http.StatusNotFound},
		{"unknown", "TH-99999999", http.StatusNotFound},
	} {
		rec := do(crewTok, "POST", "/api/threads/"+tc.code+"/messages", map[string]any{"message": "must not deliver"})
		if rec.Code != tc.want {
			t.Fatalf("tell %s (%s): %d %s, want %d", tc.name, tc.code, rec.Code, rec.Body, tc.want)
		}
	}
	expectNoEvent()
}
