package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// A project only one person sees (TON-369). Bob, a member, adds a folder his account can't reach.
// Ada owns the workspace, Eve is an admin and Dan a member: none of them may learn about it.

const onlyBobsRepo = "https://github.com/acme/hidden.git"

// onlyBobs is Bob's project with something of every kind in it.
type onlyBobs struct {
	*gitFolders
	project  protocol.Project
	thread   protocol.Thread
	captain  protocol.Thread
	issue    protocol.Issue
	automate protocol.Automation
	mcp      protocol.MCPServer
}

func newOnlyBobs(t *testing.T) *onlyBobs { return newOnlyBobsFrom(t, onlyBobsRepo) }

// newOnlyBobsFrom makes it from a folder with this origin: one that Bob's account reaches may run in the
// cloud and is personal only because he said so (TON-408).
func newOnlyBobsFrom(t *testing.T, origin string) *onlyBobs {
	t.Helper()
	f := &onlyBobs{gitFolders: newGitFolders(t)}
	recordAutomations(t, f.srv, f.store)
	f.project = f.read(f.as(f.bob, "POST", "/api/projects/scoped", map[string]any{"name": "zebra-secret", "targetId": f.mac(f.bob), "cwd": f.folder("zebra-secret", origin), "scope": "personal"}), http.StatusCreated)
	if reachable := origin != onlyBobsRepo; f.project.OnlyUserID != f.bob || (f.project.RepoURL != "") != reachable || f.project.GitCheck == nil || f.project.GitCheck.OK != reachable {
		t.Fatalf("created %+v, check %+v", f.project, f.project.GitCheck)
	}
	post := func(path string, body map[string]any, out any) {
		t.Helper()
		rec := f.as(f.bob, "POST", path, body)
		if rec.Code != http.StatusCreated && rec.Code != http.StatusOK {
			t.Fatalf("POST %s: %d %s", path, rec.Code, rec.Body)
		}
		if err := json.Unmarshal(rec.Body.Bytes(), out); err != nil {
			t.Fatal(err)
		}
	}
	id := f.project.ID
	post("/api/threads", map[string]any{"projectId": id, "title": "zebra-thread"}, &f.thread)
	post("/api/captains", map[string]any{"projectId": id, "title": "zebra-captain"}, &f.captain)
	post("/api/issues", map[string]any{"projectId": id, "title": "zebra-issue"}, &f.issue)
	post("/api/automations", map[string]any{"name": "zebra-automation", "instructions": "zebra", "targetKind": "project", "projectId": id,
		"triggers": []map[string]any{{"kind": "schedule", "cron": "0 9 * * *", "timezone": "UTC"}}}, &f.automate)
	post("/api/mcp-servers", map[string]any{"projectId": id, "name": "zebra-mcp", "transport": "stdio", "command": "true"}, &f.mcp)
	return f
}

// The project's threads are private, whoever writes them, and nobody can be let in.
func TestOnlyUserProjectThreadsStayPrivate(t *testing.T) {
	f := newOnlyBobs(t)
	private := func(id string) {
		t.Helper()
		th, err := f.store.GetThread(f.ctx, id)
		if err != nil || th.Visibility != "private" || len(th.EditorUserIDs) != 0 {
			t.Errorf("%s: %q, editors %v, %v", th.Title, th.Visibility, th.EditorUserIDs, err)
		}
	}
	private(f.thread.ID)
	private(f.captain.ID)
	for _, body := range []map[string]any{{"visibility": "workspace"}, {"editorUserIds": []string{f.dan}}} {
		if rec := f.as(f.bob, "PATCH", "/api/threads/"+f.thread.ID, body); rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "Share the project first") {
			t.Errorf("shared with %v: %d %s", body, rec.Code, rec.Body)
		}
	}
	// Whoever writes the row, also an older server.
	mustExecAPI(t, f.store, `UPDATE threads SET visibility = 'workspace', editor_user_ids = ARRAY[$2] WHERE id = $1`, f.thread.ID, f.dan)
	private(f.thread.ID)

	// A captain others can read would tell them: it doesn't get the project, its threads or its issues.
	var open protocol.Thread
	rec := f.as(f.bob, "POST", "/api/captains", map[string]any{"title": "team-captain", "targetId": f.mac(f.bob)})
	if err := json.Unmarshal(rec.Body.Bytes(), &open); err != nil || rec.Code != http.StatusCreated {
		t.Fatalf("captain: %d %s", rec.Code, rec.Body)
	}
	for _, c := range []struct {
		method, path string
		body         map[string]any
	}{
		{"PATCH", "/api/captains/" + open.ID, map[string]any{"projectId": f.project.ID}},
		{"POST", "/api/captains/" + open.ID + "/crew", map[string]any{"threadId": f.thread.ID}},
		{"PATCH", "/api/threads/" + f.thread.ID, map[string]any{"captainId": open.ID}},
		{"POST", "/api/threads", map[string]any{"projectId": f.project.ID, "captainId": open.ID, "title": "crew"}},
		{"PATCH", "/api/issues/" + f.issue.ID, map[string]any{"captainId": open.ID}},
		{"PATCH", "/api/issues/" + f.issue.ID, map[string]any{"assignedThreadId": open.ID}},
		{"POST", "/api/issues", map[string]any{"projectId": f.project.ID, "captainId": open.ID, "title": "more"}},
	} {
		if rec := f.as(f.bob, c.method, c.path, c.body); rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "Others can read team-captain, so nothing from your personal project can go there") {
			t.Errorf("%s %s: %d %s", c.method, c.path, rec.Code, rec.Body)
		}
	}
}

// Every GET route, asked by the workspace owner, an admin and a member: none names the project or
// anything in it, by id it is 404, and Bob still gets his answers.
func TestNobodyElseSeesAnOnlyUserProject(t *testing.T) { nobodyElseSees(t, onlyBobsRepo) }

func TestNobodyElseSeesAProjectChosenAsPersonal(t *testing.T) { nobodyElseSees(t, gitHubPrivate) }

func nobodyElseSees(t *testing.T, origin string) {
	f := newOnlyBobsFrom(t, origin)
	env, err := f.srv.envs.GetForProject(f.ctx, f.project.ID)
	if err != nil {
		t.Fatal(err)
	}
	mine := []string{f.project.ID, f.thread.ID, f.captain.ID, f.issue.ID, f.automate.ID, f.mcp.ID, env.ID, "zebra", "acme/hidden", f.issue.Code}
	ids := map[string]string{"projects": f.project.ID, "threads": f.thread.ID, "captains": f.captain.ID, "bots": f.captain.ID, "workstreams": f.captain.ID,
		"issues": f.issue.ID, "automations": f.automate.ID, "environments": env.ID}
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	var source []byte
	for _, file := range files {
		if raw, err := os.ReadFile(file); err == nil && !strings.HasSuffix(file, "_test.go") {
			source = append(source, raw...)
		}
	}
	param, routes := regexp.MustCompile(`\{[^}]+\}`), []string{}
	for _, m := range regexp.MustCompile(`\w+\.Get\("(/[^"]*)"`).FindAllStringSubmatch(string(source), -1) {
		kind := strings.Split(m[1], "/")[1]
		path := m[1]
		if id := ids[kind]; id != "" {
			path = strings.Replace(path, "{id}", id, 1)
		}
		routes = append(routes, param.ReplaceAllString(path, "none"))
	}
	routes = append(routes, "/environments/"+env.ID+"/versions", "/environments/"+env.ID+"/prebuilds", "/projects/"+f.project.ID+"/environment",
		"/projects?archived=true", "/threads?projectId="+f.project.ID, "/threads?archived=true", "/issues?projectId="+f.project.ID, "/issues?q=zebra",
		"/automations?projectId="+f.project.ID, "/mcp-servers?projectId="+f.project.ID, "/cloud/sandboxes?projectId="+f.project.ID, "/issues/"+f.issue.Code)
	if len(routes) < 150 {
		t.Fatalf("found only %d routes", len(routes))
	}
	sessions := map[string]string{"owner": f.session(f.ada), "admin": f.session(f.eve), "member": f.session(f.dan)}
	bob := f.session(f.bob)
	seen := 0
	for _, route := range routes {
		if strings.Contains(route, "/events/stream") || strings.HasSuffix(route, "/stream") {
			continue
		}
		if route == "/projects/members" {
			continue // the one list that names it, to admins: TestAdminsKnowThatMembersHavePersonalProjects
		}
		byID := false
		for _, id := range ids {
			byID = byID || strings.Contains(route, "/"+id)
		}
		for who, session := range sessions {
			rec := f.call("GET", "/api"+route, session, "")
			for _, secret := range mine {
				// An error may repeat what the caller typed.
				if rec.Code < 400 && strings.Contains(rec.Body.String(), secret) {
					t.Errorf("%s as the %s shows %q: %d %.300s", route, who, secret, rec.Code, rec.Body)
				}
			}
			if byID && rec.Code < 400 {
				t.Errorf("%s as the %s: %d, want 404", route, who, rec.Code)
			}
		}
		if rec := f.call("GET", "/api"+route, bob, ""); rec.Code == http.StatusOK && strings.Contains(rec.Body.String(), "zebra") {
			seen++
		}
	}
	if seen < 15 {
		t.Errorf("Bob finds his own project in only %d answers, so this test proves little", seen)
	}
}

// Nor can they change it, use it or find out that the id exists.
func TestNobodyElseChangesAnOnlyUserProject(t *testing.T) {
	f := newOnlyBobs(t)
	env, err := f.srv.envs.GetForProject(f.ctx, f.project.ID)
	if err != nil {
		t.Fatal(err)
	}
	id := f.project.ID
	for _, c := range []struct {
		method, path string
		body         map[string]any
	}{
		{"PATCH", "/api/projects/" + id, map[string]any{"name": "taken"}},
		{"PATCH", "/api/projects/" + id, map[string]any{"shared": true}},
		{"PATCH", "/api/projects/" + id, map[string]any{"repoUrl": gitHubPublic}},
		{"DELETE", "/api/projects/" + id, nil},
		{"POST", "/api/projects/" + id + "/folders", map[string]any{"targetId": f.target, "folders": []map[string]any{{"path": f.dir}}}},
		{"POST", "/api/projects/" + id + "/locations", map[string]any{"targetId": f.target}},
		{"PUT", "/api/projects/" + id + "/environment", map[string]any{"spec": map[string]any{}}},
		{"POST", "/api/environments/" + env.ID + "/rollback", map[string]any{"version": 1}},
		{"POST", "/api/environments/" + env.ID + "/prebuilds", map[string]any{}},
		{"POST", "/api/projects/" + id + "/cloud-snapshots/rebuild", nil},
		{"POST", "/api/threads", map[string]any{"projectId": id, "title": "in"}},
		{"POST", "/api/captains", map[string]any{"projectId": id, "title": "in"}},
		{"POST", "/api/issues", map[string]any{"projectId": id, "title": "in"}},
		{"POST", "/api/issues/import-github", map[string]any{"projectId": id}},
		{"PATCH", "/api/issues/" + f.issue.Code, map[string]any{"title": "in"}},
		{"DELETE", "/api/issues/" + f.issue.ID, nil},
		{"POST", "/api/automations", map[string]any{"name": "in", "instructions": "in", "targetKind": "project", "projectId": id,
			"triggers": []map[string]any{{"kind": "schedule", "cron": "0 9 * * *", "timezone": "UTC"}}}},
		{"PATCH", "/api/automations/" + f.automate.ID, map[string]any{"enabled": false}},
		{"DELETE", "/api/automations/" + f.automate.ID, nil},
		{"DELETE", "/api/mcp-servers/" + f.mcp.ID, nil},
		{"POST", "/api/mcp-servers", map[string]any{"projectId": id, "name": "in", "transport": "stdio", "command": "true"}},
		{"DELETE", "/api/threads/" + f.thread.ID, nil},
	} {
		for who, person := range map[string]string{"owner": f.ada, "admin": f.eve, "member": f.dan} {
			if rec := f.as(person, c.method, c.path, c.body); rec.Code != http.StatusNotFound {
				t.Errorf("%s %s as the %s: %d %s", c.method, c.path, who, rec.Code, rec.Body)
			}
		}
	}
	now, err := f.store.GetProject(f.ctx, id)
	if err != nil || now.Name != "zebra-secret" || now.OnlyUserID != f.bob || now.RepoURL != "" {
		t.Errorf("changed: %+v %v", now, err)
	}
}

// Reordering what one person sees leaves the places of projects they don't see alone.
func TestReorderAroundAnOnlyUserProject(t *testing.T) {
	f := newGitFolders(t)
	var ids []string
	for _, name := range []string{"one", "two"} {
		ids = append(ids, f.create(f.ada, name, gitHubPublic).ID)
	}
	hidden := f.create(f.bob, "hidden", onlyBobsRepo)
	ids = append(ids, f.create(f.ada, "three", gitHubPublic).ID)
	order := func(person string) string {
		var list []protocol.Project
		if err := json.Unmarshal(f.as(person, "GET", "/api/projects", nil).Body.Bytes(), &list); err != nil {
			t.Fatal(err)
		}
		var names []string
		for _, p := range list {
			names = append(names, p.Name)
		}
		return strings.Join(names, " ")
	}
	f.read(f.as(f.ada, "PATCH", "/api/projects/"+ids[0], map[string]any{"sortOrder": 3}), http.StatusOK)
	if ada, bob := order(f.ada), order(f.bob); ada != "two three one" || bob != "two hidden three one" {
		t.Errorf("ada sees %q, bob %q", ada, bob)
	}
	f.read(f.as(f.bob, "PATCH", "/api/projects/"+hidden.ID, map[string]any{"sortOrder": 1}), http.StatusOK)
	if ada, bob := order(f.ada), order(f.bob); ada != "two three one" || bob != "hidden two three one" {
		t.Errorf("ada sees %q, bob %q", ada, bob)
	}
}

// Before anything is added, the check says what adding would make and why.
func TestCheckProjectFolderSaysWhatItWouldMake(t *testing.T) {
	f := newGitFolders(t)
	check := func(person, name, origin string) protocol.ProjectFolderCheck {
		t.Helper()
		rec := f.as(person, "POST", "/api/projects/check-folder", map[string]any{"targetId": f.mac(person), "cwd": f.folder(name, origin)})
		var out protocol.ProjectFolderCheck
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil || rec.Code != http.StatusOK {
			t.Fatalf("%s: %d %s", name, rec.Code, rec.Body)
		}
		return out
	}
	for _, c := range []struct {
		name, person, origin string
		onlyYou              bool
		status, says, fix    string
	}{
		{"reachable", f.ada, gitHubPrivate, false, "ok", "", ""},
		{"public", f.dan, gitHubPublic, false, "ok", "", ""},
		{"no-access", f.bob, onlyBobsRepo, true, "no_access", "acme/hidden", ""},
		{"not-connected", f.dan, gitHubPrivate, true, "no_access", "Connect GitHub to use acme/api", "connect_github"},
		{"app-missing", f.eve, gitHubPrivate, true, "no_access", "You can't use acme/api: the ton618 GitHub App isn't installed on acme", "install_github_app"},
		{"no-remote", f.ada, "", true, "no_remote", "no Git remote", ""},
	} {
		got := check(c.person, c.name, c.origin)
		if got.OnlyYou != c.onlyYou || got.Check.Status != c.status || got.Refused != "" || got.Check.Fix != c.fix || !strings.Contains(got.Check.Message, c.says) {
			t.Errorf("%s: %+v", c.name, got)
		}
		if p := f.create(c.person, c.name, ""); c.origin == "" && p.OnlyUserID != c.person {
			t.Errorf("%s: only for %q", c.name, p.OnlyUserID)
		}
	}
	var before int
	count := func() (n int) {
		if err := f.store.Pool().QueryRow(f.ctx, `SELECT COUNT(*) FROM projects WHERE workspace_id = $1`, f.ws).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	mustExecAPI(t, f.store, `UPDATE workspaces SET allow_private_threads = FALSE WHERE id = $1`, f.ws)
	before = count()
	if got := check(f.bob, "refused", onlyBobsRepo); !got.OnlyYou || !strings.Contains(got.Refused, "acme/hidden") || !strings.Contains(got.Refused, "doesn't allow private threads") {
		t.Errorf("without private threads: %+v", got)
	}
	rec := f.as(f.bob, "POST", "/api/projects", map[string]any{"name": "refused", "targetId": f.mac(f.bob), "cwd": f.folder("refused", "")})
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "private_threads_disabled") || count() != before {
		t.Errorf("added without private threads: %d %s", rec.Code, rec.Body)
	}
	if got := check(f.ada, "fine", gitHubPrivate); got.OnlyYou || got.Refused != "" {
		t.Errorf("a reachable one: %+v", got)
	}
}

// Checking again saves the address and opens the cloud. It shares nothing: that is another choice,
// only the person's own, and there is no way back.
func TestOnlyUserProjectOpensAndIsShared(t *testing.T) {
	f := newOnlyBobs(t)
	path := "/api/projects/" + f.project.ID
	patch := func(person string, body map[string]any) *httptest.ResponseRecorder {
		return f.as(person, "PATCH", path, body)
	}

	var look protocol.ProjectGitAddress
	if err := json.Unmarshal(f.as(f.bob, "GET", path+"/git-address", nil).Body.Bytes(), &look); err != nil || !look.CanEdit || look.Check.OK || look.Detected != onlyBobsRepo {
		t.Fatalf("address: %+v %v", look, err)
	}
	if rec := patch(f.bob, map[string]any{"repoUrl": onlyBobsRepo}); rec.Code != http.StatusUnprocessableEntity {
		t.Errorf("still not reachable: %d %s", rec.Code, rec.Body)
	}
	if rec := patch(f.bob, map[string]any{"shared": true}); rec.Code != http.StatusConflict {
		t.Errorf("shared without an address: %d %s", rec.Code, rec.Body)
	}
	if rec := patch(f.bob, map[string]any{"instructions": "for everybody"}); rec.Code != http.StatusForbidden {
		t.Errorf("a member set instructions, which sharing would give to everybody: %d", rec.Code)
	}
	turnToken := f.liveTurn(f.project.ID, f.bob, f.bob, nil).token
	if rec := f.call("PATCH", path, turnToken, `{"shared":true}`); rec.Code != http.StatusForbidden {
		t.Errorf("an agent shared it: %d %s", rec.Code, rec.Body)
	}

	got := f.read(patch(f.bob, map[string]any{"repoUrl": gitHubPrivate}), http.StatusOK) // Bob reads acme/api
	if got.RepoURL != gitHubPrivate || got.OnlyUserID != f.bob {
		t.Fatalf("checked again: address %q, only for %q", got.RepoURL, got.OnlyUserID)
	}
	if rec := f.as(f.ada, "GET", path, nil); rec.Code != http.StatusNotFound {
		t.Errorf("the owner sees it before it is shared: %d", rec.Code)
	}
	got = f.read(patch(f.bob, map[string]any{"shared": true}), http.StatusOK)
	if got.OnlyUserID != "" {
		t.Fatalf("shared: still only for %q", got.OnlyUserID)
	}
	if rec := f.as(f.ada, "GET", path, nil); rec.Code != http.StatusOK {
		t.Errorf("the owner doesn't see it after sharing: %d", rec.Code)
	}
	if rec := f.as(f.ada, "GET", "/api/threads/"+f.thread.ID, nil); rec.Code != http.StatusNotFound {
		t.Errorf("sharing the project shared a conversation: %d", rec.Code)
	}
	if rec := patch(f.bob, map[string]any{"shared": false}); rec.Code != http.StatusBadRequest {
		t.Errorf("made private again: %d %s", rec.Code, rec.Body)
	}
	if rec := patch(f.bob, map[string]any{"repoUrl": gitHubPublic}); rec.Code != http.StatusForbidden {
		t.Errorf("a member changed the address of a shared project: %d", rec.Code)
	}
}

// Bob can remove what only he sees. What the workspace has stays everybody's.
func TestOnlyUserProjectIsRemovedByItsPerson(t *testing.T) {
	f := newOnlyBobs(t)
	shared := f.create(f.ada, "shared", gitHubPublic)
	if shared.OnlyUserID != "" {
		t.Fatalf("a reachable project is only for %q", shared.OnlyUserID)
	}
	if rec := f.as(f.bob, "DELETE", "/api/projects/"+shared.ID, nil); rec.Code != http.StatusForbidden {
		t.Errorf("a member removed a shared project: %d", rec.Code)
	}
	if rec := f.as(f.bob, "DELETE", "/api/projects/"+f.project.ID, nil); rec.Code != http.StatusNoContent {
		t.Errorf("removed his own: %d %s", rec.Code, rec.Body)
	}
}

// A project that existed before stays everybody's, with an address and without one.
func TestExistingProjectsStayShared(t *testing.T) {
	f := newGitFolders(t)
	for i, address := range []string{"", gitHubPrivate} {
		old, err := f.store.CreateProject(f.ctx, protocol.Project{WorkspaceID: f.ws, TargetID: f.mac(f.bob), Name: fmt.Sprint("old-", i), Cwd: f.folder(fmt.Sprint("old-", i), onlyBobsRepo), RepoURL: address, CreatedByUserID: f.bob})
		if err != nil {
			t.Fatal(err)
		}
		if rec := f.as(f.dan, "GET", "/api/projects/"+old.ID, nil); rec.Code != http.StatusOK {
			t.Errorf("a member doesn't see it: %d", rec.Code)
		}
		var th protocol.Thread
		rec := f.as(f.bob, "POST", "/api/threads", map[string]any{"projectId": old.ID, "title": "open", "visibility": "workspace"})
		if err := json.Unmarshal(rec.Body.Bytes(), &th); err != nil || th.Visibility != "workspace" {
			t.Errorf("its thread: %q %d %s", th.Visibility, rec.Code, rec.Body)
		}
		if why := old.PlaceProblem(protocol.ExecutionTarget{ID: db.CloudTargetID(f.ws), Kind: protocol.TargetKindCloud}); (why == "") != (address != "") {
			t.Errorf("the cloud, with the address %q: %q", address, why)
		}
	}
}
