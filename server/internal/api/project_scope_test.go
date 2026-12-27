package api

import (
	"encoding/json"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/realtime"
)

// Personal and workspace projects from the outside (TON-408). In these tests Ada owns the workspace, Eve
// is an admin, Bob and Dan are members. project_only_user_test.go has the rest: nobody else sees or
// changes a personal project, whichever way it became one.

func TestANewProjectIsForWhomItWasAsked(t *testing.T) {
	f := newGitFolders(t)
	make := func(person string, body map[string]any) *httptest.ResponseRecorder {
		return f.as(person, "POST", "/api/projects/scoped", body)
	}
	folder := func(name, origin string) map[string]any {
		return map[string]any{"name": name, "targetId": f.mac(f.ada), "cwd": f.folder(name, origin)}
	}
	with := func(body map[string]any, key string, value any) map[string]any {
		out := maps.Clone(body)
		out[key] = value
		return out
	}
	empty := map[string]any{"name": "empty", "targetId": f.mac(f.ada), "empty": true, "cwd": f.dir + "/empty"}
	repo := map[string]any{"name": "repo", "repoUrl": gitHubPublic}
	for name, body := range map[string]map[string]any{"folder": folder("both", gitHubPrivate), "repository": repo} {
		mine := f.read(make(f.ada, with(body, "scope", "personal")), http.StatusCreated)
		ours := f.read(make(f.ada, with(body, "scope", "workspace")), http.StatusCreated)
		if mine.OnlyUserID != f.ada || ours.OnlyUserID != "" {
			t.Errorf("%s: personal is only for %q, workspace for %q", name, mine.OnlyUserID, ours.OnlyUserID)
		}
		for project, want := range map[string]int{mine.ID: http.StatusNotFound, ours.ID: http.StatusOK} {
			if rec := f.as(f.dan, "GET", "/api/projects/"+project, nil); rec.Code != want {
				t.Errorf("%s: another member gets %d, want %d", name, rec.Code, want)
			}
		}
	}
	// A folder without an address on the provider is for one person, and never quietly for everybody.
	if p := f.read(make(f.ada, with(empty, "scope", "personal")), http.StatusCreated); p.OnlyUserID != f.ada || !p.LocalFolder {
		t.Errorf("an empty folder: only for %q, local %t", p.OnlyUserID, p.LocalFolder)
	}
	if rec := make(f.ada, with(empty, "scope", "workspace")); rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), `"code":"project_only_you"`) {
		t.Errorf("an empty folder for everybody: %d %s", rec.Code, rec.Body)
	}
	// Personal isn't "this device only": with an address that works it may run everywhere.
	reachable := f.read(make(f.ada, with(folder("reachable", gitHubPrivate), "scope", "personal")), http.StatusCreated)
	local := f.read(make(f.ada, with(folder("local", ""), "scope", "personal")), http.StatusCreated)
	if !reachable.RunsOn.Cloud || !reachable.RunsOn.AnyDevice || !reachable.Shareable || reachable.LocalFolder || !local.LocalFolder || local.RunsOn.Cloud || local.RunsOn.AnyDevice || local.Shareable {
		t.Errorf("reachable %+v %t, local %+v %t", reachable.RunsOn, reachable.Shareable, local.RunsOn, local.Shareable)
	}
	for _, scope := range []any{"team", "", nil} {
		if rec := make(f.ada, with(repo, "scope", scope)); rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "scope must be personal or workspace") {
			t.Errorf("scope %v: %d %s", scope, rec.Code, rec.Body)
		}
	}
	// A client from before the scope still gets what it always got.
	if p := f.read(f.as(f.ada, "POST", "/api/projects", repo), http.StatusCreated); p.OnlyUserID != "" {
		t.Errorf("an older client's project is only for %q", p.OnlyUserID)
	}
	if p := f.read(f.as(f.ada, "POST", "/api/projects", with(repo, "scope", "personal")), http.StatusCreated); p.OnlyUserID != f.ada {
		t.Errorf("a scope on the old route is left out: only for %q", p.OnlyUserID)
	}
	mustExecAPI(t, f.store, `UPDATE workspaces SET allow_private_threads = FALSE WHERE id = $1`, f.ws)
	if rec := make(f.ada, with(repo, "scope", "personal")); rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "Make it a workspace project") {
		t.Errorf("personal without private threads: %d %s", rec.Code, rec.Body)
	}
}

// A computer is never picked for the person (TON-537): whoever owns it can read what is cloned there. A repository without a
// named computer belongs to the cloud, and a folder without one is refused.
func TestANewProjectNeverPicksAComputerItself(t *testing.T) {
	f := newGitFolders(t)
	for _, scope := range []string{"personal", "workspace"} {
		for _, clone := range []bool{true, false} {
			p := f.read(f.as(f.dan, "POST", "/api/projects/scoped", map[string]any{"name": "repo", "scope": scope, "repoUrl": gitHubPublic, "clone": clone}), http.StatusCreated)
			if p.TargetID != "" || p.Cwd != "" {
				t.Errorf("%s, clone %t: on %q in %q", scope, clone, p.TargetID, p.Cwd)
			}
		}
		for name, body := range map[string]map[string]any{
			"folder":              {"cwd": f.folder("unnamed-"+scope, "")},
			"repository's folder": {"cwd": f.dir + "/clone", "repoUrl": gitHubPublic},
			"empty":               {"empty": true},
		} {
			body["name"], body["scope"] = "unnamed", scope
			if rec := f.as(f.dan, "POST", "/api/projects/scoped", body); rec.Code != http.StatusBadRequest {
				t.Errorf("%s, %s: %d %s", name, scope, rec.Code, rec.Body)
			}
		}
	}
}

// A folder is only for the person whose computer it is on, also when everybody in the workspace may use that computer (TON-534).
func TestAFolderIsForThePersonWhoOwnsItsComputer(t *testing.T) {
	f := newGitFolders(t)
	const web, api = "/home/work/web", "/home/work/api"
	device := f.secondDevice(f.bob, web, api)
	tgt, err := f.store.GetTarget(f.ctx, device)
	if err != nil {
		t.Fatal(err)
	}
	add := func(person, scope, cwd string) *httptest.ResponseRecorder {
		return f.as(person, "POST", "/api/projects/scoped", map[string]any{"name": scope, "targetId": device, "cwd": cwd, "scope": scope})
	}
	refused := func(what string, rec *httptest.ResponseRecorder, code string) {
		t.Helper()
		if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), `"code":"`+code+`"`) {
			t.Errorf("%s: %d %s", what, rec.Code, rec.Body)
		}
	}
	for _, access := range []string{"personal", "shared"} {
		if _, err := f.store.UpdatePairedDevice(f.ctx, tgt.NodeID, "", access); err != nil {
			t.Fatal(err)
		}
		refused("for everybody, "+access, add(f.bob, "workspace", web), "project_only_you")
		mine := f.read(add(f.bob, "personal", web), http.StatusCreated)
		if mine.OnlyUserID != f.bob || mine.Shareable || !mine.LocalFolder || !slices.Equal(mine.RunsOn.Devices, []string{device}) || f.as(f.dan, "GET", "/api/projects/"+mine.ID, nil).Code != http.StatusNotFound {
			t.Fatalf("%s: only for %q, shareable %t, runs on %+v", access, mine.OnlyUserID, mine.Shareable, mine.RunsOn)
		}
		refused("shared, "+access, f.as(f.bob, "PATCH", "/api/projects/"+mine.ID, map[string]any{"shared": true}), "project_only_you")
	}
	// Dan may use the computer now, but git there would sign in as Bob.
	refused("on somebody else's", add(f.dan, "personal", api), "project_own_computer")
	refused("on somebody else's, as an admin", add(f.ada, "personal", api), "project_own_computer")
	rec := f.as(f.dan, "POST", "/api/projects/check-folder", map[string]any{"targetId": device, "cwd": api})
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "on your own computer") {
		t.Errorf("the dialog reads: %d %s", rec.Code, rec.Body)
	}
	mustExecAPI(t, f.store, `UPDATE workspaces SET allow_private_threads = FALSE WHERE id = $1`, f.ws)
	refused("without private threads", add(f.bob, "personal", api), "private_threads_disabled")
}

// An admin learns that a member's personal project exists, whose it is, its source, computer and last
// use, and nothing else; every write is refused, and nobody but admins gets even that.
func TestAdminsKnowThatMembersHavePersonalProjects(t *testing.T) {
	f := newOnlyBobs(t)
	mustExecAPI(t, f.store, `UPDATE projects SET instructions = 'zebra-instructions', setup_script = 'zebra-script', description = 'zebra-description' WHERE id = $1`, f.project.ID)
	members := func(person string) (int, string) {
		rec := f.as(person, "GET", "/api/projects/members", nil)
		return rec.Code, rec.Body.String()
	}
	for who, person := range map[string]string{"owner": f.ada, "admin": f.eve} {
		code, body := members(person)
		var got []map[string]any
		if err := json.Unmarshal([]byte(body), &got); err != nil || code != http.StatusOK || len(got) != 1 {
			t.Fatalf("the %s: %d %s", who, code, body)
		}
		if keys := slices.Sorted(maps.Keys(got[0])); !slices.Equal(keys, []string{"id", "lastUsedAt", "machine", "name", "person"}) {
			t.Errorf("the %s gets %v", who, keys)
		}
		if got[0]["name"] != "zebra-secret" || got[0]["machine"] != "laptop" || got[0]["person"].(map[string]any)["userId"] != f.bob || got[0]["lastUsedAt"] == "" {
			t.Errorf("the %s: %v", who, got[0])
		}
		for _, secret := range []string{f.project.Cwd, f.dir, f.thread.ID, "zebra-thread", f.issue.ID, "zebra-issue", "zebra-script", "zebra-instructions", "zebra-description", f.mac(f.bob)} {
			if strings.Contains(body, secret) {
				t.Errorf("the %s sees %q: %s", who, secret, body)
			}
		}
	}
	// Bob isn't in his own list of other people, members get nothing, and an admin's agent doesn't either.
	token := f.liveTurn(f.create(f.ada, "adas", gitHubPublic).ID, f.ada, f.ada, nil).token
	for who, rec := range map[string]*httptest.ResponseRecorder{
		"bob": f.as(f.bob, "GET", "/api/projects/members", nil), "member": f.as(f.dan, "GET", "/api/projects/members", nil),
		"agent": f.call("GET", "/api/projects/members", token, ""), "nobody": f.call("GET", "/api/projects/members", "", ""),
	} {
		if rec.Code < 400 || strings.Contains(rec.Body.String(), "zebra") {
			t.Errorf("%s: %d %s", who, rec.Code, rec.Body)
		}
	}

	// Every route that writes to a project, with the id the admin knows from the list.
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
	tried := 0
	for _, m := range regexp.MustCompile(`\w+\.(Post|Put|Patch|Delete)\("(/projects/\{id\}[^"]*)"`).FindAllStringSubmatch(string(source), -1) {
		path := regexp.MustCompile(`\{[^}]+\}`).ReplaceAllString(strings.Replace(m[2], "{id}", f.project.ID, 1), "none")
		for who, person := range map[string]string{"owner": f.ada, "admin": f.eve} {
			tried++
			if rec := f.as(person, strings.ToUpper(m[1]), "/api"+path, map[string]any{"targetId": f.mac(person), "name": "taken", "shared": true, "path": "/w/x", "spec": map[string]any{}}); rec.Code != http.StatusNotFound {
				t.Errorf("%s %s as the %s: %d %s", m[1], m[2], who, rec.Code, rec.Body)
			}
		}
	}
	if tried < 20 {
		t.Errorf("only %d writes were tried", tried)
	}

	// Archived, or of somebody who left: not in the list.
	mustExecAPI(t, f.store, `UPDATE projects SET archived = TRUE WHERE id = $1`, f.project.ID)
	if _, body := members(f.ada); body != "[]\n" && body != "[]" {
		t.Errorf("archived: %s", body)
	}
	mustExecAPI(t, f.store, `UPDATE projects SET archived = FALSE WHERE id = $1`, f.project.ID)
	mustExecAPI(t, f.store, `DELETE FROM workspace_members WHERE workspace_id = $1 AND user_id = $2`, f.ws, f.bob)
	if _, body := members(f.ada); strings.Contains(body, "zebra") {
		t.Errorf("somebody who left: %s", body)
	}
}

// Somebody who stops being an admin loses the list with the next request, and their open app is closed
// so that it asks again. Somebody who becomes one gets it.
func TestTheMembersListFollowsTheRole(t *testing.T) {
	f := newOnlyBobs(t)
	hub := realtime.NewHub(f.store)
	defer hub.Close()
	hub.SetEventScoper(f.srv.scopeWorkspaceEvent)
	f.srv.realtimeHub = hub
	server := httptest.NewServer(f.srv.Router())
	defer server.Close()
	eve, session := f.listen(server, f.eve), f.session(f.eve)
	list := func() int { return f.call("GET", "/api/projects/members", session, "").Code }
	if code := list(); code != http.StatusOK {
		t.Fatalf("as an admin: %d", code)
	}
	role := func(name string) {
		t.Helper()
		if rec := f.as(f.ada, "PATCH", "/api/workspaces/"+f.ws+"/members/"+f.eve, map[string]any{"role": name}); rec.Code != http.StatusOK {
			t.Fatalf("%s: %d %s", name, rec.Code, rec.Body)
		}
	}
	role("member")
	if code := list(); code != http.StatusForbidden {
		t.Errorf("after losing the role: %d", code)
	}
	for range eve.frames { // ends when the server closed the socket
	}
	role("admin")
	if code := list(); code != http.StatusOK {
		t.Errorf("an admin again: %d", code)
	}
}

// A workspace project can't be made personal by anybody, and one that is deleted tells everybody at once.
func TestAWorkspaceProjectStaysOneUntilItIsDeleted(t *testing.T) {
	f := newGitFolders(t)
	hub := realtime.NewHub(f.store)
	defer hub.Close()
	hub.SetEventScoper(f.srv.scopeWorkspaceEvent)
	f.srv.realtimeHub = hub
	server := httptest.NewServer(f.srv.Router())
	defer server.Close()
	p := f.read(f.as(f.bob, "POST", "/api/projects/scoped", map[string]any{"name": "ours", "repoUrl": gitHubPublic, "scope": "workspace"}), http.StatusCreated)
	path := "/api/projects/" + p.ID
	for who, person := range map[string]string{"owner": f.ada, "admin": f.eve, "its creator": f.bob, "member": f.dan} {
		if rec := f.as(person, "PATCH", path, map[string]any{"shared": false}); rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "can't be made personal") {
			t.Errorf("made personal by the %s: %d %s", who, rec.Code, rec.Body)
		}
		f.read(f.as(person, "PATCH", path, map[string]any{"onlyUserId": person, "scope": "personal"}), http.StatusOK) // no such fields
	}
	if now, _ := f.store.GetProject(f.ctx, p.ID); now.OnlyUserID != "" {
		t.Fatalf("it is only for %q now", now.OnlyUserID)
	}
	dan := f.listen(server, f.dan)
	if rec := f.as(f.ada, "DELETE", path, nil); rec.Code >= 300 {
		t.Fatalf("deleted: %d %s", rec.Code, rec.Body)
	}
	if got := strings.Join(dan.heard(t, "deleted"), "\n"); !strings.Contains(got, "projects.updated") {
		t.Errorf("another member's open app hears %q", got)
	}
	var list []protocol.Project
	if err := json.Unmarshal(f.as(f.dan, "GET", "/api/projects", nil).Body.Bytes(), &list); err != nil || len(list) != 0 || f.as(f.dan, "GET", path, nil).Code != http.StatusNotFound {
		t.Errorf("they still see it: %v %v", list, err)
	}
}

// Sharing a personal project shows the project, never the conversations in it.
func TestSharingAPersonalProjectKeepsItsThreadsPrivate(t *testing.T) {
	f := newGitFolders(t)
	p := f.read(f.as(f.bob, "POST", "/api/projects/scoped", map[string]any{"name": "mine", "repoUrl": gitHubPublic, "scope": "personal"}), http.StatusCreated)
	var th protocol.Thread
	if err := json.Unmarshal(f.as(f.bob, "POST", "/api/threads", map[string]any{"projectId": p.ID, "title": "zebra", "targetId": f.mac(f.bob)}).Body.Bytes(), &th); err != nil || th.ID == "" {
		t.Fatal(err)
	}
	f.read(f.as(f.bob, "PATCH", "/api/projects/"+p.ID, map[string]any{"shared": true}), http.StatusOK)
	for who, person := range map[string]string{"owner": f.ada, "admin": f.eve, "member": f.dan} {
		if f.as(person, "GET", "/api/projects/"+p.ID, nil).Code != http.StatusOK {
			t.Errorf("the %s doesn't see the project", who)
		}
		list := f.as(person, "GET", "/api/threads?projectId="+p.ID, nil)
		if f.as(person, "GET", "/api/threads/"+th.ID, nil).Code != http.StatusNotFound || strings.Contains(list.Body.String(), "zebra") {
			t.Errorf("the %s sees the thread", who)
		}
	}
	if now, err := f.store.GetThread(f.ctx, th.ID); err != nil || now.Visibility != "private" {
		t.Errorf("the thread is %q, %v", now.Visibility, err)
	}
}
