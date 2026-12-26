package api

import (
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// A Git address belongs to its folder (TON-369): what a check found is saved with the change that it
// allows, and it goes with the folder when that becomes the primary one. The first two tests are
// TH-2784's from the review of #363.

// extraOf is a project's folder beside the primary one.
func extraOf(t *testing.T, p protocol.Project) protocol.ProjectFolder {
	t.Helper()
	i := slices.IndexFunc(p.Folders, func(d protocol.ProjectFolder) bool { return !d.Primary })
	if i < 0 {
		t.Fatalf("%s has no second folder: %+v", p.Name, p.Folders)
	}
	return p.Folders[i]
}

func TestARepairedFolderTakesItsAddressAlong(t *testing.T) {
	for name, old := range map[string]string{"added": "", "changed": onlyBobsRepo} {
		t.Run(name, func(t *testing.T) {
			f := newGitFolders(t)
			first, second := f.folder("first", gitHubPrivate), f.folder("second", old)
			p := f.read(f.as(f.ada, "POST", "/api/projects", map[string]any{"name": name, "targetId": f.mac(f.ada), "folders": []string{first, second}}), http.StatusCreated)
			route := "/api/projects/" + p.ID
			if old == "" {
				f.git(second, "remote", "add", "origin", gitHubPublic)
			} else {
				f.git(second, "remote", "set-url", "origin", gitHubPublic)
			}
			open := f.read(f.as(f.ada, "PATCH", route, map[string]any{"repoUrl": gitHubPrivate}), http.StatusOK)
			if open.OnlyUserID != f.ada || open.RepoURL != gitHubPrivate || extraOf(t, open).RepoURL != gitHubPublic {
				t.Fatalf("saving the address: %q, second folder %q, only for %q", open.RepoURL, extraOf(t, open).RepoURL, open.OnlyUserID)
			}
			shared := f.read(f.as(f.ada, "PATCH", route, map[string]any{"shared": true}), http.StatusOK)
			swapped := f.read(f.as(f.ada, "POST", route+"/folders/"+extraOf(t, shared).ID+"/primary", map[string]any{"targetId": f.mac(f.ada)}), http.StatusOK)
			if swapped.RepoURL != gitHubPublic || swapped.Cwd != second || extraOf(t, swapped).RepoURL != gitHubPrivate {
				t.Errorf("made primary: address %q in %q, the old one keeps %q", swapped.RepoURL, swapped.Cwd, extraOf(t, swapped).RepoURL)
			}
			back := f.read(f.as(f.ada, "POST", route+"/folders/"+extraOf(t, swapped).ID+"/primary", map[string]any{"targetId": f.mac(f.ada)}), http.StatusOK)
			if back.RepoURL != gitHubPrivate || back.Cwd != first || extraOf(t, back).RepoURL != gitHubPublic {
				t.Errorf("and back: address %q in %q, the other %q", back.RepoURL, back.Cwd, extraOf(t, back).RepoURL)
			}
		})
	}
}

// The two project endpoints read cwd and folders the same way: preview and creation say the same.
func TestPreviewReadsFoldersAsCreationDoes(t *testing.T) {
	f := newGitFolders(t)
	local, public := f.folder("local", ""), f.folder("public", gitHubPublic)
	for name, body := range map[string]map[string]any{
		"apart":    {"cwd": local, "folders": []string{public}},
		"together": {"cwd": local, "folders": []string{local, public}},
		"no cwd":   {"folders": []string{local, public}},
		"last":     {"cwd": public, "folders": []string{local}},
	} {
		body["targetId"] = f.mac(f.ada)
		var preview protocol.ProjectFolderCheck
		if rec := f.as(f.ada, "POST", "/api/projects/check-folder", body); rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &preview) != nil {
			t.Fatalf("%s: preview %d %s", name, rec.Code, rec.Body)
		}
		body["name"], body["onlyYou"] = name, preview.OnlyYou
		p := f.read(f.as(f.ada, "POST", "/api/projects", body), http.StatusCreated)
		if !preview.OnlyYou || preview.Folder != local || p.OnlyUserID != f.ada || len(p.Folders) != 2 {
			t.Errorf("%s: preview %+v, created only for %q with %d folders", name, preview, p.OnlyUserID, len(p.Folders))
		}
	}
	many := make([]string, protocol.MaxProjectFolders)
	for i := range many {
		many[i] = f.dir + "/many-" + string(rune('a'+i))
	}
	for _, path := range []string{"/api/projects/check-folder", "/api/projects"} {
		if rec := f.as(f.ada, "POST", path, map[string]any{"name": "many", "targetId": f.mac(f.ada), "cwd": local, "folders": many}); rec.Code != http.StatusUnprocessableEntity || !strings.Contains(rec.Body.String(), "too_many_folders") {
			t.Errorf("%s with one folder too many: %d %s", path, rec.Code, rec.Body)
		}
	}
}

// A project that stays on its device keeps no address when its primary folder changes, and one that
// is only its person's but open keeps running where it could.
func TestMakingAnotherFolderPrimaryOpensNothing(t *testing.T) {
	f := newGitFolders(t)
	good, local, second := f.folder("good", gitHubPrivate), f.folder("local", ""), f.folder("second", gitHubPublic)
	closed := f.read(f.as(f.ada, "POST", "/api/projects", map[string]any{"name": "closed", "targetId": f.mac(f.ada), "folders": []string{local, good}}), http.StatusCreated)
	swapped := f.read(f.as(f.ada, "POST", "/api/projects/"+closed.ID+"/folders/"+extraOf(t, closed).ID+"/primary", nil), http.StatusOK)
	if swapped.Cwd != good || swapped.RepoURL != "" || swapped.RunsOn == nil || swapped.RunsOn.Cloud || !slices.Equal(swapped.RunsOn.Devices, []string{f.mac(f.ada)}) {
		t.Errorf("a closed one: %q in %q, runs on %+v", swapped.RepoURL, swapped.Cwd, swapped.RunsOn)
	}

	open := f.read(f.as(f.ada, "POST", "/api/projects", map[string]any{"name": "open", "targetId": f.mac(f.ada), "cwd": good}), http.StatusCreated)
	mustExecAPI(t, f.store, `UPDATE projects SET only_user_id = $2 WHERE id = $1`, open.ID, f.ada) // as after "Check again"
	open = f.read(f.as(f.ada, "POST", "/api/projects/"+open.ID+"/folders", map[string]any{"targetId": f.mac(f.ada), "path": second}), http.StatusOK)
	swapped = f.read(f.as(f.ada, "POST", "/api/projects/"+open.ID+"/folders/"+extraOf(t, open).ID+"/primary", nil), http.StatusOK)
	if swapped.RepoURL != gitHubPublic || swapped.OnlyUserID != f.ada || !swapped.RunsOn.Cloud || !swapped.RunsOn.AnyDevice {
		t.Errorf("an open one: %q only for %q, runs on %+v", swapped.RepoURL, swapped.OnlyUserID, swapped.RunsOn)
	}
}

// Locating a folder somewhere else on the project's own machine is adding that repository.
func TestRelocatingAFolderChecksItsRepository(t *testing.T) {
	f := newGitFolders(t)
	first, second, moved := f.folder("first", gitHubPrivate), f.folder("second", gitHubPublic), f.folder("moved", gitHubPrivate)
	p := f.read(f.as(f.ada, "POST", "/api/projects", map[string]any{"name": "two", "targetId": f.mac(f.ada), "folders": []string{first, second}}), http.StatusCreated)
	at := "/api/projects/" + p.ID + "/folders/" + extraOf(t, p).ID + "/paths/" + f.mac(f.ada)
	if rec := f.as(f.ada, "PUT", at, map[string]any{"path": f.folder("hidden", onlyBobsRepo)}); rec.Code != http.StatusConflict {
		t.Errorf("a repository the person can't reach: %d %s", rec.Code, rec.Body)
	}
	if got := extraOf(t, f.read(f.as(f.ada, "PUT", at, map[string]any{"path": moved}), http.StatusOK)); got.RepoURL != gitHubPrivate || got.Paths[0].Path != moved {
		t.Errorf("located: %+v", got)
	}
	// On their own computer a member may move the folder, but another repository is for admins.
	device := f.secondDevice(f.bob, "/home/bob/web", "/home/bob/web2")
	shared, err := f.store.CreateProject(f.ctx, protocol.Project{WorkspaceID: f.ws, TargetID: device, Name: "team", Cwd: "/home/bob/web"})
	if err != nil {
		t.Fatal(err)
	}
	ids, err := f.store.AddProjectFolders(f.ctx, shared.ID, []db.ProjectFolderInput{{Name: "api", TargetID: device, Path: "/home/bob/web", RepoURL: gitHubPublic}})
	if err != nil {
		t.Fatal(err)
	}
	f.srv.nodeHub.RegisterRuntime(&dirNode{id: strings.TrimPrefix(device, "tgt-"), dirs: map[string]bool{"/home/bob/web2": true}, nonGit: map[string]bool{"/home/bob/web2": true}})
	if rec := f.as(f.bob, "PUT", "/api/projects/"+shared.ID+"/folders/"+ids[0]+"/paths/"+device, map[string]any{"path": "/home/bob/web2"}); rec.Code != http.StatusForbidden {
		t.Errorf("a member changed the folder's repository: %d %s", rec.Code, rec.Body)
	}
}

// A plain folder inside a repository has no address of its own: it never gets the one of the repository
// around it, however it comes into the project (the first case is TH-2784's).
func TestAFolderInsideARepositoryHasNoAddress(t *testing.T) {
	f := newGitFolders(t)
	inside := func(repository, name string) string {
		dir := filepath.Join(repository, name)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		return dir
	}
	first, second := f.folder("first", gitHubPrivate), f.folder("second", gitHubPublic)
	shared := f.read(f.as(f.ada, "POST", "/api/projects", map[string]any{"name": "two", "targetId": f.mac(f.ada), "folders": []string{first, second}}), http.StatusCreated)
	folder := "/api/projects/" + shared.ID + "/folders/" + extraOf(t, shared).ID
	for name, docs := range map[string]string{"another repository": inside(f.folder("other", onlyBobsRepo), "docs"), "its own": inside(second, "docs")} {
		located := f.read(f.as(f.ada, "PUT", folder+"/paths/"+f.mac(f.ada), map[string]any{"path": docs}), http.StatusOK)
		if extra := extraOf(t, located); extra.RepoURL != "" || extra.Paths[0].Path != docs {
			t.Errorf("located in %s: %+v", name, extra)
		}
	}
	docs := inside(second, "docs")
	if rec := f.as(f.ada, "POST", folder+"/primary", nil); rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "A workspace project needs a Git address") {
		t.Errorf("made primary in a project that others see: %d %s", rec.Code, rec.Body)
	}
	mustExecAPI(t, f.store, `UPDATE projects SET only_user_id = $2 WHERE id = $1`, shared.ID, f.ada)
	if got := f.read(f.as(f.ada, "POST", folder+"/primary", nil), http.StatusOK); !got.LocalFolder || got.RepoURL != "" || (got.Cwd != docs && got.Cwd != inside(filepath.Join(f.dir, "other"), "docs")) {
		t.Errorf("made primary: %q in %q", got.RepoURL, got.Cwd)
	}
	added := f.read(f.as(f.ada, "POST", "/api/projects/"+f.create(f.ada, "third", gitHubPublic).ID+"/folders", map[string]any{"targetId": f.mac(f.ada), "path": docs}), http.StatusOK)
	if extra := extraOf(t, added); extra.RepoURL != "" {
		t.Errorf("added: %q", extra.RepoURL)
	}
	// In a project that stays on its device it keeps the project there, although the repository around it is public.
	own := f.read(f.as(f.ada, "POST", "/api/projects", map[string]any{"name": "own", "targetId": f.mac(f.ada), "cwd": f.folder("own", "")}), http.StatusCreated)
	f.read(f.as(f.ada, "POST", "/api/projects/"+own.ID+"/folders", map[string]any{"targetId": f.mac(f.ada), "path": docs}), http.StatusOK)
	if rec := f.as(f.ada, "PATCH", "/api/projects/"+own.ID, map[string]any{"repoUrl": gitHubPrivate}); rec.Code != http.StatusUnprocessableEntity || !strings.Contains(rec.Body.String(), "docs: The folder has no Git remote of its own") {
		t.Errorf("opened with it: %d %s", rec.Code, rec.Body)
	}
}

// What was checked is saved only if the folders are still the ones that were checked.
func TestACheckOfOtherFoldersIsNotSaved(t *testing.T) {
	f := newGitFolders(t)
	first, second := f.folder("first", gitHubPrivate), f.folder("second", "")
	p := f.read(f.as(f.ada, "POST", "/api/projects", map[string]any{"name": "race", "targetId": f.mac(f.ada), "folders": []string{first, second}}), http.StatusCreated)
	extra := extraOf(t, p)
	good := db.CheckedFolder{ID: extra.ID, Path: second, RepoURL: gitHubPublic}
	share := func(checked db.CheckedFolders) error {
		_, err := f.store.EditCheckedProject(f.ctx, p.ID, &checked, func(now *protocol.Project) error {
			now.OnlyUserID, now.RepoURL = "", gitHubPrivate
			return nil
		})
		return err
	}
	for name, checked := range map[string]db.CheckedFolders{
		"added":     {TargetID: f.mac(f.ada)},
		"removed":   {TargetID: f.mac(f.ada), Folders: []db.CheckedFolder{good, {ID: "gone", Path: "/w/gone"}}},
		"relocated": {TargetID: f.mac(f.ada), Folders: []db.CheckedFolder{{ID: extra.ID, Path: "/w/before", RepoURL: gitHubPublic}}},
		"moved":     {TargetID: "another", Folders: []db.CheckedFolder{good}},
	} {
		if err := share(checked); !errors.Is(err, db.ErrConflict) {
			t.Errorf("%s since the check: %v", name, err)
		}
	}
	if now, _ := f.store.GetProject(f.ctx, p.ID); now.OnlyUserID != f.ada || now.RepoURL != "" {
		t.Errorf("it was shared anyway: %+v", now)
	}
	if err := share(db.CheckedFolders{TargetID: f.mac(f.ada), Folders: []db.CheckedFolder{good}}); err != nil {
		t.Errorf("unchanged folders: %v", err)
	}
}

// The repair names the repository of the folder it is for, not the project's.
func TestTheFixIsForTheFolderItIsAbout(t *testing.T) {
	f := newGitFolders(t)
	p := f.read(f.as(f.ada, "POST", "/api/projects", map[string]any{"name": "two", "targetId": f.mac(f.ada),
		"folders": []string{f.folder("first", gitHubPrivate), f.folder("second", onlyBobsRepo)}}), http.StatusCreated)
	route := "/api/projects/" + p.ID
	var look protocol.ProjectGitAddress
	if err := json.Unmarshal(f.as(f.ada, "GET", route+"/git-address", nil).Body.Bytes(), &look); err != nil || look.Detected != gitHubPrivate || look.Check.Address != onlyBobsRepo {
		t.Errorf("settings: detected %q, check %+v, %v", look.Detected, look.Check, err)
	}
	var refused struct{ GitCheck protocol.ProjectGitCheck }
	rec := f.as(f.ada, "PATCH", route, map[string]any{"repoUrl": gitHubPrivate})
	if err := json.Unmarshal(rec.Body.Bytes(), &refused); err != nil || rec.Code != http.StatusUnprocessableEntity || refused.GitCheck.Address != onlyBobsRepo {
		t.Errorf("saving: %d %+v %v", rec.Code, refused, err)
	}
}

// A captain's crew setting that doesn't fit the project is refused when either of them changes, so no
// later crew start fails on it. It isn't dropped quietly, and other changes to the captain still save.
func TestACrewSettingHasToFitTheProject(t *testing.T) {
	f := newGitFolders(t)
	second := f.secondDevice(f.bob, "/home/bob/x")
	p := f.create(f.bob, "own", "")
	crew := func(target string) map[string]any {
		return map[string]any{"crewTargetId": target, "branchPrefix": "bob"}
	}
	if rec := f.as(f.bob, "POST", "/api/captains", map[string]any{"title": "c0", "projectId": p.ID, "targetId": f.mac(f.bob), "botConfig": crew(second)}); rec.Code != http.StatusConflict {
		t.Errorf("created with it: %d %s", rec.Code, rec.Body)
	}
	var captain protocol.Thread
	rec := f.as(f.bob, "POST", "/api/captains", map[string]any{"title": "c", "targetId": f.mac(f.bob), "botConfig": crew(second)})
	if err := json.Unmarshal(rec.Body.Bytes(), &captain); err != nil || rec.Code != http.StatusCreated {
		t.Fatalf("captain: %d %s", rec.Code, rec.Body)
	}
	mustExecAPI(t, f.store, `UPDATE threads SET visibility = 'private' WHERE id = $1`, captain.ID)
	path := "/api/captains/" + captain.ID
	rec = f.as(f.bob, "PATCH", path, map[string]any{"projectId": p.ID})
	if now, _ := f.store.GetThread(f.ctx, captain.ID); rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "The crew is set to run somewhere else") || now.ProjectID != "" || now.BotConfig.CrewTargetID != second {
		t.Errorf("only the project: %d %s, now %q with crew on %q", rec.Code, rec.Body, now.ProjectID, now.BotConfig.CrewTargetID)
	}
	if rec := f.as(f.bob, "PATCH", path, map[string]any{"projectId": p.ID, "botConfig": crew("")}); rec.Code != http.StatusOK {
		t.Fatalf("both together: %d %s", rec.Code, rec.Body)
	}
	if rec := f.as(f.bob, "PATCH", path, map[string]any{"botConfig": crew(second)}); rec.Code != http.StatusConflict {
		t.Errorf("only the crew: %d %s", rec.Code, rec.Body)
	}
	var th protocol.Thread
	rec = f.as(f.bob, "POST", "/api/threads", map[string]any{"captainId": captain.ID, "title": "crew"})
	if err := json.Unmarshal(rec.Body.Bytes(), &th); err != nil || rec.Code != http.StatusCreated || th.TargetID != f.mac(f.bob) || th.ProjectID != p.ID {
		t.Errorf("the next crew: %d on %q in %q", rec.Code, th.TargetID, th.ProjectID)
	}
	// A setting from before this rule doesn't get in the way of another change.
	mustExecAPI(t, f.store, `UPDATE threads SET bot_config = jsonb_set(bot_config, '{crewTargetId}', to_jsonb($2::text)) WHERE id = $1`, captain.ID, second)
	if rec := f.as(f.bob, "PATCH", path, map[string]any{"title": "renamed"}); rec.Code != http.StatusOK {
		t.Errorf("a new name: %d %s", rec.Code, rec.Body)
	}
}
