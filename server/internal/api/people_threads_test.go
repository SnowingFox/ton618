package api

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/gorilla/websocket"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// Captains and crew only read the threads that a person opened (TON-620). Two ways in: a turn token, and the `ton` CLI on that
// person's own computer, which has their sign-in and names its thread.
func TestCaptainsOnlyReadThreadsThatPeopleOpened(t *testing.T) {
	f := newSharingFixture(t)
	place := f.thread("workspace", false).TargetID
	mk := func(th protocol.Thread) protocol.Thread {
		t.Helper()
		th.WorkspaceID, th.CreatedByUserID, th.Visibility, th.Status = f.teamWS.ID, f.creator.ID, "workspace", protocol.ThreadStatusIdle
		th.TargetID = place
		out, err := f.store.CreateThread(f.ctx, th)
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	captain := mk(protocol.Thread{Title: "Captain", IsCaptain: true})
	crew := mk(protocol.Thread{Title: "Crew", CaptainID: captain.ID})
	crewOfCrew := mk(protocol.Thread{Title: "Crew of crew", CaptainID: crew.ID})
	theirs := mk(protocol.Thread{Title: "Opened by a person"})
	helper := mk(protocol.Thread{Title: "Started by the agent in it", CaptainID: theirs.ID})
	side := mk(protocol.Thread{Title: "Side thread", ParentThreadID: theirs.ID})

	type caller struct {
		name, token string
		headers     map[string]string
	}
	agents := func(th protocol.Thread) []caller {
		t.Helper()
		tok, err := f.authn.IssueTurnTokenForUser(f.ctx, f.teamWS.ID, f.creator.ID, th.ID, "turn-"+th.ID[:8], "", "", 0)
		if err != nil {
			t.Fatal(err)
		}
		return []caller{
			{th.Title + ", turn token", tok, nil},
			{th.Title + ", a person's sign-in", f.creatorTok, map[string]string{ActingThreadHeader: th.ID}},
		}
	}
	call := func(c caller, method, path string, body any) (int, string, string) {
		rec := f.doWith(c.token, f.teamWS.ID, method, path, body, c.headers)
		var e struct{ Code, Message string }
		_ = json.Unmarshal(rec.Body.Bytes(), &e)
		return rec.Code, e.Code, e.Message
	}

	for _, of := range []protocol.Thread{captain, crew, crewOfCrew} {
		for _, agent := range agents(of) {
			t.Run(agent.name, func(t *testing.T) {
				for _, target := range []protocol.Thread{theirs, helper, side} {
					at := "/api/threads/" + target.ID
					for _, c := range []struct {
						method, path string
						body         any
					}{
						{"POST", at + "/turns", map[string]any{"message": "do this"}},
						{"POST", at + "/messages", map[string]any{"message": "do this"}},
						{"POST", at + "/steer", map[string]any{"text": "do this"}},
						{"POST", at + "/cancel", nil},
						{"POST", at + "/btw", map[string]any{"question": "why"}},
						{"POST", at + "/compact", nil},
						{"POST", at + "/worktree", map[string]any{"path": "/tmp/x"}},
						{"POST", at + "/wakeups", map[string]any{"in": "1h", "message": "again"}},
						{"POST", at + "/side-threads", map[string]any{"message": "look"}},
						{"PATCH", at, map[string]any{"title": "Mine"}},
						{"PATCH", at, map[string]any{"archived": true}},
						{"PATCH", at, map[string]any{"captainId": captain.ID}},
						{"DELETE", at, nil},
						{"POST", "/api/threads/" + target.Code + "/messages", map[string]any{"message": "do this"}},
					} {
						if status, code, msg := call(agent, c.method, c.path, c.body); status != http.StatusForbidden || code != errCodePersonThread || !strings.Contains(msg, "Start your own crew thread for this") {
							t.Errorf("%s %s on %q: %d %s %q", c.method, c.path, target.Title, status, code, msg)
						}
					}
					if status, _, _ := call(agent, "GET", at, nil); status != http.StatusOK {
						t.Errorf("reading %q: %d", target.Title, status)
					}
				}
			})
		}
	}
	for _, agent := range agents(captain) {
		for _, root := range []string{"captains", "bots"} {
			if status, code, msg := call(agent, "POST", "/api/"+root+"/"+captain.ID+"/crew", map[string]any{"threadId": theirs.ID}); status != http.StatusForbidden || code != errCodePersonThread {
				t.Errorf("%s recruits by %s: %d %s %q", agent.name, root, status, code, msg)
			}
		}
		// Its own crew stays its own.
		if status, _, msg := call(agent, "DELETE", "/api/captains/"+captain.ID+"/crew/"+crew.ID, nil); status >= 300 {
			t.Errorf("%s releases crew: %d %s", agent.name, status, msg)
		}
		if status, _, msg := call(agent, "POST", "/api/captains/"+captain.ID+"/crew", map[string]any{"threadId": crew.ID}); status >= 300 {
			t.Errorf("%s takes its crew back: %d %s", agent.name, status, msg)
		}
	}
	if now, _ := f.store.GetThread(f.ctx, theirs.ID); now.Title != theirs.Title || now.CaptainID != "" || now.Archived {
		t.Fatalf("the person's thread changed: %+v", now)
	}

	// Giving it an issue or a step of a flow is handing out work too.
	for _, agent := range agents(captain) {
		if status, code, msg := call(agent, "POST", "/api/issues", map[string]any{"title": "Do it", "captainId": captain.ID, "assignedThreadId": theirs.ID}); status != http.StatusForbidden || code != errCodePersonThread {
			t.Errorf("%s assigns an issue: %d %s %q", agent.name, status, code, msg)
		}
		if status, _, msg := call(agent, "POST", "/api/flows", map[string]any{"title": "Plan", "captainId": captain.ID, "steps": []map[string]any{{"key": "a", "title": "A", "thread": theirs.ID}}}); status != http.StatusForbidden || !strings.Contains(msg, "Start your own crew thread") {
			t.Errorf("%s plans it into a flow: %d %q", agent.name, status, msg)
		}
	}

	base, target := 30.0, 10.0
	var outcome protocol.Outcome
	rec := f.do(agents(captain)[0].token, f.teamWS.ID, "POST", "/api/outcomes", protocol.CreateOutcomeRequest{Metric: "Latency", Unit: "ms", Baseline: &base, Target: &target, BudgetOneTimeUSD: 40})
	if err := json.Unmarshal(rec.Body.Bytes(), &outcome); err != nil || rec.Code >= 300 {
		t.Fatalf("outcome: %d %s", rec.Code, rec.Body)
	}
	for _, agent := range agents(captain) {
		if status, code, msg := call(agent, "POST", "/api/outcomes/"+outcome.ID+"/links", protocol.LinkOutcomeRequest{Thread: theirs.ID}); status != http.StatusForbidden || code != errCodePersonThread {
			t.Errorf("%s counts it toward an outcome: %d %s %q", agent.name, status, code, msg)
		}
	}

	// The agent of a person's thread, and one that it started, are as before: they report to each other.
	for _, agent := range agents(helper) {
		if status, code, _ := call(agent, "POST", "/api/threads/"+theirs.ID+"/messages", map[string]any{"message": "done"}); code == errCodePersonThread {
			t.Errorf("%s can't report back: %d %s", agent.name, status, code)
		}
	}
	for _, agent := range agents(theirs) {
		if status, code, msg := call(agent, "POST", "/api/threads/"+theirs.ID+"/messages", map[string]any{"message": "x"}); code == errCodePersonThread {
			t.Errorf("%s: %d %s %s", agent.name, status, code, msg)
		}
	}

	// What an agent of a captain starts is crew, also when it doesn't say so.
	for _, agent := range agents(captain) {
		rec := f.doWith(agent.token, f.teamWS.ID, "POST", "/api/threads", map[string]any{"title": "New", "targetId": captain.TargetID}, agent.headers)
		var started protocol.Thread
		if _ = json.Unmarshal(rec.Body.Bytes(), &started); rec.Code != http.StatusCreated || started.CaptainID != captain.ID {
			t.Errorf("%s starts a thread: %d, captain %q, %s", agent.name, rec.Code, started.CaptainID, rec.Body)
		}
	}

	// The person renames it, and adds it to a crew by hand. From then on the captain drives it.
	person := caller{token: f.creatorTok}
	if status, _, msg := call(person, "PATCH", "/api/threads/"+theirs.ID, map[string]any{"title": "Renamed"}); status != http.StatusOK {
		t.Fatalf("the person renames: %d %s", status, msg)
	}
	if status, _, msg := call(person, "POST", "/api/captains/"+captain.ID+"/crew", map[string]any{"threadId": theirs.ID}); status != http.StatusOK {
		t.Fatalf("the person adds it to a crew: %d %s", status, msg)
	}
	for _, agent := range agents(captain) {
		if status, code, msg := call(agent, "POST", "/api/threads/"+theirs.ID+"/cancel", nil); code == errCodePersonThread || status == http.StatusForbidden {
			t.Errorf("%s drives its new crew: %d %s %s", agent.name, status, code, msg)
		}
	}
}

// The same over a thread's socket.
func TestCaptainsOnlyReadPeoplesThreadsOverTheSocket(t *testing.T) {
	f := newWSFixture(t)
	took := socketCauses{got: make(chan string, 1)}
	f.hub.SetActions(took)
	captain, err := f.store.CreateThread(t.Context(), protocol.Thread{WorkspaceID: f.team.ID, TargetID: f.target.ID, Title: "Captain", IsCaptain: true, Visibility: "workspace", CreatedByUserID: f.owner.ID})
	if err != nil {
		t.Fatal(err)
	}
	conn, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(f.ts.URL, "http")+"/ws/threads/"+f.thread.ID+"?token="+f.ownerSess, http.Header{ActingThreadHeader: {captain.ID}})
	if err != nil {
		t.Fatal("reading stays:", err)
	}
	defer conn.Close()
	if err := conn.WriteJSON(map[string]any{"type": "turn.steer", "text": "do this", "threadId": f.thread.ID}); err != nil {
		t.Fatal(err)
	}
	for {
		var ev map[string]any
		if err := conn.ReadJSON(&ev); err != nil {
			t.Fatal("no refusal:", err)
		}
		if strings.Contains(strings.ToLower(mustJSON(ev)), "read_only") || strings.Contains(mustJSON(ev), "error") {
			break
		}
	}
	select {
	case got := <-took.got:
		t.Fatalf("the command ran: %s", got)
	default:
	}
}

// /api/admin is the platform operator's. What a workspace's owners have nowhere else yet stays open to them, for their own
// workspace only (TON-620, TON-622).
func TestAdminRoutesAreTheOperators(t *testing.T) {
	f := newSharingFixture(t)
	owner := auth.Principal{Kind: auth.PrincipalUser, WorkspaceID: f.teamWS.ID, UserID: f.creator.ID, Role: auth.RoleOwner, Scopes: []auth.Scope{auth.ScopeAll}}
	if f.srv.isBillingOperatorPrincipal(owner) {
		t.Fatal("the fixture's owner is the operator")
	}
	for route, want := range map[string]int{
		"GET /overview": 200, "GET /usage-overview": 200, "GET /events": 200, "GET /runs": 200, "GET /stability": 200, "GET /gateway": 200, "GET /audit": 200,
		"GET /usage-overview?scope=all": 403, "GET /machines": 403, "GET /machines/m/metrics": 403, "GET /storage": 403, "GET /users": 403, "PATCH /users/u": 403,
		"POST /billing/topup": 403, "POST /billing/plan": 403, "GET /cloud": 403, "GET /cloud/sandboxes": 403, "GET /cloud/kept": 403, "GET /turn-hold": 403, "POST /turn-hold": 403,
	} {
		method, path, _ := strings.Cut(route, " ")
		var body any
		if method != http.MethodGet {
			body = map[string]any{}
		}
		rec := f.do(f.creatorTok, f.teamWS.ID, method, "/api/admin"+path, body)
		if rec.Code != want || (want == 403 && !strings.Contains(rec.Body.String(), "operator_only")) {
			t.Errorf("%s: %d %s, want %d", route, rec.Code, rec.Body, want)
		}
	}
}
