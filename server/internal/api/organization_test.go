package api

import (
	"bytes"
	"encoding/json"
	"image"
	"image/png"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/SnowingFox/ton618/server/internal/blobstore"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

func pngOf(t *testing.T, edge int) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := png.Encode(&buf, image.NewRGBA(image.Rect(0, 0, edge, edge))); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func (f *sharingFixture) upload(tok, path string, body []byte) *httptest.ResponseRecorder {
	f.t.Helper()
	return f.do(tok, "", "POST", path, map[string]any{"data": body}) // []byte is base64 in JSON
}

func (f *sharingFixture) keepsPictures() {
	f.t.Helper()
	store, err := blobstore.NewLocalFS(f.t.TempDir())
	if err != nil {
		f.t.Fatal(err)
	}
	f.srv.blobs = store
}

func got[T any](t *testing.T, rec *httptest.ResponseRecorder, status int) (out T) {
	t.Helper()
	if rec.Code != status {
		t.Fatalf("status %d, want %d: %s", rec.Code, status, rec.Body)
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	return out
}

func open(f *sharingFixture, address string) int {
	rec := httptest.NewRecorder()
	f.router.ServeHTTP(rec, httptest.NewRequest("GET", address, nil))
	return rec.Code
}

func TestOwnNameAndPictureStayAfterSignIn(t *testing.T) {
	f := newSharingFixture(t)
	f.keepsPictures()
	if u := got[protocol.User](t, f.do(f.editorTok, "", "PATCH", "/api/auth/me", map[string]any{"name": "  Ada  "}), 200); u.Name != "Ada" {
		t.Fatalf("name %q", u.Name)
	}
	for _, bad := range []string{"", "   ", strings.Repeat("x", 81)} {
		if rec := f.do(f.editorTok, "", "PATCH", "/api/auth/me", map[string]any{"name": bad}); rec.Code != 400 {
			t.Fatalf("name %q: %d", bad, rec.Code)
		}
	}
	first := got[protocol.User](t, f.upload(f.editorTok, "/api/auth/me/picture", pngOf(t, 8)), 200).AvatarURL
	if !strings.HasPrefix(first, "/api/pictures/") || open(f, first) != 200 {
		t.Fatalf("picture %q can't be opened without a sign-in", first)
	}
	second := got[protocol.User](t, f.upload(f.editorTok, "/api/auth/me/picture", pngOf(t, 9)), 200).AvatarURL
	if second == first || open(f, first) != 404 || open(f, second) != 200 {
		t.Fatalf("the old picture has to go: %q %q", first, second)
	}

	// The next sign-in brings another name and picture.
	theirs, avatar := "GitHub name", "https://example.com/a.png"
	if _, err := f.store.SyncUserProfile(f.ctx, f.editor.ID, &theirs, &avatar); err != nil {
		t.Fatal(err)
	}
	if _, err := f.store.LinkUserGitHub(f.ctx, f.editor.ID, 4711, "ada", theirs, "", avatar); err != nil {
		t.Fatal(err)
	}
	if u, _ := f.store.GetUser(f.ctx, f.editor.ID); u.Name != "Ada" || u.AvatarURL != second {
		t.Fatalf("a sign-in replaced what the person chose: %q %q", u.Name, u.AvatarURL)
	}
	// Somebody who chose nothing still gets both.
	if u, err := f.store.SyncUserProfile(f.ctx, f.viewer.ID, &theirs, &avatar); err != nil || u.Name != theirs || u.AvatarURL != avatar {
		t.Fatalf("%v %q %q", err, u.Name, u.AvatarURL)
	}
	if u := got[protocol.User](t, f.do(f.editorTok, "", "DELETE", "/api/auth/me/picture", nil), 200); u.AvatarURL != "" || open(f, second) != 404 {
		t.Fatalf("the picture is still there: %q", u.AvatarURL)
	}
}

func TestPicturesTakeOnlyImages(t *testing.T) {
	f := newSharingFixture(t)
	if rec := f.upload(f.editorTok, "/api/auth/me/picture", pngOf(t, 8)); rec.Code != 503 {
		t.Fatalf("without storage: %d", rec.Code)
	}
	f.keepsPictures()
	for name, c := range map[string]struct {
		body []byte
		want int
	}{
		"svg":           {[]byte(`<svg xmlns="http://www.w3.org/2000/svg"><script/></svg>`), 400},
		"html":          {[]byte("<html></html>"), 400},
		"empty":         {nil, 400},
		"too large":     {append(pngOf(t, 8), make([]byte, maxPictureBytes)...), 413},
		"far too large": {make([]byte, 2*maxPictureBytes), 413},
		"too wide":      {pngOf(t, maxPictureEdge+1), 400},
	} {
		if rec := f.upload(f.editorTok, "/api/auth/me/picture", c.body); rec.Code != c.want {
			t.Errorf("%s: %d, want %d: %s", name, rec.Code, c.want, rec.Body)
		}
	}
	for _, bad := range []string{"x.png", "..%2Fdrive", strings.Repeat("a", 32) + ".svg"} {
		if code := open(f, "/api/pictures/"+bad); code == 200 {
			t.Errorf("%s: %d", bad, code)
		}
	}
}

func TestOrganizationLogoAndIssuePrefix(t *testing.T) {
	f := newSharingFixture(t)
	f.keepsPictures()
	at := "/api/workspaces/" + f.teamWS.ID
	for tok, want := range map[string]int{f.editorTok: 403, f.outsideTok: 404} {
		if rec := f.upload(tok, at+"/logo", pngOf(t, 8)); rec.Code != want {
			t.Fatalf("logo: %d, want %d", rec.Code, want)
		}
		if rec := f.do(tok, "", "PATCH", at, map[string]any{"issuePrefix": "ACME"}); rec.Code != want {
			t.Fatalf("prefix: %d, want %d", rec.Code, want)
		}
	}
	logo := got[protocol.Workspace](t, f.upload(f.adminTok, at+"/logo", pngOf(t, 8)), 200).LogoURL
	if open(f, logo) != 200 {
		t.Fatalf("logo %q", logo)
	}
	mine, err := f.store.ListUserWorkspaces(f.ctx, f.editor.ID)
	if err != nil || len(mine) != 2 || mine[1].LogoURL != logo {
		t.Fatalf("a member doesn't see the logo: %v %+v", err, mine)
	}

	code := func() string {
		t.Helper()
		return got[protocol.Issue](t, f.do(f.editorTok, f.teamWS.ID, "POST", "/api/issues", map[string]any{"title": "x"}), 201).Code
	}
	if c := code(); c != "ISS-1" {
		t.Fatalf("code %q", c)
	}
	if ws := got[protocol.Workspace](t, f.do(f.adminTok, "", "PATCH", at, map[string]any{"issuePrefix": " acme "}), 200); ws.IssuePrefix != "ACME" || ws.LogoURL != logo {
		t.Fatalf("%+v", ws)
	}
	if c := code(); c != "ACME-2" {
		t.Fatalf("code %q", c)
	}
	for _, bad := range []string{"A", "1A", "TOOLONGXX", "A-B", "th", "FL", "OC"} {
		if rec := f.do(f.adminTok, "", "PATCH", at, map[string]any{"issuePrefix": bad}); rec.Code != 400 {
			t.Fatalf("prefix %q: %d", bad, rec.Code)
		}
	}
	if ws := got[protocol.Workspace](t, f.do(f.adminTok, "", "PATCH", at, map[string]any{"issuePrefix": ""}), 200); ws.IssuePrefix != "" || code() != "ISS-3" {
		t.Fatalf("back to the default: %+v", ws)
	}
	if ws := got[protocol.Workspace](t, f.do(f.adminTok, "", "DELETE", at+"/logo", nil), 200); ws.LogoURL != "" || open(f, logo) != 404 {
		t.Fatalf("%+v", ws)
	}
}

func TestDeleteOrganization(t *testing.T) {
	f := newSharingFixture(t)
	f.keepsPictures()
	id := f.teamWS.ID
	at := "/api/workspaces/" + id
	name := map[string]any{"name": f.teamWS.Name}
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := f.store.Pool().Exec(f.ctx, sql, args...); err != nil {
			t.Fatalf("%s: %v", sql, err)
		}
	}
	refused := func(why, tok string, body map[string]any, status int, code string) {
		t.Helper()
		rec := f.do(tok, "", "DELETE", at, body)
		if rec.Code != status || !strings.Contains(rec.Body.String(), `"`+code+`"`) {
			t.Fatalf("%s: %d %s, want %d %s", why, rec.Code, rec.Body, status, code)
		}
		if _, err := f.store.GetWorkspace(f.ctx, id); err != nil {
			t.Fatalf("%s: it is gone: %v", why, err)
		}
	}
	refused("an admin", f.adminTok, name, http.StatusForbidden, "forbidden")
	refused("somebody else", f.outsideTok, name, http.StatusNotFound, "not_found")
	refused("the wrong name", f.creatorTok, map[string]any{"name": "Other"}, http.StatusBadRequest, "name_mismatch")
	cli, _, _, err := f.authn.CreateSessionWithKind(f.ctx, id, f.creator.ID, "test", "cli")
	if err != nil {
		t.Fatal(err)
	}
	refused("a CLI, where an agent could be", cli, name, http.StatusForbidden, errCodePeopleOnly)

	project := protocol.Project{WorkspaceID: id, TargetID: "tgt-" + id, Name: "P", Slug: "p", Cwd: "/tmp/p"}
	if project, err = f.store.CreateProject(f.ctx, project); err != nil {
		t.Fatal(err)
	}
	th := f.thread("workspace", false)
	captain := f.thread("private", true)
	exec(`UPDATE threads SET project_id = $2 WHERE id = $1`, th.ID, project.ID)
	exec(`INSERT INTO turns (id, thread_id, status) VALUES ($1, $2, 'running')`, "tu-"+th.ID, th.ID)
	refused("an agent at work", f.creatorTok, name, http.StatusConflict, "organization_in_use")
	exec(`UPDATE turns SET status = 'completed' WHERE thread_id = $1`, th.ID)
	exec(`INSERT INTO cloud_sandboxes (id, workspace_id, state, request_id) VALUES ($1, $2, 'paused', $1)`, "sb-"+id, id)
	refused("a sandbox", f.creatorTok, name, http.StatusConflict, "organization_in_use")
	exec(`UPDATE cloud_sandboxes SET state = 'killed' WHERE id = $1`, "sb-"+id)
	exec(`UPDATE billing_accounts SET stripe_subscription_id = 'sub_1' WHERE workspace_id = $1`, id)
	refused("a paid plan", f.creatorTok, name, http.StatusConflict, "organization_in_use")
	exec(`UPDATE billing_accounts SET stripe_subscription_id = '' WHERE workspace_id = $1`, id)

	// It is the home of one member who has nothing else, and the open organization of another.
	exec(`DELETE FROM workspace_members WHERE user_id = $1 AND workspace_id <> $2`, f.viewer.ID, id)
	exec(`UPDATE users SET workspace_id = $2, default_workspace_id = $2 WHERE id = $1`, f.viewer.ID, id)
	key, err := f.store.CreateWorkspaceWithOwner(f.ctx, protocol.Workspace{Name: "Kept", Slug: "kept-" + randomHex(4), Kind: "team"}, f.admin.ID)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = f.store.Pool().Exec(f.ctx, `DELETE FROM workspaces WHERE id = $1`, key.ID) })
	kept := f.outsider.ID

	if rec := f.do(f.creatorTok, "", "DELETE", at, name); rec.Code != http.StatusNoContent {
		t.Fatalf("delete: %d %s", rec.Code, rec.Body)
	}
	for _, table := range []string{"workspaces WHERE id", "threads WHERE workspace_id", "projects WHERE workspace_id", "nodes WHERE workspace_id",
		"workspace_members WHERE workspace_id", "cloud_sandboxes WHERE workspace_id", "users WHERE workspace_id", "sessions WHERE active_workspace_id"} {
		var n int
		if err := f.store.Pool().QueryRow(f.ctx, `SELECT COUNT(*) FROM `+table+` = $1`, id).Scan(&n); err != nil || n != 0 {
			t.Errorf("%s: %d left, %v", table, n, err)
		}
	}
	if _, err := f.store.GetThread(f.ctx, captain.ID); err == nil {
		t.Error("the captain is still there")
	}
	for _, u := range []string{f.creator.ID, f.editor.ID, f.viewer.ID, f.admin.ID, kept} {
		if _, err := f.store.GetUser(f.ctx, u); err != nil {
			t.Errorf("a person lost their account: %v", err)
		}
	}
	// Everybody is still signed in, in an organization of theirs.
	for _, tok := range []string{f.creatorTok, f.editorTok, f.viewerTok, f.adminTok} {
		me := got[AuthMe](t, f.do(tok, "", "GET", "/api/auth/me", nil), 200)
		if len(me.Workspaces) == 0 || me.ActiveWorkspaceID == "" || me.ActiveWorkspaceID == id {
			t.Errorf("signed in to %q of %d", me.ActiveWorkspaceID, len(me.Workspaces))
		}
	}
	if ws, err := f.store.ListUserWorkspaces(f.ctx, f.viewer.ID); err != nil || len(ws) != 1 || ws[0].Role != "owner" || ws[0].Kind != "personal" {
		t.Errorf("who had nothing else gets one of their own: %v %+v", err, ws)
	}
}

func TestTheLastOrganizationStays(t *testing.T) {
	f := newSharingFixture(t)
	rec := f.do(f.outsideTok, "", "DELETE", "/api/workspaces/"+f.otherWS.ID, map[string]any{"name": f.otherWS.Name})
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "only organization") {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
}
