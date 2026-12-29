package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/automations"
	"github.com/SnowingFox/ton618/server/internal/billing"
	"github.com/SnowingFox/ton618/server/internal/config"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/kv"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/sandbox"
)

// Some decisions are for a person in the web or the desktop app: every other kind of sign-in is refused (TON-555).
func TestWhatOnlyAPersonDecides(t *testing.T) {
	f := newSharingFixture(t)
	cloud := cloudOn(t, f)
	f.srv.ledger = billing.NewLedger(f.store, billing.Options{})
	f.srv.SetAutomations(automations.NewService(f.store, f.srv.AutomationHooks(), automations.Options{Logf: func(string, ...any) {}}))
	ws := f.teamWS.ID
	session := func(kind string) string {
		tok, _, _, err := f.authn.CreateSessionWithKind(f.ctx, ws, f.creator.ID, "test", kind)
		if err != nil {
			t.Fatal(err)
		}
		return tok
	}
	key, err := f.authn.CreateAPIKey(f.ctx, auth.Principal{Kind: auth.PrincipalUser, WorkspaceID: ws, UserID: f.creator.ID, Role: "owner", Scopes: []auth.Scope{auth.ScopeAll}},
		auth.CreateAPIKeyInput{Name: "all", Scopes: []auth.Scope{auth.ScopeRead, auth.ScopeThreads, auth.ScopeAdmin}})
	if err != nil {
		t.Fatal(err)
	}
	turnOf := func(th protocol.Thread) string {
		tok, err := f.authn.IssueTurnTokenForUser(f.ctx, ws, f.creator.ID, th.ID, "tu-"+randomHex(4), "", "", time.Hour)
		if err != nil {
			t.Fatal(err)
		}
		return tok
	}
	web, desktop, cli := session("web"), session("desktop"), session("cli")
	callers := []struct {
		name   string
		token  func(captain protocol.Thread) string
		names  bool // the request names the thread
		person bool
	}{
		{"web", func(protocol.Thread) string { return web }, false, true},
		{"desktop app", func(protocol.Thread) string { return desktop }, false, true},
		{"CLI, names its thread", func(protocol.Thread) string { return cli }, true, false},
		{"CLI, says nothing", func(protocol.Thread) string { return cli }, false, false},
		{"API key", func(protocol.Thread) string { return key.Secret }, false, false},
		{"a turn's token", turnOf, false, false},
	}
	outcome := func(captain protocol.Thread) string {
		base, target := 30.0, 10.0
		var o protocol.Outcome
		rec := f.do(turnOf(captain), ws, "POST", "/api/outcomes", protocol.CreateOutcomeRequest{Metric: "Latency", Unit: "ms", Baseline: &base, Target: &target, BudgetOneTimeUSD: 40})
		if err := json.Unmarshal(rec.Body.Bytes(), &o); err != nil || rec.Code >= 300 {
			t.Fatalf("outcome: %d %s", rec.Code, rec.Body)
		}
		return o.ID
	}
	approved := func(c protocol.Thread) string {
		id := outcome(c)
		if rec := f.do(web, ws, "POST", "/api/outcomes/"+id+"/approve", protocol.ApproveOutcomeRequest{}); rec.Code != http.StatusOK {
			t.Fatalf("approve: %d %s", rec.Code, rec.Body)
		}
		return id
	}
	var boxed protocol.Thread
	actions := []struct {
		name string
		do   func(captain protocol.Thread) (method, path string, body any)
	}{
		{"delete a captain", func(c protocol.Thread) (string, string, any) { return "DELETE", "/api/bots/" + c.ID, nil }},
		{"delete a captain as a thread", func(c protocol.Thread) (string, string, any) { return "DELETE", "/api/threads/" + c.ID, nil }},
		{"make a captain a plain thread", func(c protocol.Thread) (string, string, any) {
			return "PATCH", "/api/bots/" + c.ID, map[string]any{"isCaptain": false}
		}},
		{"make a captain a plain thread, as a thread", func(c protocol.Thread) (string, string, any) {
			return "PATCH", "/api/threads/" + c.ID, map[string]any{"isCaptain": false}
		}},
		{"delete a thread with a sandbox", func(c protocol.Thread) (string, string, any) {
			if _, err := f.store.GetThread(f.ctx, boxed.ID); err != nil { // a refused deletion leaves it for the next caller
				boxed = f.thread("workspace", false)
				_, err := cloud.Ensure(f.ctx, sandbox.StartRequest{WorkspaceID: ws, ThreadID: boxed.ID, OwnerUserID: f.creator.ID, Kind: protocol.CloudSandboxKindThread})
				if _, rerr := f.store.GetLiveThreadSandbox(f.ctx, boxed.ID); rerr != nil {
					t.Fatalf("no sandbox: %v, %v", err, rerr)
				}
			}
			// Crew: a thread that a person opened is read-only for the captain anyway (TON-620).
			if _, err := f.store.SetThreadCaptain(f.ctx, boxed.ID, c.ID); err != nil {
				t.Fatal(err)
			}
			return "DELETE", "/api/threads/" + boxed.ID, nil
		}},
		{"delete a project", func(protocol.Thread) (string, string, any) {
			p, err := f.store.CreateProject(f.ctx, protocol.Project{WorkspaceID: ws, TargetID: "tgt-" + ws, Name: "Repo " + randomHex(3), Cwd: "/srv/" + randomHex(3), CreatedByUserID: f.creator.ID})
			if err != nil {
				t.Fatal(err)
			}
			return "DELETE", "/api/projects/" + p.ID, nil
		}},
		{"approve a budget", func(c protocol.Thread) (string, string, any) {
			return "POST", "/api/outcomes/" + outcome(c) + "/approve", protocol.ApproveOutcomeRequest{}
		}},
		{"raise a budget", func(c protocol.Thread) (string, string, any) {
			id := approved(c)
			if rec := f.do(turnOf(c), ws, "POST", "/api/outcomes/"+id+"/budget/request", protocol.RequestOutcomeBudgetRequest{OneTimeUSD: 100, Reason: "more"}); rec.Code >= 300 {
				t.Fatalf("ask: %d %s", rec.Code, rec.Body)
			}
			return "POST", "/api/outcomes/" + id + "/budget/decide", protocol.DecideOutcomeBudgetRequest{Approve: true}
		}},
		{"resume an outcome", func(c protocol.Thread) (string, string, any) {
			id := approved(c)
			if rec := f.do(web, ws, "POST", "/api/outcomes/"+id+"/pause", nil); rec.Code != http.StatusOK {
				t.Fatalf("pause: %d %s", rec.Code, rec.Body)
			}
			return "POST", "/api/outcomes/" + id + "/resume", nil
		}},
		{"unlink work from an outcome", func(c protocol.Thread) (string, string, any) {
			id, th := approved(c), f.thread("workspace", false)
			if rec := f.do(web, ws, "POST", "/api/outcomes/"+id+"/links", protocol.LinkOutcomeRequest{Thread: th.ID}); rec.Code != http.StatusOK {
				t.Fatalf("link: %d %s", rec.Code, rec.Body)
			}
			return "POST", "/api/outcomes/" + id + "/links", protocol.LinkOutcomeRequest{Thread: th.ID, Unlink: true}
		}},
		{"delete an outcome", func(c protocol.Thread) (string, string, any) { return "DELETE", "/api/outcomes/" + outcome(c), nil }},
		{"change what happens without credits", func(protocol.Thread) (string, string, any) {
			return "PATCH", "/api/billing/policy", map[string]any{"creditsFallback": "auto_credits"}
		}},
		{"change it as a setting of the workspace", func(protocol.Thread) (string, string, any) {
			return "PATCH", "/api/workspaces/" + ws, map[string]any{"creditsFallback": "auto_credits"}
		}},
		{"approve an automation", func(c protocol.Thread) (string, string, any) {
			var a protocol.Automation
			rec := f.do(turnOf(c), "", "POST", "/api/automations", automationInput(c.ID))
			if err := json.Unmarshal(rec.Body.Bytes(), &a); err != nil || rec.Code >= 300 || a.Enabled {
				t.Fatalf("draft: %d %s", rec.Code, rec.Body)
			}
			return "POST", "/api/automations/" + a.ID + "/approve", nil
		}},
		{"raise the crew limit", func(c protocol.Thread) (string, string, any) {
			if rec := f.do(web, ws, "PATCH", "/api/bots/"+c.ID, map[string]any{"botConfig": protocol.BotConfig{MaxConcurrentCrew: 2}}); rec.Code != http.StatusOK {
				t.Fatalf("limit: %d %s", rec.Code, rec.Body)
			}
			return "PATCH", "/api/bots/" + c.ID, map[string]any{"botConfig": protocol.BotConfig{MaxConcurrentCrew: 30}}
		}},
	}
	for _, a := range actions {
		for _, who := range callers {
			captain := f.thread("workspace", true)
			method, path, body := a.do(captain)
			headers := map[string]string{}
			if who.names {
				headers[ActingThreadHeader] = captain.ID
			}
			rec := f.doWith(who.token(captain), ws, method, path, body, headers)
			if got := rec.Code < 300; got != who.person || !got && rec.Code != http.StatusForbidden || !got && who.token(captain) == cli && codeOf(rec) != errCodePeopleOnly {
				t.Errorf("%s by %s: %d %.120s, want allowed %v", a.name, who.name, rec.Code, rec.Body, who.person)
			}
			// One line that says where it is done, with the address of the page.
			if who.token(captain) == cli && !strings.Contains(rec.Body.String(), " in the app: http://example.com/") {
				t.Errorf("%s by %s doesn't say where: %s", a.name, who.name, rec.Body)
			}
		}
	}
}

// On a server without sign-in the browser, the desktop app, the command line and agents share one secret. The kind of client
// counts there, and what can't be told apart is no person.
func TestWhatOnlyAPersonDecidesOnALocalServer(t *testing.T) {
	store := openAPITestDB(t)
	secret, _, err := auth.LoadOrCreateLocalSecret(filepath.Join(t.TempDir(), "local-secret"))
	if err != nil {
		t.Fatal(err)
	}
	svc := auth.NewService(store, kv.NewMemory(), config.Config{AuthMode: "local"}, auth.Options{LocalSecret: secret})
	router := NewServer(Dependencies{Config: config.Config{AuthMode: "local"}, DB: store, Auth: svc}).Router()
	for _, c := range []struct {
		name    string
		headers map[string]string
		person  bool
	}{
		{"browser", map[string]string{"Origin": "http://127.0.0.1:8618", "Sec-Fetch-Site": "same-origin", "Sec-Fetch-Mode": "cors"}, true},
		{"desktop app", map[string]string{"Sec-Fetch-Site": "cross-site", "Sec-Fetch-Mode": "cors"}, true},
		{"CLI on Node", map[string]string{"Sec-Fetch-Mode": "cors", "User-Agent": "node"}, false},
		{"CLI on Bun", map[string]string{"User-Agent": "Bun/1.5.0"}, false},
		{"an agent that names its thread", map[string]string{"Origin": "http://127.0.0.1:8618", ActingThreadHeader: "me"}, false},
	} {
		captain, err := store.CreateThread(t.Context(), protocol.Thread{WorkspaceID: db.DefaultWorkspaceID, TargetID: db.DefaultLocalTargetID, Title: "Cap", IsCaptain: true})
		if err != nil {
			t.Fatal(err)
		}
		req := httptest.NewRequest(http.MethodDelete, "/api/bots/"+captain.ID, nil)
		req.RemoteAddr, req.Host = "127.0.0.1:50000", "127.0.0.1:8618"
		req.Header.Set("Authorization", "Bearer "+secret) // the same one for all of them
		for k, v := range c.headers {
			if v == "me" {
				v = captain.ID
			}
			req.Header.Set(k, v)
		}
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		where := "only a person can delete a captain. Delete it in the app: http://127.0.0.1:8618/captains/" + captain.ID
		if got := rec.Code < 300; got != c.person || !got && (codeOf(rec) != errCodePeopleOnly || !strings.Contains(rec.Body.String(), `"`+where+`"`)) {
			t.Errorf("%s: %d %.160s, want allowed %v", c.name, rec.Code, rec.Body, c.person)
		}
	}
}

// What stays as it is: a thread without a sandbox, a smaller limit and a refused budget need no person in the app.
func TestWhatTheCommandLineStillDoes(t *testing.T) {
	f := newSharingFixture(t)
	ws := f.teamWS.ID
	cli, _, _, err := f.authn.CreateSessionWithKind(f.ctx, ws, f.creator.ID, "test", "cli")
	if err != nil {
		t.Fatal(err)
	}
	captain, crew := f.thread("workspace", true), f.thread("workspace", false)
	if _, err := f.store.SetThreadCaptain(f.ctx, crew.ID, captain.ID); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		name, method, path string
		body               any
	}{
		{"delete crew without a sandbox", "DELETE", "/api/threads/" + crew.ID, nil},
		{"lower the crew limit", "PATCH", "/api/bots/" + captain.ID, map[string]any{"botConfig": protocol.BotConfig{MaxConcurrentCrew: 3}}},
		{"keep the crew limit", "PATCH", "/api/bots/" + captain.ID, map[string]any{"botConfig": protocol.BotConfig{MaxConcurrentCrew: 3, BranchPrefix: "x"}}},
		{"rename a captain", "PATCH", "/api/bots/" + captain.ID, map[string]any{"title": "New"}},
	} {
		if rec := f.doWith(cli, ws, c.method, c.path, c.body, map[string]string{ActingThreadHeader: captain.ID}); rec.Code >= 300 {
			t.Errorf("%s: %d %s", c.name, rec.Code, rec.Body)
		}
	}
}

// The budget gate, the crew limit and the release of crew know an agent by the thread it names, on every kind of server.
func TestAnAgentWithAPersonsSignInKeepsToTheLimits(t *testing.T) {
	f := newSharingFixture(t)
	ws := f.teamWS.ID
	cli, _, _, err := f.authn.CreateSessionWithKind(f.ctx, ws, f.creator.ID, "test", "cli")
	if err != nil {
		t.Fatal(err)
	}
	captain := f.thread("workspace", true)
	captain.BotConfig = &protocol.BotConfig{MaxConcurrentCrew: 1}
	if captain, err = f.store.UpdateThread(f.ctx, captain); err != nil {
		t.Fatal(err)
	}
	crew := func(status protocol.ThreadStatus) protocol.Thread {
		th, err := f.store.CreateThread(f.ctx, protocol.Thread{WorkspaceID: ws, TargetID: captain.TargetID, CreatedByUserID: f.creator.ID, Visibility: "workspace",
			Title: "crew", Harness: captain.Harness, Status: status, CaptainID: captain.ID})
		if err != nil {
			t.Fatal(err)
		}
		return th
	}
	named, person := map[string]string{ActingThreadHeader: captain.ID}, map[string]string{}
	send := func(tok string, th protocol.Thread, headers map[string]string) (int, string) {
		rec := f.doWith(tok, ws, "POST", "/api/threads/"+th.ID+"/turns", map[string]any{"message": "go"}, headers)
		return rec.Code, codeOf(rec)
	}

	// The budget gate: the outcome of this crew thread has no approved budget.
	base, target := 30.0, 10.0
	var o protocol.Outcome
	rec := f.doWith(cli, ws, "POST", "/api/outcomes", protocol.CreateOutcomeRequest{CaptainID: captain.ID, Metric: "Latency", Unit: "ms", Baseline: &base, Target: &target, BudgetOneTimeUSD: 40}, named)
	if err := json.Unmarshal(rec.Body.Bytes(), &o); err != nil || rec.Code >= 300 {
		t.Fatalf("outcome: %d %s", rec.Code, rec.Body)
	}
	worker := crew(protocol.ThreadStatusIdle)
	if err := f.store.LinkOutcome(f.ctx, o.ID, worker.ID, "", "started", false); err != nil {
		t.Fatal(err)
	}
	if status, code := send(cli, worker, named); status != http.StatusConflict || code != errCodeOutcomeBudgetNeeded {
		t.Errorf("the agent sends before the budget: %d %s", status, code)
	}
	if status, code := send(f.creatorTok, worker, person); code == errCodeOutcomeBudgetNeeded {
		t.Errorf("the person sends before the budget: %d %s", status, code)
	}

	// The crew limit: one is running already.
	crew(protocol.ThreadStatusRunning)
	create := func(tok string, headers map[string]string) (int, string) {
		rec := f.doWith(tok, ws, "POST", "/api/threads", map[string]any{"title": "one more", "captainId": captain.ID, "targetId": captain.TargetID}, headers)
		return rec.Code, codeOf(rec)
	}
	if status, code := create(cli, named); status != http.StatusTooManyRequests || code != crewLimitCode {
		t.Errorf("the agent over the limit: %d %s", status, code)
	}
	if status, code := send(cli, crew(protocol.ThreadStatusIdle), named); status != http.StatusTooManyRequests || code != crewLimitCode {
		t.Errorf("the agent wakes one over the limit: %d %s", status, code)
	}
	if status, code := create(f.creatorTok, person); status != http.StatusCreated {
		t.Errorf("the person over the limit: %d %s", status, code)
	}

	// Crew that an agent releases stays with its captain, archived. A person takes it out.
	for _, c := range []struct {
		tok      string
		headers  map[string]string
		archived bool
	}{{cli, named, true}, {f.creatorTok, person, false}} {
		done := crew(protocol.ThreadStatusIdle)
		if rec := f.doWith(c.tok, ws, "DELETE", "/api/bots/"+captain.ID+"/crew/"+done.ID, nil, c.headers); rec.Code != http.StatusNoContent {
			t.Fatalf("release: %d %s", rec.Code, rec.Body)
		}
		if got, err := f.store.GetThread(f.ctx, done.ID); err != nil || got.Archived != c.archived || (got.CaptainID == captain.ID) != c.archived {
			t.Errorf("released with headers %v: archived %v, captain %q, %v", c.headers, got.Archived, got.CaptainID, err)
		}
	}
}

// The side threads and the chat threads of a thread go with it, at every level, and so do their sandboxes.
func TestWhatGoesWithAThreadNeedsAPersonToo(t *testing.T) {
	f := newSharingFixture(t)
	svc := cloudOn(t, f)
	ws := f.teamWS.ID
	cli, _, _, err := f.authn.CreateSessionWithKind(f.ctx, ws, f.creator.ID, "test", "cli")
	if err != nil {
		t.Fatal(err)
	}
	below := func(th protocol.Thread, as func(*protocol.Thread)) protocol.Thread {
		sub := protocol.Thread{WorkspaceID: ws, TargetID: th.TargetID, CreatedByUserID: f.creator.ID, Visibility: "workspace", Title: "below", Harness: th.Harness, Status: th.Status}
		as(&sub)
		sub, err := f.store.CreateThread(f.ctx, sub)
		if err != nil {
			t.Fatal(err)
		}
		return sub
	}
	side := func(th protocol.Thread) protocol.Thread {
		return below(th, func(s *protocol.Thread) { s.ParentThreadID = th.ID })
	}
	chat := func(th protocol.Thread) protocol.Thread {
		return below(th, func(s *protocol.Thread) { s.IntegrationBotID = th.ID })
	}
	box := func(th protocol.Thread) {
		_, err := svc.Ensure(f.ctx, sandbox.StartRequest{WorkspaceID: ws, ThreadID: th.ID, OwnerUserID: f.creator.ID, Kind: protocol.CloudSandboxKindThread})
		if disks, derr := f.store.CloudDisksOfThread(f.ctx, th.ID); derr != nil || len(disks) != 1 {
			t.Fatalf("sandbox: %v, %v, %v", disks, derr, err)
		}
	}
	for _, c := range []struct {
		name  string
		make  func(th protocol.Thread)
		asked bool
	}{
		{"nothing below it", func(protocol.Thread) {}, false},
		{"a side thread and a chat thread without anything", func(th protocol.Thread) { side(chat(th)) }, false},
		{"the sandbox of a side thread", func(th protocol.Thread) { box(side(th)) }, true},
		{"the sandbox of a chat thread", func(th protocol.Thread) { box(chat(th)) }, true},
		{"the sandbox two levels below", func(th protocol.Thread) { box(side(chat(th))) }, true},
	} {
		th := f.thread("workspace", false)
		c.make(th)
		rec := f.do(cli, ws, "DELETE", "/api/threads/"+th.ID, nil)
		if asked := codeOf(rec) == errCodePeopleOnly; asked != c.asked || (rec.Code < 300) == asked {
			t.Errorf("%s: %d %s, want a person: %v", c.name, rec.Code, rec.Body, c.asked)
		}
	}
}

// The command line ends a sandbox when its work is saved first. Deleting what can't be saved is for a person in the app.
func TestWhoEndsASandboxWithWorkThatIsNotSaved(t *testing.T) {
	k := newKeptWork(t)
	cli, _, _, err := k.authn.CreateSessionWithKind(k.ctx, k.teamWS.ID, k.creator.ID, "test", "cli")
	if err != nil {
		t.Fatal(err)
	}
	end := func(tok, id string, seen protocol.CloudEndSeen) (int, string, string) {
		rec := k.do(tok, k.teamWS.ID, http.MethodPost, "/api/cloud/sandboxes/"+id+"/kill", seen)
		return rec.Code, codeOf(rec), rec.Body.String()
	}
	used := protocol.CloudEndSeen{CloudDiskUse: protocol.CloudDiskUse{Use: 1}}

	unused := k.sandboxFor(k.thread("workspace", false), false)
	if status, _, body := end(cli, unused.ID, protocol.CloudEndSeen{}); status != http.StatusOK {
		t.Errorf("nothing ran in it: %d %s", status, body)
	}
	k.svc.SetWorkSaver(provenSaver{})
	saved := k.sandboxFor(k.thread("workspace", false), true)
	if status, _, body := end(cli, saved.ID, used); status != http.StatusOK {
		t.Errorf("its work is saved first: %d %s", status, body)
	}
	k.wait(saved.ID, protocol.CloudSandboxKilled)

	k.svc.SetWorkSaver(failingSaver{})
	r := k.sandboxFor(k.thread("workspace", false), true)
	if status, code, body := end(cli, r.ID, used); status != http.StatusConflict || code == errCodePeopleOnly {
		t.Errorf("the save fails: %d %s", status, body)
	}
	k.wait(r.ID, protocol.CloudSandboxPaused)
	seen := protocol.CloudEndSeen{CloudDiskUse: protocol.CloudDiskUse{Use: 1, Failure: k.row(r.ID).SaveFailure}, NoSave: true}
	stale := seen
	stale.Use++
	if status, code, body := end(cli, r.ID, stale); status != http.StatusConflict || code != "sandbox_has_work" {
		t.Errorf("it has changed since: %d %s", status, body)
	}
	where := "End it in the app: http://example.com/settings/usage?sandbox=" + r.ID + "#sandboxes"
	if status, code, body := end(cli, r.ID, seen); status != http.StatusForbidden || code != errCodePeopleOnly || !strings.Contains(body, where) {
		t.Errorf("without saving it: %d %s", status, body)
	}
	if got := k.row(r.ID).State; got != protocol.CloudSandboxPaused {
		t.Fatalf("the sandbox is %s", got)
	}
	if status, _, body := end(k.creatorTok, r.ID, seen); status != http.StatusOK {
		t.Errorf("a person in the app: %d %s", status, body)
	}
	k.wait(r.ID, protocol.CloudSandboxKilled)
}

// An operator ends what no thread uses any more in the app, unless nothing ever ran in it.
func TestAnOperatorEndsLeftoversInTheApp(t *testing.T) {
	k := newKeptWork(t)
	k.srv.cfg.OfficialGateway.OwnerUserID = k.creator.ID
	cli, _, _, err := k.authn.CreateSessionWithKind(k.ctx, k.teamWS.ID, k.creator.ID, "test", "cli")
	if err != nil {
		t.Fatal(err)
	}
	r := k.sandboxFor(k.thread("workspace", false), true)
	if _, err := k.store.Pool().Exec(k.ctx, `UPDATE cloud_sandboxes SET spare = TRUE WHERE id = $1`, r.ID); err != nil {
		t.Fatal(err)
	}
	path, seen := "/api/admin/cloud/sandboxes/"+r.ID+"/end", protocol.CloudDiskUse{Use: 1}
	if rec := k.do(cli, k.teamWS.ID, http.MethodPost, path, seen); rec.Code != http.StatusForbidden || codeOf(rec) != errCodePeopleOnly {
		t.Errorf("by the command line: %d %s", rec.Code, rec.Body)
	}
	if rec := k.do(k.creatorTok, k.teamWS.ID, http.MethodPost, path, seen); rec.Code != http.StatusOK {
		t.Errorf("in the app: %d %s", rec.Code, rec.Body)
	}
}

// The plan of a running outcome changes at once in the app only. Everybody else's change is a proposal, and they can't accept it.
func TestWhoChangesTheRunningPlan(t *testing.T) {
	f := newSharingFixture(t)
	ws, captain := f.teamWS.ID, f.thread("workspace", true)
	cli, _, _, err := f.authn.CreateSessionWithKind(f.ctx, ws, f.creator.ID, "test", "cli")
	if err != nil {
		t.Fatal(err)
	}
	ask := func(tok, method, path string, names bool, body any) *httptest.ResponseRecorder {
		h := map[string]string{}
		if names {
			h[ActingThreadHeader] = captain.ID
		}
		return f.doWith(tok, ws, method, path, body, h)
	}
	base, target := 30.0, 10.0
	var o protocol.Outcome
	rec := ask(f.creatorTok, "POST", "/api/outcomes", false, protocol.CreateOutcomeRequest{CaptainID: captain.ID, Metric: "Latency", Unit: "ms", Baseline: &base, Target: &target, BudgetOneTimeUSD: 40})
	if err := json.Unmarshal(rec.Body.Bytes(), &o); err != nil || rec.Code >= 300 {
		t.Fatalf("outcome: %d %s", rec.Code, rec.Body)
	}
	plan := func(tok, title string, names bool) string { // what the plan is after the change
		if rec := ask(tok, "PUT", "/api/outcomes/"+o.ID+"/tasks", names, protocol.SetOutcomeTasksRequest{Tasks: []protocol.OutcomeTask{{Title: title}}}); rec.Code != http.StatusOK {
			t.Fatalf("%s: %d %s", title, rec.Code, rec.Body)
		}
		st, err := f.store.GetOutcome(f.ctx, ws, o.ID)
		if err != nil {
			t.Fatal(err)
		}
		fl, err := f.store.GetFlow(f.ctx, ws, st.FlowID)
		if err != nil || len(fl.Steps) != 1 {
			t.Fatalf("plan: %+v, %v", fl.Steps, err)
		}
		return fl.Steps[0].Title
	}
	if got := plan(cli, "Before", true); got != "Before" {
		t.Errorf("before the approval the captain writes its plan itself: %q", got)
	}
	if rec := ask(f.creatorTok, "POST", "/api/outcomes/"+o.ID+"/approve", false, protocol.ApproveOutcomeRequest{}); rec.Code != http.StatusOK {
		t.Fatalf("approve: %d %s", rec.Code, rec.Body)
	}
	for _, names := range []bool{true, false} {
		if got := plan(cli, "By the command line", names); got != "Before" {
			t.Errorf("names its thread %v: the plan is %q", names, got)
		}
	}
	st, err := f.store.GetOutcome(f.ctx, ws, o.ID)
	if err != nil {
		t.Fatal(err)
	}
	fl, err := f.store.GetFlow(f.ctx, ws, st.FlowID)
	if err != nil || len(fl.Proposals) == 0 {
		t.Fatalf("no proposal: %+v, %v", fl, err)
	}
	for _, names := range []bool{true, false} {
		if rec := ask(cli, "POST", "/api/flows/"+fl.ID+"/proposals/"+fl.Proposals[0].ID+"/accept", names, nil); rec.Code != http.StatusForbidden {
			t.Errorf("accepts its own proposal, names its thread %v: %d %s", names, rec.Code, rec.Body)
		}
		if rec := ask(cli, "DELETE", "/api/flows/"+fl.ID, names, nil); rec.Code != http.StatusForbidden {
			t.Errorf("deletes the plan, names its thread %v: %d %s", names, rec.Code, rec.Body)
		}
	}
	if got := plan(f.creatorTok, "In the app", false); got != "In the app" {
		t.Errorf("a person in the app: the plan is %q", got)
	}
}
