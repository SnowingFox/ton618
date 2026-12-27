package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/auth"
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
	root, err := os.MkdirTemp("/tmp", "folder-disk-") // a project can't be under /var
	if err == nil {
		t.Cleanup(func() { _ = os.RemoveAll(root) })
		root, err = filepath.EvalSymlinks(root)
	}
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
	// The folder that is stored for a project is not one of the sandbox. Older projects can have one there.
	for _, by := range []struct {
		token string
		want  int
	}{{d.viewerTok, 403}, {d.creatorTok, 400}} {
		if rec := d.do(by.token, d.teamWS.ID, http.MethodPatch, "/api/projects/"+d.owner.ProjectID, map[string]any{"targetId": tgt, "cwd": disk.outside}); rec.Code != by.want {
			t.Errorf("the project's folder: %d %s, want %d", rec.Code, rec.Body, by.want)
		}
	}
	d.sql(`UPDATE projects SET target_id = $2, cwd = $3 WHERE id = $1`, d.owner.ProjectID, tgt, disk.outside)
	checkFolders(t, d.sharingFixture, "viewer after the project moved", d.viewerTok, tgt, d.owner.ID, disk.repo, []string{disk.outside}, reads(calls))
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
	for _, p := range []string{d.outside + "/shot.png", d.outside + "/two words.png", d.outside + "/other.png", d.temp + "/shot.png", d.repo + "/ours.png"} {
		d.write(p, "picture")
	}
	say := func(kind, text string) {
		d.t.Helper()
		if _, err := f.store.Pool().Exec(f.ctx, `INSERT INTO thread_blocks (id, thread_id, kind, seq, payload) VALUES ($1, $2, $3, 1, jsonb_build_object('content', $4::text))`,
			"b-"+randomHex(8), threadID, kind, text); err != nil {
			d.t.Fatal(err)
		}
	}
	say("text", "Look: ![shot]("+d.outside+"/shot.png) and ![two](file://"+d.outside+"/two%20words.png) and ![key]("+d.temp+"/shot.png)")
	say("tool_call", d.outside+"/other.png") // what a tool printed names nothing
	news, err := f.store.CreateTurn(f.ctx, protocol.TurnRecord{ThreadID: threadID, UserMessage: "[pull request] What about " + d.outside + "/github.png?", Status: protocol.TurnStatusCompleted})
	if err == nil {
		_, err = f.store.Pool().Exec(f.ctx, `UPDATE turns SET source = '{"kind": "pull_request"}' WHERE id = $1`, news.ID)
	}
	if err != nil {
		d.t.Fatal(err)
	}
	d.write(d.outside+"/github.png", "picture")
	for p, want := range map[string]int{
		d.outside + "/shot.png": 200, d.outside + "/two words.png": 200, d.outside + "/other.png": 404, d.outside + "/github.png": 404, "ours.png": 200, d.repo + "/ours.png": 200,
		"temp.png": 404, "home.png": 404, d.repo + "/temp.png": 404, d.temp + "/shot.png": 404, "/nonexistent/a.png": 404,
	} {
		rec := f.do(token, f.teamWS.ID, http.MethodGet, "/api/threads/"+threadID+"/image?path="+url.QueryEscape(p), nil)
		if rec.Code != want || strings.Contains(rec.Body.String(), madeUp) {
			d.t.Errorf("picture %s: %d %s, want %d", p, rec.Code, rec.Body, want)
		}
	}
}

// The page asks for the changes of a thread in a sandbox like for its files (TON-506).
func TestChangesOfAThreadInASandbox(t *testing.T) {
	d := newSharedDisk(t, "https://github.com/acme/widgets.git")
	disk := newFolderDisk(t)
	tgt := db.CloudTargetID(d.teamWS.ID)
	d.sql(`UPDATE threads SET cwd = $2 WHERE id = $1`, d.owner.ID, disk.repo)
	git := folderCall{method: "GET", path: "/git"}
	d.sql(`UPDATE cloud_sandboxes SET state = 'paused' WHERE id = $1`, d.st.Row.ID)
	if status, code, _ := git.in(d.sharingFixture, d.viewerTok, tgt, d.owner.ID, disk.repo); status != http.StatusConflict || code != "sandbox_not_running" {
		t.Errorf("a paused sandbox: %d %s", status, code)
	}
	d.srv.nodeHub.RegisterEmbedded(node.NewEmbeddedLocalNode(sandbox.NodeIDFor(d.st.Row.ID), d.teamWS.ID, "", ""))
	d.sql(`UPDATE cloud_sandboxes SET state = 'running' WHERE id = $1`, d.st.Row.ID)
	disk.write(disk.repo+"/main.txt", "fine\nmore\n")
	disk.write(disk.repo+"/说明.md", "new\n")
	var st protocol.GitStatusAndDiff
	d.get(d.viewerTok, "/api/targets/"+tgt+"/git?threadId="+d.owner.ID+"&cwd="+url.QueryEscape(disk.repo), &st)
	has := func(p string) bool {
		return slices.ContainsFunc(st.Files, func(f protocol.GitFileChange) bool { return f.Path == p })
	}
	if !st.IsRepo || !has("main.txt") || !has("说明.md") {
		t.Errorf("changes: %+v", st.Files)
	}

	// The captain's Drive in the sandbox is for those who can open the captain.
	disk.write(disk.repo+"/.drive/plan.md", "fine\n")
	plan := folderCall{method: "GET", path: "/file?path=" + url.QueryEscape(".drive/plan.md")}
	files := folderCall{method: "GET", path: "/files"}
	for _, visibility := range []string{"workspace", "private"} {
		d.sql(`UPDATE threads SET visibility = $2 WHERE id = $1`, d.owner.CaptainID, visibility)
		status, _, _ := plan.in(d.sharingFixture, d.viewerTok, tgt, d.owner.ID, disk.repo)
		_, _, list := files.in(d.sharingFixture, d.viewerTok, tgt, d.owner.ID, disk.repo)
		if open := visibility == "workspace"; (status == http.StatusOK) != open || strings.Contains(list, "plan.md") != open || !strings.Contains(list, "main.txt") {
			t.Errorf("Drive of a %s captain: %d %s", visibility, status, list)
		}
	}
}

func TestProjectFoldersFollowTheSameRule(t *testing.T) {
	f := newSharingFixture(t)
	disk := newFolderDisk(t)
	tgt := "tgt-" + f.teamWS.ID
	f.srv.nodeHub.RegisterEmbedded(node.NewEmbeddedLocalNode("node-"+f.teamWS.ID, f.teamWS.ID, "", ""))
	if _, err := f.store.CreateTarget(f.ctx, protocol.ExecutionTarget{ID: "tgt2-" + f.teamWS.ID, WorkspaceID: f.teamWS.ID, NodeID: "node-" + f.teamWS.ID, Name: "Second", Kind: protocol.TargetKindLocal, Status: protocol.TargetStatusOnline}); err != nil {
		t.Fatal(err)
	}
	proj, err := f.store.CreateProject(f.ctx, protocol.Project{WorkspaceID: f.teamWS.ID, Name: "Repo", TargetID: tgt, Cwd: disk.repo, CreatedByUserID: f.editor.ID,
		RepoURL: "https://github.com/acme/widgets.git"})
	if err != nil {
		t.Fatal(err)
	}
	plain := filepath.Dir(disk.repo) + "/plain"
	disk.write(plain+"/a.txt", "x")
	move := func(token, folder string) (int, string) {
		rec := f.do(token, f.teamWS.ID, http.MethodPatch, "/api/projects/"+proj.ID, map[string]any{"cwd": folder})
		return rec.Code, codeOf(rec)
	}
	for _, tc := range []struct {
		who, token, folder string
		status             int
		code               string
	}{
		{"another member", f.viewerTok, disk.outside, 403, "forbidden"},
		{"another member", f.viewerTok, disk.repo, 200, ""}, // it is there already
		{"owner", f.editorTok, plain, 400, "not_a_git_repo"},
		{"owner", f.editorTok, disk.home + "/.ton618", 422, "unsafe_path"},
		{"owner", f.editorTok, disk.temp, 422, "unsafe_path"},
		{"owner", f.editorTok, disk.repo + "/linked", 200, ""}, // a repository, which a new project could use too
		{"admin", f.adminTok, plain, 200, ""},
		{"owner", f.editorTok, disk.repo, 200, ""},
	} {
		if status, code := move(tc.token, tc.folder); status != tc.status || code != tc.code {
			t.Errorf("%s moves the project to %s: %d %s, want %d %s", tc.who, tc.folder, status, code, tc.status, tc.code)
		}
	}
	patch := func(token string, change map[string]any) (int, string) {
		rec := f.do(token, f.teamWS.ID, http.MethodPatch, "/api/projects/"+proj.ID, change)
		return rec.Code, codeOf(rec)
	}
	for _, step := range []struct {
		name, token string
		change      map[string]any
		status      int
	}{
		{"a folder with no computer", f.editorTok, map[string]any{"targetId": "", "cwd": plain}, 400},
		{"a folder in the cloud", f.adminTok, map[string]any{"targetId": "cloud", "cwd": plain}, 400},
		{"another member, to the cloud", f.viewerTok, map[string]any{"targetId": "cloud"}, 200},
		{"a folder of a project without a computer", f.editorTok, map[string]any{"cwd": plain}, 400},
		{"another member, back to the computer", f.viewerTok, map[string]any{"targetId": tgt}, 403},
		{"owner, back to the computer with another folder", f.editorTok, map[string]any{"targetId": tgt, "cwd": plain}, 400},
		{"owner, back to the computer", f.editorTok, map[string]any{"targetId": tgt}, 200},
	} {
		if status, code := patch(step.token, step.change); status != step.status {
			t.Errorf("%s: %d %s, want %d", step.name, status, code, step.status)
		}
	}
	if now, err := f.store.GetProject(f.ctx, proj.ID); err != nil || now.TargetID != tgt || now.Cwd != disk.repo {
		t.Errorf("the project is on %q in %q, %v", now.TargetID, now.Cwd, err)
	}
	for folder, want := range map[string]int{disk.temp: 422, disk.home + "/.ton618/claude": 422, plain: 200} {
		rec := f.do(f.adminTok, f.teamWS.ID, http.MethodPost, "/api/projects/"+proj.ID+"/locations", map[string]any{"targetId": "tgt2-" + f.teamWS.ID, "path": folder})
		if rec.Code != want {
			t.Errorf("a place of the project at %s: %d %s, want %d", folder, rec.Code, rec.Body, want)
		}
	}

	// The overview and the skills show no file that a link in the repository leads to.
	overview := func() (out protocol.ProjectOverview) {
		t.Helper()
		rec := f.do(f.viewerTok, f.teamWS.ID, http.MethodGet, "/api/projects/"+proj.ID+"/overview", nil)
		if err := json.Unmarshal(rec.Body.Bytes(), &out); rec.Code != http.StatusOK || err != nil {
			t.Fatalf("overview: %d %s", rec.Code, rec.Body)
		}
		return out
	}
	if err := os.Symlink(disk.outside+"/env", disk.repo+"/README.md"); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(disk.outside+"/.claude/skills/"+madeUp, disk.repo+"/.claude/skills/linked"); err != nil {
		t.Fatal(err)
	}
	if got := overview(); !got.IsGitRepo || got.ReadmePath != "" || got.ReadmeContent != "" {
		t.Errorf("a README that is a link: %+v", got)
	}
	skills := folderCall{method: "GET", path: "/skills?harness=claude-code"}
	if _, _, body := skills.in(f, f.viewerTok, tgt, "", disk.repo); strings.Contains(body, madeUp) || !strings.Contains(body, `"ours"`) {
		t.Errorf("skills: %s", body)
	}
	disk.write(disk.repo+"/README.txt", "# Fine\n")
	if got := overview(); !strings.Contains(got.ReadmeContent, "# Fine") {
		t.Errorf("the next README: %+v", got)
	}
}

// Only the settings of a folder that the caller may use are looked at.
func TestBypassSettingsOfAFolder(t *testing.T) {
	f := newSharingFixture(t)
	disk := newFolderDisk(t)
	t.Setenv("CLAUDE_CONFIG_DIR", disk.home+"/claude-config")
	tgt := "tgt-" + f.teamWS.ID
	f.srv.nodeHub.RegisterEmbedded(node.NewEmbeddedLocalNode("node-"+f.teamWS.ID, f.teamWS.ID, "", ""))
	th := f.thread("workspace", false)
	if _, err := f.store.Pool().Exec(f.ctx, `UPDATE threads SET cwd = $2 WHERE id = $1`, th.ID, disk.repo); err != nil {
		t.Fatal(err)
	}
	for _, dir := range []string{disk.repo, disk.outside} {
		disk.write(dir+"/.claude/settings.json", `{"permissions":{"disableBypassPermissionsMode":"disable"}}`)
	}
	for folder, blocked := range map[string]bool{disk.repo: true, disk.outside: false, disk.temp: false, "": false} {
		rec := f.do(f.editorTok, f.teamWS.ID, http.MethodPost, "/api/targets/"+tgt+"/enable-bypass-permissions", map[string]any{"cwd": folder})
		var res protocol.EnableBypassPermissionsResult
		if err := json.Unmarshal(rec.Body.Bytes(), &res); rec.Code != http.StatusOK || err != nil {
			t.Fatalf("%s: %d %s", folder, rec.Code, rec.Body)
		}
		if res.StillBlockedBy == "managed" {
			t.Skip("this computer's own settings forbid it")
		}
		if (res.StillBlockedBy == "project") != blocked || res.Enabled == blocked {
			t.Errorf("in %q: %+v, blocked by the project %v", folder, res, blocked)
		}
	}
}

// The name and the folder of a project say nothing about where a thread works in its sandbox.
func TestAProjectOpensNoFolderInASandbox(t *testing.T) {
	d := newSharedDisk(t, "https://github.com/acme/widgets.git")
	tgt, err := d.store.GetTarget(d.ctx, db.CloudTargetID(d.teamWS.ID))
	if err != nil {
		t.Fatal(err)
	}
	folders := func(set string, args ...any) []string {
		t.Helper()
		d.sql(set, append([]any{d.owner.ID}, args...)...)
		th, err := d.store.GetThread(d.ctx, d.owner.ID)
		if err != nil {
			t.Fatal(err)
		}
		out, err := d.srv.foldersOfThread(d.ctx, th, tgt)
		if err != nil {
			t.Fatal(err)
		}
		return slices.DeleteFunc(out, func(f string) bool { return f == "" })
	}
	for _, change := range []map[string]any{{}, {"name": "scratch"}, {"targetId": tgt.ID}, {"cwd": "/workspace/other"}} {
		if folder, stored := change["cwd"]; stored { // as an older server stored it
			d.sql(`UPDATE projects SET cwd = $2 WHERE id = $1`, d.owner.ProjectID, folder)
		} else if rec := d.do(d.creatorTok, d.teamWS.ID, http.MethodPatch, "/api/projects/"+d.owner.ProjectID, change); rec.Code != http.StatusOK {
			t.Fatalf("change %v: %d %s", change, rec.Code, rec.Body)
		}
		if got := folders(`UPDATE threads SET worktree_path = '/home/node/wt', cwd = '/workspace/widgets' WHERE id = $1`); !slices.Equal(got, []string{"/home/node/wt", "/workspace/widgets"}) {
			t.Errorf("after %v: %v", change, got)
		}
		if got := folders(`UPDATE threads SET worktree_path = '', cwd = '' WHERE id = $1`); !slices.Equal(got, []string{protocol.MachineWorkspaceRoot}) {
			t.Errorf("a thread without a folder after %v: %v", change, got)
		}
		// On a cloud machine there can be other people's work beside it.
		th, err := d.store.GetThread(d.ctx, d.owner.ID)
		if err != nil {
			t.Fatal(err)
		}
		machine := protocol.ExecutionTarget{ID: "tgt-machine", WorkspaceID: d.teamWS.ID, Kind: protocol.TargetKindDocker, MachineID: "m1", DefaultCwd: protocol.MachineWorkspaceRoot}
		if got, err := d.srv.foldersOfThread(d.ctx, th, machine); err != nil || firstNonEmptyString(got...) != "" {
			t.Errorf("a thread without a folder on a machine after %v: %v, %v", change, got, err)
		}
		ctx := auth.WithPrincipal(d.ctx, auth.Principal{Kind: auth.PrincipalUser, UserID: d.viewer.ID, WorkspaceID: d.teamWS.ID, Role: auth.RoleMember})
		if got, err := d.srv.usableFolders(httptest.NewRequest(http.MethodGet, "/", nil).WithContext(ctx), machine, machine.DefaultCwd); err != nil || got.Anywhere || firstNonEmptyString(got.Folders...) != "" {
			t.Errorf("a machine without a thread after %v: %+v, %v", change, got, err)
		}
	}
}

// What a repository links to, or how Git writes a name, gives nobody a private file.
func TestLinksAndNamesOpenNothing(t *testing.T) {
	f := newSharingFixture(t)
	disk := newFolderDisk(t)
	tgt := "tgt-" + f.teamWS.ID
	f.srv.nodeHub.RegisterEmbedded(node.NewEmbeddedLocalNode("node-"+f.teamWS.ID, f.teamWS.ID, "", ""))
	th := f.thread("workspace", false)
	proj, err := f.store.CreateProject(f.ctx, protocol.Project{WorkspaceID: f.teamWS.ID, Name: "Repo", TargetID: tgt, Cwd: disk.repo, CreatedByUserID: f.creator.ID})
	if err != nil {
		t.Fatal(err)
	}
	set := func(q string, args ...any) {
		t.Helper()
		if _, err := f.store.Pool().Exec(f.ctx, q, args...); err != nil {
			t.Fatal(err)
		}
	}
	project := func(what string) string {
		t.Helper()
		rec := f.do(f.viewerTok, f.teamWS.ID, http.MethodGet, "/api/projects/"+proj.ID+what, nil)
		if rec.Code != http.StatusOK {
			t.Errorf("%s: %d %s", what, rec.Code, rec.Body)
		}
		return rec.Body.String()
	}
	set(`UPDATE threads SET cwd = $2 WHERE id = $1`, th.ID, disk.repo)
	for at, to := range map[string]string{
		"README.md": disk.home + "/.ton618/env", ".claude/skills/a/SKILL.md": disk.home + "/.ton618/env", ".claude/skills/c": disk.outside + "/.claude/skills/" + madeUp,
		".claude/commands/b.md": disk.temp + "/mcp.json", ".claude/commands/d.md": disk.outside + "/env",
	} {
		if err := os.MkdirAll(filepath.Dir(disk.repo+"/"+at), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(to, disk.repo+"/"+at); err != nil {
			t.Fatal(err)
		}
	}
	skills := folderCall{method: "GET", path: "/skills?harness=claude-code"}
	if _, _, body := skills.in(f, f.viewerTok, tgt, th.ID, disk.repo); strings.Contains(body, madeUp) || !strings.Contains(body, `"ours"`) {
		t.Errorf("skills: %s", body)
	}
	if body := project("/overview"); strings.Contains(body, madeUp+`"`) || strings.Contains(body, "KEY=") || strings.Contains(body, "readmePath") {
		t.Errorf("a README that is a link: %s", body)
	}
	disk.write(disk.repo+"/README.txt", "# Fine\n")
	if body := project("/overview"); !strings.Contains(body, "# Fine") {
		t.Errorf("the project's own README: %s", body)
	}

	// A repository around the home folder.
	set(`UPDATE threads SET cwd = $2 WHERE id = $1`, th.ID, disk.home)
	set(`UPDATE projects SET cwd = $2 WHERE id = $1`, proj.ID, disk.home)
	names := []string{".ssh/config", ".ssh/schl\u00fcssel", `.ssh/a "b"`, "notes.txt"}
	for _, n := range names {
		disk.write(disk.home+"/"+n, "old\n")
	}
	isolatedGit(t, disk.home, "init", "-q", "-b", "main")
	isolatedGit(t, disk.home, "add", "-f", ".ssh", "notes.txt")
	isolatedGit(t, disk.home, "commit", "-q", "-m", "one")
	for _, n := range names {
		disk.write(disk.home+"/"+n, "changed-"+madeUp+"\n")
	}
	disk.write(disk.home+"/notes.txt", "changed\n")
	git := folderCall{method: "GET", path: "/git"}
	for _, setting := range []string{"", "diff.mnemonicPrefix", "diff.noprefix", "diff.relative"} {
		if setting != "" {
			isolatedGit(t, disk.home, "config", setting, "true")
		}
		status, _, body := git.in(f, f.viewerTok, tgt, th.ID, disk.home)
		if status != http.StatusOK || strings.Contains(body, madeUp) || strings.Contains(body, ".ssh") || !strings.Contains(body, "notes.txt") {
			t.Errorf("changes with %q: %d %s", setting, status, body)
		}
	}
	if body := project("/files"); strings.Contains(body, ".ssh") || strings.Contains(body, "/env") || !strings.Contains(body, "notes.txt") {
		t.Errorf("files of the project: %s", body)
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

// A project that moved to the cloud can still have the folder of its computer. On another computer the same path is somebody
// else's folder (TON-509).
func TestAProjectInTheCloudOpensNoFolderOnAComputer(t *testing.T) {
	f := newSharingFixture(t)
	disk := newFolderDisk(t)
	node1, node2 := "node-"+f.teamWS.ID, "node2-"+f.teamWS.ID
	f.srv.nodeHub.RegisterEmbedded(node.NewEmbeddedLocalNode(node1, f.teamWS.ID, "", ""))
	if _, err := f.store.UpsertNode(f.ctx, protocol.NodeInfo{ID: node2, WorkspaceID: f.teamWS.ID, Name: "Second", Kind: "daemon", Access: "shared", Status: protocol.NodeStatusOnline}); err != nil {
		t.Fatal(err)
	}
	f.srv.nodeHub.RegisterEmbedded(node.NewEmbeddedLocalNode(node2, f.teamWS.ID, "", ""))
	second, err := f.store.CreateTarget(f.ctx, protocol.ExecutionTarget{ID: "tgt2-" + f.teamWS.ID, WorkspaceID: f.teamWS.ID, NodeID: node2, Name: "Second", Kind: protocol.TargetKindLocal, Status: protocol.TargetStatusOnline})
	if err != nil {
		t.Fatal(err)
	}
	proj, err := f.store.CreateProject(f.ctx, protocol.Project{WorkspaceID: f.teamWS.ID, Name: "Repo", TargetID: "tgt-" + f.teamWS.ID, Cwd: disk.repo, CreatedByUserID: f.editor.ID, RepoURL: "https://github.com/acme/widgets.git"})
	if err != nil {
		t.Fatal(err)
	}
	th, err := f.store.CreateThread(f.ctx, protocol.Thread{WorkspaceID: f.teamWS.ID, ProjectID: proj.ID, TargetID: second.ID, Title: "t", Harness: protocol.HarnessClaudeCode, Visibility: "workspace", CreatedByUserID: f.editor.ID})
	if err != nil {
		t.Fatal(err)
	}
	read := func(when string) {
		t.Helper()
		if status, _, body := (folderCall{method: "GET", path: "/file?path=main.txt"}).in(f, f.viewerTok, second.ID, th.ID, disk.repo); status != http.StatusNotFound {
			t.Errorf("%s: %d %s", when, status, body)
		}
	}
	read("while the project is on the first computer")
	if rec := f.do(f.viewerTok, f.teamWS.ID, http.MethodPatch, "/api/projects/"+proj.ID, map[string]any{"targetId": "cloud"}); rec.Code != http.StatusOK {
		t.Fatalf("to the cloud: %d %s", rec.Code, rec.Body)
	}
	read("after it moved to the cloud")
}

// A thread that worked in the project's folder keeps it when the project moves to the cloud. That opens the folder to nobody
// who only sees the project (TON-509).
func TestAThreadKeepsItsFolderWhenTheProjectMovesToTheCloud(t *testing.T) {
	f := newSharingFixture(t)
	disk := newFolderDisk(t)
	f.srv.nodeHub.RegisterEmbedded(node.NewEmbeddedLocalNode("node-"+f.teamWS.ID, f.teamWS.ID, "", ""))
	tgt, err := f.store.GetTarget(f.ctx, "tgt-"+f.teamWS.ID)
	if err != nil {
		t.Fatal(err)
	}
	proj, err := f.store.CreateProject(f.ctx, protocol.Project{WorkspaceID: f.teamWS.ID, Name: "Repo", TargetID: tgt.ID, Cwd: disk.repo, CreatedByUserID: f.editor.ID, RepoURL: "https://github.com/acme/widgets.git"})
	if err != nil {
		t.Fatal(err)
	}
	thread := func(worked bool) protocol.Thread {
		t.Helper()
		th, err := f.store.CreateThread(f.ctx, protocol.Thread{WorkspaceID: f.teamWS.ID, ProjectID: proj.ID, TargetID: tgt.ID, Title: "t", Harness: protocol.HarnessClaudeCode, Visibility: "private", CreatedByUserID: f.editor.ID})
		if err != nil {
			t.Fatal(err)
		}
		if worked {
			if err := f.store.PutThreadSessionOrigin(f.ctx, th.ID, protocol.SessionOrigin{Harness: th.Harness, SessionID: "s", TargetID: tgt.ID, Cwd: disk.repo}); err != nil {
				t.Fatal(err)
			}
		}
		return th
	}
	old, fresh := thread(true), thread(false)
	if rec := f.do(f.viewerTok, f.teamWS.ID, http.MethodPatch, "/api/projects/"+proj.ID, map[string]any{"targetId": "cloud"}); rec.Code != http.StatusOK {
		t.Fatalf("to the cloud: %d %s", rec.Code, rec.Body)
	}
	for _, c := range []struct {
		name, token, thread string
		want                int
	}{
		{"its person, in the thread that worked there", f.editorTok, old.ID, http.StatusOK},
		{"its person, in a thread that never did", f.editorTok, fresh.ID, http.StatusNotFound},
		{"somebody who only sees the project", f.viewerTok, "", http.StatusNotFound},
		{"the same, with the thread's id", f.viewerTok, old.ID, http.StatusNotFound},
	} {
		if status, _, body := (folderCall{method: "GET", path: "/file?path=main.txt"}).in(f, c.token, tgt.ID, c.thread, disk.repo); status != c.want {
			t.Errorf("%s: %d %s, want %d", c.name, status, body, c.want)
		}
	}
}

// The folder that a project gets on another computer opens nothing on the one it leaves (TON-509).
func TestAPathOnAnotherComputerOpensNothingHere(t *testing.T) {
	f := newSharingFixture(t)
	disk := newFolderDisk(t)
	f.srv.nodeHub.RegisterEmbedded(node.NewEmbeddedLocalNode("node-"+f.teamWS.ID, f.teamWS.ID, "", ""))
	tgt := "tgt-" + f.teamWS.ID
	for name, c := range map[string]struct{ names, path string }{
		"a folder above":                        {"", filepath.Dir(disk.repo)},
		"the whole disk":                        {"", "/"},
		"the whole disk, it names its folder":   {disk.repo, "/"},
		"the whole disk, it names another file": {disk.repo + "/sub", "/"},
	} {
		proj, err := f.store.CreateProject(f.ctx, protocol.Project{WorkspaceID: f.teamWS.ID, Name: "Repo", Cwd: c.path, CreatedByUserID: f.viewer.ID, RepoURL: "https://github.com/acme/widgets.git"})
		if err != nil {
			t.Fatal(err)
		}
		th, err := f.store.CreateThread(f.ctx, protocol.Thread{WorkspaceID: f.teamWS.ID, ProjectID: proj.ID, TargetID: tgt, Cwd: c.names, Title: "t", Harness: protocol.HarnessClaudeCode, Visibility: "workspace", CreatedByUserID: f.editor.ID})
		if err != nil {
			t.Fatal(err)
		}
		if err := f.store.PutThreadSessionOrigin(f.ctx, th.ID, protocol.SessionOrigin{Harness: th.Harness, SessionID: "s", TargetID: tgt, Cwd: disk.repo}); err != nil {
			t.Fatal(err)
		}
		if status, _, body := (folderCall{method: "GET", path: "/file?path=env"}).in(f, f.viewerTok, tgt, th.ID, disk.outside); status != http.StatusNotFound || strings.Contains(body, madeUp) {
			t.Errorf("%s: a file outside of the project: %d %s", name, status, body)
		}
	}
}

// The lists of pull requests look into a project's folder only for a thread that works there (TON-509).
func TestTheStoredFolderOfAProjectInTheCloud(t *testing.T) {
	f := newSharingFixture(t)
	proj, err := f.store.CreateProject(f.ctx, protocol.Project{WorkspaceID: f.teamWS.ID, Name: "Repo", Cwd: "/Users/ada/web", CreatedByUserID: f.editor.ID, RepoURL: "https://github.com/acme/widgets.git"})
	if err != nil {
		t.Fatal(err)
	}
	tgt := "tgt-" + f.teamWS.ID
	for name, c := range map[string]struct {
		worked string
		want   string
	}{"a thread that worked there": {"/Users/ada/web", "/Users/ada/web"}, "one that worked below it": {"/Users/ada/web/sub", ""}, "every other one": {}} {
		th, err := f.store.CreateThread(f.ctx, protocol.Thread{WorkspaceID: f.teamWS.ID, ProjectID: proj.ID, TargetID: tgt, Title: "t", Branch: "feat/x", Harness: protocol.HarnessClaudeCode, CreatedByUserID: f.editor.ID})
		if err != nil {
			t.Fatal(err)
		}
		if c.worked != "" {
			if err := f.store.PutThreadSessionOrigin(f.ctx, th.ID, protocol.SessionOrigin{Harness: th.Harness, SessionID: "s", TargetID: tgt, Cwd: c.worked}); err != nil {
				t.Fatal(err)
			}
		}
		if got := f.srv.projectFolderFor(f.ctx, th, proj); got != c.want {
			t.Errorf("%s: %q, want %q", name, got, c.want)
		}
		f.srv.storePRCache(tgt+"\x00/Users/ada/web", "acme/widgets", []protocol.PullRequestInfo{{Number: 7, HeadBranch: "feat/x", State: "open"}}, time.Minute)
		if pr := f.srv.cachedBranchPR(f.ctx, th); (pr != nil) != (c.want != "") {
			t.Errorf("%s shows %+v", name, pr)
		}
	}
}
