package api

import (
	"encoding/json"
	"net/http"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/SnowingFox/ton618/server/internal/node"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// anotherComputer is one more of a person's own. It reads the same folders as all the others here.
func (f *gitFolders) anotherComputer(person string, online bool) string {
	f.t.Helper()
	tgt := f.ownComputer(person)
	mustExecAPI(f.t, f.store, `UPDATE nodes SET access = 'personal' WHERE workspace_id = $1 AND owner_user_id <> ''`, f.ws) // as a paired one is
	if online {
		f.srv.nodeHub.RegisterRuntime(node.NewEmbeddedLocalNode(tgt.NodeID, f.ws, "", filepath.Join(f.dir, "worktrees")))
	}
	return tgt.ID
}

// removeComputer is what Devices does with a paired computer. removed = false: it was paired again.
func (f *gitFolders) removeComputer(targetID string, removed bool) {
	f.t.Helper()
	mustExecAPI(f.t, f.store, `UPDATE nodes SET revoked_at = CASE WHEN $2 THEN NOW() END WHERE id = (SELECT node_id FROM execution_targets WHERE id = $1)`, targetID, removed)
}

func (f *gitFolders) putOn(person, projectID, targetID, path string) (status int, code string, p protocol.Project) {
	f.t.Helper()
	rec := f.as(person, "POST", "/api/projects/"+projectID+"/locations", map[string]any{"targetId": targetID, "path": path})
	var refused struct{ Code string }
	_ = json.Unmarshal(rec.Body.Bytes(), &refused)
	_ = json.Unmarshal(rec.Body.Bytes(), &p)
	return rec.Code, refused.Code, p
}

// TON-577: a folder project whose computer was removed goes to another own computer, with its issues and threads.
func TestAFolderWhoseComputerWasRemovedGoesToAnotherOne(t *testing.T) {
	f := newGitFolders(t)
	recordAutomations(t, f.srv, f.store)
	old, next, away := f.mac(f.bob), f.anotherComputer(f.bob, true), f.anotherComputer(f.bob, false)
	p := f.create(f.bob, "notes", "")
	folder := f.folder("notes-again", "")
	path := "/api/projects/" + p.ID
	var th protocol.Thread
	_ = json.Unmarshal(f.as(f.bob, "POST", "/api/threads", map[string]any{"projectId": p.ID, "title": "old thread"}).Body.Bytes(), &th)
	if rec := f.as(f.bob, "POST", "/api/issues", map[string]any{"projectId": p.ID, "title": "an issue"}); rec.Code >= 300 || th.TargetID != old {
		t.Fatalf("an issue: %d %s, the thread on %q", rec.Code, rec.Body, th.TargetID)
	}
	refused := func(when, person, targetID, path string, status int, code string) {
		t.Helper()
		if got, gotCode, _ := f.putOn(person, p.ID, targetID, path); got != status || gotCode != code {
			t.Errorf("%s: %d %s, want %d %s", when, got, gotCode, status, code)
		}
		if now, err := f.store.GetProject(f.ctx, p.ID); err != nil || now.TargetID != old || now.Cwd != p.Cwd {
			t.Errorf("%s: it moved to %q in %q, %v", when, now.Cwd, now.TargetID, err)
		}
	}
	offers := func(when string, want bool) {
		t.Helper()
		if got := f.read(f.as(f.bob, "GET", path, nil), http.StatusOK); got.NeedsComputer != want {
			t.Errorf("%s: a new computer is offered: %t", when, got.NeedsComputer)
		}
	}

	offers("its computer is there", false)
	refused("its computer is there", f.bob, next, folder, http.StatusConflict, errCodeDeviceOnly)
	f.srv.nodeHub.Disconnect(strings.TrimPrefix(old, "tgt-"))
	offers("its computer is offline", false)
	refused("its computer is offline", f.bob, next, folder, http.StatusConflict, errCodeDeviceOnly)

	f.removeComputer(old, true)
	offers("its computer was removed", true)
	agent := f.liveTurn(p.ID, f.bob, f.bob, func(th *protocol.Thread) { th.TargetID = next })
	for bearer, code := range map[string]string{f.session(f.bob): errCodePeopleOnly, agent.token: "forbidden"} { // the command line, which agents use too, and an agent
		if rec := f.call("POST", path+"/locations", bearer, `{"targetId":"`+next+`","path":"`+folder+`"}`); rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), `"code":"`+code+`"`) {
			t.Errorf("not in the app: %d %s, want %s", rec.Code, rec.Body, code)
		}
	}
	mustExecAPI(t, f.store, `DELETE FROM threads WHERE project_id = $1 AND id <> $2`, p.ID, th.ID)
	if ov := f.as(f.bob, "GET", path+"/overview", nil); ov.Code != http.StatusOK || !strings.Contains(ov.Body.String(), folderGone) {
		t.Errorf("its page says: %d %s", ov.Code, ov.Body)
	}
	plain := filepath.Dir(folder)
	for _, c := range []struct {
		when, person, target, path string
		status                     int
		code                       string
	}{
		{"an admin", f.eve, f.mac(f.eve), folder, http.StatusNotFound, "not_found"},
		{"another member", f.dan, f.mac(f.dan), folder, http.StatusNotFound, "not_found"},
		{"somebody else's computer", f.bob, f.mac(f.dan), folder, http.StatusNotFound, "not_found"},
		{"a computer that everybody uses", f.bob, f.target, folder, http.StatusConflict, errCodeOwnComputer},
		{"the removed one", f.bob, old, folder, http.StatusNotFound, "not_found"},
		{"one that is offline", f.bob, away, folder, http.StatusServiceUnavailable, "node_unavailable"},
		{"no Git repository", f.bob, next, plain, http.StatusBadRequest, "not_a_git_repo"},
		{"no such folder", f.bob, next, folder + "-missing", http.StatusBadRequest, "path_missing"},
		{"no folder named", f.bob, next, "", http.StatusBadRequest, "validation_error"},
		{"the home folder", f.bob, next, "~", http.StatusUnprocessableEntity, "unsafe_path"},
	} {
		refused(c.when, c.person, c.target, c.path, c.status, c.code)
	}

	if err := f.store.PutProjectCheckoutPath(f.ctx, p.ID, next, "/from/before", false); err != nil {
		t.Fatal(err)
	}
	if got := f.read(f.as(f.bob, "GET", path, nil), http.StatusOK); !got.NeedsComputer || len(got.Locations) != 0 {
		t.Errorf("a folder recorded there before hides that a computer is needed: %+v", got.Locations)
	}
	status, code, moved := f.putOn(f.bob, p.ID, next, folder)
	if status != http.StatusOK || moved.TargetID != next || moved.Cwd != folder || moved.OnlyUserID != f.bob || !moved.LocalFolder || moved.NeedsComputer || moved.RunsOn.Cloud || moved.RunsOn.AnyDevice ||
		len(moved.RunsOn.Devices) != 1 || moved.RunsOn.Devices[0] != next || len(moved.Locations) != 1 || moved.Locations[0].Path != folder {
		t.Fatalf("it was put on the new one: %d %s %+v, runs on %+v, is at %+v", status, code, moved, moved.RunsOn, moved.Locations)
	}
	if _, _, err := f.store.GetProjectCheckoutPath(f.ctx, p.ID, next); err == nil {
		t.Error("the folder recorded there before is still known beside its own")
	}
	var threads, issues int
	if err := f.store.Pool().QueryRow(f.ctx, `SELECT (SELECT COUNT(*) FROM threads WHERE project_id = $1), (SELECT COUNT(*) FROM issues WHERE project_id = $1)`, p.ID).Scan(&threads, &issues); err != nil || threads != 1 || issues != 1 {
		t.Errorf("it has %d threads and %d issues, %v", threads, issues, err)
	}
	// Its threads go on there when the person moves them.
	var went protocol.Thread
	if rec := f.as(f.bob, "PATCH", "/api/threads/"+th.ID, map[string]any{"targetId": next}); rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &went) != nil || went.TargetID != next || went.Cwd != folder {
		t.Errorf("the old thread: %d %s", rec.Code, rec.Body)
	}
	// And from now on it stays, also when the first computer comes back.
	f.removeComputer(old, false)
	if got, gotCode, _ := f.putOn(f.bob, p.ID, old, p.Cwd); got != http.StatusConflict || gotCode != errCodeDeviceOnly {
		t.Errorf("back on the first one: %d %s", got, gotCode)
	}
}

// An SSH host that is removed takes its row with it, so the project names none. One with an address elsewhere is a folder too.
func TestAFolderWithoutAnyComputer(t *testing.T) {
	f := newGitFolders(t)
	next := f.anotherComputer(f.bob, true)
	for name, change := range map[string]string{
		"names none":            `UPDATE projects SET target_id = NULL WHERE id = $1`,
		"has an address abroad": `UPDATE projects SET target_id = NULL, repo_url = 'https://git.example.org/acme/notes.git' WHERE id = $1`,
	} {
		p := f.create(f.bob, "p"+randomHex(3), "")
		mustExecAPI(t, f.store, change, p.ID)
		f.store.SetOnProvider(func(string) bool { return false })
		status, code, moved := f.putOn(f.bob, p.ID, next, p.Cwd)
		if status != http.StatusOK || moved.TargetID != next || moved.Cwd != p.Cwd || moved.OnlyUserID != f.bob {
			t.Errorf("one that %s: %d %s %+v", name, status, code, moved)
		}
	}
	// Others see this one, so a folder of one person would open to them.
	shared := f.createShared(f.bob, "shared", "")
	f.removeComputer(f.mac(f.bob), true)
	if got := f.read(f.as(f.bob, "GET", "/api/projects/"+shared.ID, nil), http.StatusOK); got.NeedsComputer {
		t.Error("a new computer is offered for a project that others see")
	}
	if status, code, _ := f.putOn(f.bob, shared.ID, next, shared.Cwd); status != http.StatusConflict || code != errCodeDeviceOnly {
		t.Errorf("a project that others see: %d %s", status, code)
	}
}

// Two windows choose at the same time: one wins, and the project is where that one said.
func TestTwoNewComputersAtOnce(t *testing.T) {
	f := newGitFolders(t)
	a, b := f.anotherComputer(f.bob, true), f.anotherComputer(f.bob, true)
	p := f.create(f.bob, "notes", "")
	f.removeComputer(f.mac(f.bob), true)
	for range 4 {
		mustExecAPI(t, f.store, `UPDATE projects SET target_id = $2 WHERE id = $1`, p.ID, f.mac(f.bob))
		var wg sync.WaitGroup
		got := map[string]int{}
		var mu sync.Mutex
		for _, id := range []string{a, b} {
			wg.Go(func() {
				status, _, _ := f.putOn(f.bob, p.ID, id, p.Cwd)
				mu.Lock()
				defer mu.Unlock()
				got[id] = status
			})
		}
		wg.Wait()
		now, err := f.store.GetProject(f.ctx, p.ID)
		if err != nil || got[now.TargetID] != http.StatusOK || got[a]+got[b] != http.StatusOK+http.StatusConflict {
			t.Fatalf("answers %v, it is on %q, %v", got, now.TargetID, err)
		}
	}
}
