package api

import (
	"encoding/json"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/node"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/sandbox"
)

const madeUp = "made-up-value"

// folderDisk is a disk with a repository of the thread and files that are not the thread's. All values are made up.
type folderDisk struct {
	t                         *testing.T
	repo, home, outside, temp string
}

func newFolderDisk(t *testing.T) *folderDisk {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	temp, err := os.MkdirTemp("/tmp", "ton618-mcp.")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(temp) })
	d := &folderDisk{t: t, repo: root + "/repo", home: root + "/home", outside: root + "/outside", temp: temp}
	t.Setenv("HOME", d.home)
	for _, dir := range []string{d.outside, d.temp, d.home + "/.ton618", d.home + "/.ton618/claude"} {
		d.write(dir+"/env", "export KEY="+madeUp+"\n")
		d.write(dir+"/mcp.json", `{"key":"`+madeUp+`"}`)
		d.write(dir+"/.claude/skills/"+madeUp+"/SKILL.md", "---\nname: "+madeUp+"\ndescription: x\n---\n")
	}
	d.write(d.repo+"/main.txt", "fine\n")
	d.write(d.repo+"/.claude/skills/ours/SKILL.md", "---\nname: ours\ndescription: x\n---\n")
	for _, dir := range []string{d.repo, d.outside, d.temp, d.home + "/.ton618/claude"} {
		isolatedGit(t, dir, "init", "-q", "-b", "main")
		isolatedGit(t, dir, "add", ".")
		isolatedGit(t, dir, "commit", "-q", "-m", "one")
		isolatedGit(t, dir, "branch", madeUp)
	}
	for to, name := range map[string]string{d.outside: "linked", d.outside + "/env": "linked.txt", d.temp + "/mcp.json": "temp.png", d.home + "/.ton618/env": "home.png"} {
		if err := os.Symlink(to, d.repo+"/"+name); err != nil {
			t.Fatal(err)
		}
	}
	return d
}

func (d *folderDisk) write(p, text string) {
	d.t.Helper()
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		d.t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(text), 0o600); err != nil {
		d.t.Fatal(err)
	}
}

// notOurs are folders that don't belong to the thread, private ones and ones by another way.
func (d *folderDisk) notOurs() []string {
	return append(d.private(), d.outside, d.repo+"/linked", d.repo+"/../outside", d.home+"/.ton618", d.home, "/")
}

func (d *folderDisk) private() []string { return []string{d.temp, d.home + "/.ton618/claude"} }

type folderCall struct {
	name, method, path string
	body               map[string]any
	ours               int // the status in the thread's folder
}

func folderCalls() []folderCall {
	return []folderCall{
		{"files", "GET", "/files", nil, 200},
		{"file", "GET", "/file?path=main.txt", nil, 200},
		{"git", "GET", "/git", nil, 200},
		{"head", "GET", "/head", nil, 200},
		{"branches", "GET", "/branches", nil, 200},
		{"worktrees", "GET", "/worktrees", nil, 200},
		{"skills", "GET", "/skills?harness=claude-code", nil, 200},
		{"new branch", "POST", "/branches", map[string]any{"name": "topic"}, 201},
		{"delete branch", "DELETE", "/branches", map[string]any{"name": "topic", "force": true}, 204},
		{"new worktree", "POST", "/worktrees", map[string]any{"branch": "side", "newBranch": true}, 201},
		{"remove worktree", "DELETE", "/worktrees", map[string]any{"path": "/nonexistent"}, 404},
	}
}

func (c folderCall) in(f *sharingFixture, token, targetID, threadID, folder string) (int, string, string) {
	q := url.Values{}
	if threadID != "" {
		q.Set("threadId", threadID)
	}
	var body any
	if c.body != nil {
		sent := map[string]any{"cwd": folder}
		for k, v := range c.body {
			sent[k] = v
		}
		body = sent
	} else {
		q.Set("cwd", folder)
	}
	p, sep := "/api/targets/"+targetID+c.path, "?"
	if strings.Contains(p, "?") {
		sep = "&"
	}
	rec := f.do(token, f.teamWS.ID, c.method, p+sep+q.Encode(), body)
	return rec.Code, codeOf(rec), rec.Body.String()
}

// checkFolders calls every endpoint that takes a folder: it works in ours and answers for the others as for a missing one.
func checkFolders(t *testing.T, f *sharingFixture, who, token, targetID, threadID string, ours string, others []string, calls []folderCall) {
	t.Helper()
	for _, c := range calls {
		if status, code, body := c.in(f, token, targetID, threadID, ours); status != c.ours {
			t.Errorf("%s, %s in the thread's folder: %d %s %s, want %d", who, c.name, status, code, body, c.ours)
		} else if c.name == "skills" && !strings.Contains(body, `"ours"`) {
			t.Errorf("%s: the project's skill is missing: %s", who, body)
		}
		_, missing, _ := c.in(f, token, targetID, threadID, "/nonexistent")
		for _, folder := range others {
			status, code, body := c.in(f, token, targetID, threadID, folder)
			want := http.StatusNotFound
			if c.name == "skills" { // the person's own skills are there without a folder
				want = http.StatusOK
			}
			if status != want || code != missing || strings.Contains(body, madeUp) {
				t.Errorf("%s, %s in %s: %d %s %s, want %d %s", who, c.name, folder, status, code, body, want, missing)
			}
		}
	}
}

func reads(calls []folderCall) []folderCall {
	return slices.DeleteFunc(slices.Clone(calls), func(c folderCall) bool { return c.method != "GET" })
}

func TestAFolderInASandboxBelongsToTheThread(t *testing.T) {
	d := newSharedDisk(t, "https://github.com/acme/widgets.git")
	disk := newFolderDisk(t)
	d.srv.nodeHub.RegisterEmbedded(node.NewEmbeddedLocalNode(sandbox.NodeIDFor(d.st.Row.ID), d.teamWS.ID, "", ""))
	d.sql(`UPDATE cloud_sandboxes SET state = 'running' WHERE id = $1`, d.st.Row.ID)
	d.sql(`UPDATE threads SET cwd = $2 WHERE id = $1`, d.owner.ID, disk.repo)
	tgt := db.CloudTargetID(d.teamWS.ID)
	calls := folderCalls()
	noSandbox := func(c folderCall) bool { return c.name == "git" || c.name == "branches" }
	for _, c := range calls {
		if !noSandbox(c) {
			continue
		}
		if status, _, body := c.in(d.sharingFixture, d.editorTok, tgt, d.owner.ID, disk.repo); status != http.StatusServiceUnavailable {
			t.Errorf("%s reached the sandbox: %d %s", c.name, status, body)
		}
	}
	calls = slices.DeleteFunc(calls, noSandbox)
	checkFolders(t, d.sharingFixture, "viewer", d.viewerTok, tgt, d.owner.ID, disk.repo, disk.notOurs(), reads(calls))
	checkFolders(t, d.sharingFixture, "editor", d.editorTok, tgt, d.owner.ID, disk.repo, disk.notOurs(), calls)

	for _, q := range []string{"/tmp/", disk.temp, disk.home + "/", disk.outside + "/"} {
		var dirs []protocol.DirEntry
		if d.get(d.viewerTok, "/api/targets/"+tgt+"/dirs?threadId="+d.owner.ID+"&q="+url.QueryEscape(q), &dirs); len(dirs) > 0 {
			t.Errorf("folders to pick at %s: %v", q, dirs)
		}
	}
	disk.checkFilesAndPictures(d.sharingFixture, d.viewerTok, tgt, d.owner.ID)

	// The other thread of the sandbox works elsewhere.
	d.sql(`UPDATE threads SET cwd = $2 WHERE id = $1`, d.joined.ID, disk.outside)
	checkFolders(t, d.sharingFixture, "viewer of the other thread", d.viewerTok, tgt, d.owner.ID, disk.repo, []string{disk.outside}, reads(calls))
	// The folder that is stored for a project is not one of the sandbox.
	rec := d.do(d.viewerTok, d.teamWS.ID, http.MethodPatch, "/api/projects/"+d.owner.ProjectID, map[string]any{"targetId": tgt, "cwd": disk.outside})
	if rec.Code != http.StatusOK {
		t.Errorf("the project's folder: %d %s", rec.Code, rec.Body)
	}
	checkFolders(t, d.sharingFixture, "viewer who moved the project", d.viewerTok, tgt, d.owner.ID, disk.repo, []string{disk.outside}, reads(calls))
	// A captain's home is for the captain itself.
	home := disk.home + "/.ton618/bots/cap"
	disk.write(home+"/note.txt", "fine\n")
	for _, isCaptain := range []bool{true, false} {
		d.sql(`UPDATE threads SET is_captain = $2, bot_home = $3 WHERE id = $1`, d.owner.ID, isCaptain, home)
		status, _, _ := folderCall{method: "GET", path: "/file?path=note.txt"}.in(d.sharingFixture, d.viewerTok, tgt, d.owner.ID, home)
		if (status == http.StatusOK) != isCaptain {
			t.Errorf("home of a captain, asked for a captain %v: %d", isCaptain, status)
		}
	}
}

// checkFilesAndPictures: text files outside of the thread's folders don't come out, not by a link either. A picture that an
// answer names by its path does.
func (d *folderDisk) checkFilesAndPictures(f *sharingFixture, token, targetID, threadID string) {
	d.t.Helper()
	for _, folder := range append(d.notOurs(), d.repo) {
		for _, name := range []string{"env", "mcp.json", "linked/env", "linked.txt", "temp.png", "home.png", strings.TrimPrefix(d.outside, "/") + "/env"} {
			status, _, body := folderCall{method: "GET", path: "/file?path=" + url.QueryEscape(name)}.in(f, token, targetID, threadID, folder)
			if status != http.StatusNotFound || strings.Contains(body, madeUp) {
				d.t.Errorf("%s in %s: %d %s", name, folder, status, body)
			}
		}
	}
	d.write(d.outside+"/shot.png", "picture")
	d.write(d.temp+"/shot.png", "picture")
	for p, want := range map[string]int{
		d.outside + "/shot.png": 200, "temp.png": 404, "home.png": 404, d.repo + "/temp.png": 404, d.temp + "/shot.png": 404, "/nonexistent/a.png": 404,
	} {
		rec := f.do(token, f.teamWS.ID, http.MethodGet, "/api/threads/"+threadID+"/image?path="+url.QueryEscape(p), nil)
		if rec.Code != want || strings.Contains(rec.Body.String(), madeUp) {
			d.t.Errorf("picture %s: %d %s, want %d", p, rec.Code, rec.Body, want)
		}
	}
}

func TestAFolderOnASharedComputerBelongsToAThreadOrProject(t *testing.T) {
	f := newSharingFixture(t)
	disk := newFolderDisk(t)
	tgt := "tgt-" + f.teamWS.ID
	f.srv.nodeHub.RegisterEmbedded(node.NewEmbeddedLocalNode("node-"+f.teamWS.ID, f.teamWS.ID, "", ""))
	th := f.thread("workspace", false)
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := f.store.Pool().Exec(f.ctx, q, args...); err != nil {
			t.Fatal(err)
		}
	}
	exec(`UPDATE threads SET cwd = $2 WHERE id = $1`, th.ID, disk.repo)
	// The branches of a folder that is being picked can be listed anywhere, without private places.
	calls := slices.DeleteFunc(folderCalls(), func(c folderCall) bool { return c.name == "branches" })
	branches := slices.DeleteFunc(folderCalls(), func(c folderCall) bool { return c.name != "branches" })
	checkFolders(t, f, "viewer", f.viewerTok, tgt, th.ID, disk.repo, disk.notOurs(), reads(calls))
	checkFolders(t, f, "viewer without a thread", f.viewerTok, tgt, "", disk.repo, []string{disk.outside}, reads(calls))
	checkFolders(t, f, "viewer", f.viewerTok, tgt, th.ID, disk.repo, disk.private(), branches)
	for _, c := range calls {
		if status, _, body := c.in(f, f.viewerTok, tgt, th.ID, disk.repo); c.method != "GET" && status != http.StatusNotFound {
			t.Errorf("viewer, %s: %d %s", c.name, status, body)
		}
	}
	checkFolders(t, f, "editor", f.editorTok, tgt, th.ID, disk.repo, disk.notOurs(), calls)
	disk.checkFilesAndPictures(f, f.viewerTok, tgt, th.ID)

	exec(`UPDATE threads SET visibility = 'private' WHERE id = $1`, th.ID)
	checkFolders(t, f, "creator", f.creatorTok, tgt, "", disk.repo, []string{disk.outside}, reads(calls))
	files := folderCalls()[0]
	for _, id := range []string{th.ID, ""} {
		if status, _, body := files.in(f, f.viewerTok, tgt, id, disk.repo); status != http.StatusNotFound {
			t.Errorf("folder of somebody else's private thread: %d %s", status, body)
		}
	}
	proj, err := f.store.CreateProject(f.ctx, protocol.Project{WorkspaceID: f.teamWS.ID, Name: "Repo", TargetID: tgt, Cwd: disk.repo, CreatedByUserID: f.creator.ID})
	if err != nil {
		t.Fatal(err)
	}
	checkFolders(t, f, "viewer of the project", f.viewerTok, tgt, "", disk.repo, []string{disk.outside}, reads(calls))
	exec(`UPDATE projects SET only_user_id = $2 WHERE id = $1`, proj.ID, f.creator.ID)
	if status, _, body := files.in(f, f.viewerTok, tgt, "", disk.repo); status != http.StatusNotFound {
		t.Errorf("folder of somebody else's own project: %d %s", status, body)
	}
}

func TestTheOwnerOfAComputerUsesEveryFolderButPrivateOnes(t *testing.T) {
	f := newSharingFixture(t)
	disk := newFolderDisk(t)
	id, err := newDeviceNodeID("device")
	if err != nil {
		t.Fatal(err)
	}
	n, err := f.store.CreatePairedDevice(f.ctx, db.PairedDeviceRow{NodeID: id, WorkspaceID: f.teamWS.ID, Kind: "device", OwnerUserID: f.creator.ID, Name: "Laptop"})
	if err != nil {
		t.Fatal(err)
	}
	tgt, err := f.store.EnsureDeviceTarget(f.ctx, n)
	if err != nil {
		t.Fatal(err)
	}
	f.srv.nodeHub.RegisterEmbedded(node.NewEmbeddedLocalNode(id, f.teamWS.ID, "", ""))
	checkFolders(t, f, "owner", f.creatorTok, tgt.ID, "", disk.repo, disk.private(), folderCalls())
	env := folderCall{method: "GET", path: "/file?path=env"}
	if status, _, body := env.in(f, f.creatorTok, tgt.ID, "", disk.outside); status != http.StatusOK || !strings.Contains(body, madeUp) {
		t.Errorf("the owner's own file: %d %s", status, body)
	}
	for _, folder := range []string{disk.home + "/.ton618", disk.temp} {
		if status, _, body := env.in(f, f.creatorTok, tgt.ID, "", folder); status != http.StatusNotFound || strings.Contains(body, madeUp) {
			t.Errorf("env in %s: %d %s", folder, status, body)
		}
	}
	if status, _, _ := env.in(f, f.viewerTok, tgt.ID, "", disk.outside); status != http.StatusNotFound {
		t.Errorf("somebody else's computer: %d", status)
	}
	pick := func(q string) (names []string) {
		t.Helper()
		rec := f.do(f.creatorTok, f.teamWS.ID, http.MethodGet, "/api/targets/"+tgt.ID+"/dirs?limit=100&q="+url.QueryEscape(q), nil)
		var dirs []protocol.DirEntry
		if err := json.Unmarshal(rec.Body.Bytes(), &dirs); rec.Code != http.StatusOK || err != nil {
			t.Fatalf("folders at %s: %d %s", q, rec.Code, rec.Body)
		}
		for _, e := range dirs {
			names = append(names, filepath.Base(e.Path))
		}
		return names
	}
	if got := pick(filepath.Dir(disk.repo) + "/"); !slices.Contains(got, "repo") || !slices.Contains(got, "outside") {
		t.Errorf("folders to pick: %v", got)
	}
	for _, q := range []string{disk.temp, disk.temp + "/", disk.home + "/.ton618/", "/dev/"} {
		if got := pick(q); slices.Contains(got, filepath.Base(disk.temp)) || strings.HasSuffix(q, "/") && len(got) > 0 && q != disk.home+"/.ton618/" {
			t.Errorf("folders to pick at %s: %v", q, got)
		}
	}
}
