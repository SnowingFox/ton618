package api

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/config"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/harness"
	"github.com/SnowingFox/ton618/server/internal/kv"
	"github.com/SnowingFox/ton618/server/internal/node"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/realtime"
	"github.com/SnowingFox/ton618/server/internal/telemetry"
	"github.com/SnowingFox/ton618/server/internal/turn"
)

// sharingFixture is a team workspace with a creator, an editor, a viewer (plain member), a
// workspace admin, a user of another workspace, and one thread per test case.
type sharingFixture struct {
	t      *testing.T
	ctx    context.Context
	store  *db.DB
	srv    *Server
	router http.Handler
	authn  *auth.Service

	teamWS, otherWS                                        protocol.Workspace
	creator, editor, viewer, admin, outsider               protocol.User
	creatorTok, editorTok, viewerTok, adminTok, outsideTok string
}

func newSharingFixture(t *testing.T) *sharingFixture {
	t.Helper()
	store := openAPITestDB(t)
	ctx := context.Background()
	f := &sharingFixture{t: t, ctx: ctx, store: store}

	tag := randomHex(4)
	mkUser := func(name string) (protocol.User, protocol.Workspace) {
		email := strings.ToLower(name) + "-" + tag + "@example.com"
		u, ws, err := store.ProvisionUserWithPersonalWorkspace(ctx, db.ProvisionUserInput{
			Email: email, Name: name, EmailVerified: true, Provider: "email", ProviderUserID: email,
		})
		if err != nil {
			t.Fatalf("provision %s: %v", name, err)
		}
		return u, ws
	}
	var personal []string
	var ws protocol.Workspace
	f.creator, ws = mkUser("Creator")
	personal = append(personal, ws.ID)
	f.editor, ws = mkUser("Editor")
	personal = append(personal, ws.ID)
	f.viewer, ws = mkUser("Viewer")
	personal = append(personal, ws.ID)
	f.admin, ws = mkUser("Admin")
	personal = append(personal, ws.ID)
	f.outsider, f.otherWS = mkUser("Outsider")

	team, err := store.CreateWorkspaceWithOwner(ctx, protocol.Workspace{
		Name: "Sharing Team " + tag, Slug: db.MakeWorkspaceSlug("sharing-" + tag), Kind: "team",
		DefaultThreadVisibility: "workspace", AllowPrivateThreads: true,
	}, f.creator.ID)
	if err != nil {
		t.Fatalf("create team: %v", err)
	}
	f.teamWS = team
	for uid, role := range map[string]string{f.editor.ID: "member", f.viewer.ID: "member", f.admin.ID: "admin"} {
		if err := store.AddWorkspaceMember(ctx, team.ID, uid, role); err != nil {
			t.Fatalf("add member: %v", err)
		}
	}
	t.Cleanup(func() {
		c := context.Background()
		_, _ = store.Pool().Exec(c, `DELETE FROM workspaces WHERE id = ANY($1)`, append(personal, team.ID, f.otherWS.ID))
		_, _ = store.Pool().Exec(c, `DELETE FROM users WHERE id = ANY($1)`,
			[]string{f.creator.ID, f.editor.ID, f.viewer.ID, f.admin.ID, f.outsider.ID})
	})
	for _, wsID := range []string{team.ID, f.otherWS.ID} {
		nodeID := "node-" + wsID
		_, _ = store.UpsertNode(ctx, protocol.NodeInfo{ID: nodeID, WorkspaceID: wsID, Name: "Node", Kind: "daemon", Access: "shared", Status: protocol.NodeStatusOnline})
		_, _ = store.CreateTarget(ctx, protocol.ExecutionTarget{ID: "tgt-" + wsID, WorkspaceID: wsID, NodeID: nodeID, Name: "Target", Kind: protocol.TargetKindLocal, Status: protocol.TargetStatusOnline})
	}

	cfg := config.Load()
	cfg.AuthMode = "jwt"
	kvMem := kv.NewMemory()
	f.authn = auth.NewService(store, kvMem, cfg, auth.Options{})
	f.authn.SetSessionStore(store)
	hub := node.NewNodeHub(team.ID, nil)
	coord := turn.NewCoordinator(store, hub, harness.NewRegistry(nil), nil, nil)
	f.srv = NewServer(Dependencies{
		Config: cfg, DB: store, Auth: f.authn, KV: kvMem, NodeHub: hub, Coordinator: coord,
		RealtimeHub: realtime.NewHub(store),
	})
	f.router = f.srv.Router()

	session := func(u protocol.User, ws string) string {
		tok, _, _, err := f.authn.CreateSessionWithKind(ctx, ws, u.ID, "test", "desktop")
		if err != nil {
			t.Fatalf("session: %v", err)
		}
		return tok
	}
	f.creatorTok = session(f.creator, team.ID)
	f.editorTok = session(f.editor, team.ID)
	f.viewerTok = session(f.viewer, team.ID)
	f.adminTok = session(f.admin, team.ID)
	f.outsideTok = session(f.outsider, f.otherWS.ID)
	return f
}

func (f *sharingFixture) do(tok, ws, method, path string, body any) *httptest.ResponseRecorder {
	f.t.Helper()
	var buf bytes.Buffer
	if body != nil {
		_ = json.NewEncoder(&buf).Encode(body)
	}
	req := httptest.NewRequest(method, path, &buf)
	req.Header.Set("Authorization", "Bearer "+tok)
	if ws != "" {
		req.Header.Set(WorkspaceHeader, ws)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	rec := httptest.NewRecorder()
	f.router.ServeHTTP(rec, req)
	return rec
}

// thread creates a thread owned by the creator with one finished turn, shared with the editor.
func (f *sharingFixture) thread(visibility string, captain bool) protocol.Thread {
	f.t.Helper()
	th, err := f.store.CreateThread(f.ctx, protocol.Thread{
		WorkspaceID: f.teamWS.ID, TargetID: "tgt-" + f.teamWS.ID, CreatedByUserID: f.creator.ID,
		Visibility: visibility, EditorUserIDs: []string{f.editor.ID}, Title: "Shared " + visibility,
		Harness: protocol.HarnessClaudeCode, Status: protocol.ThreadStatusIdle, IsCaptain: captain,
	})
	if err != nil {
		f.t.Fatalf("create thread: %v", err)
	}
	return th
}

func codeOf(rec *httptest.ResponseRecorder) string {
	var body struct {
		Code string `json:"code"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &body)
	return body.Code
}

// TestThreadSharingWriteMatrix (TON-116): every mutating thread route, for each kind of caller.
// The creator and editors pass the authorization gate (whatever the handler answers next);
// workspace viewers get 403 read_only; non-members and other workspaces get 404. Deleting and
// changing sharing are for the creator (and workspace owners/admins), not editors.
func TestThreadSharingWriteMatrix(t *testing.T) {
	f := newSharingFixture(t)
	_, f.srv.github, _ = stubGitHub(t, f.store, telemetry.NoopSink{}, true) // for "pr create"

	type route struct {
		name, method, path string
		body               any
	}
	routes := func(id string) []route {
		return []route{
			{"send", "POST", "/api/threads/" + id + "/turns", map[string]any{"message": "hi"}},
			{"steer", "POST", "/api/threads/" + id + "/steer", map[string]any{"text": "hi"}},
			{"cancel", "POST", "/api/threads/" + id + "/cancel", nil},
			{"cancel steer", "DELETE", "/api/threads/" + id + "/steers/st-x", nil},
			{"retry checkout", "POST", "/api/threads/" + id + "/checkout/retry", nil},
			{"get the code", "POST", "/api/threads/" + id + "/checkout/code", nil},
			{"edit turn", "POST", "/api/threads/" + id + "/turns/tu-x/edit", map[string]any{"message": "x"}},
			{"retry turn", "POST", "/api/threads/" + id + "/turns/tu-x/retry", nil},
			{"rewind", "POST", "/api/threads/" + id + "/turns/tu-x/rewind", map[string]any{}},
			{"btw ask", "POST", "/api/threads/" + id + "/btw", map[string]any{"question": "?"}},
			{"btw clear", "DELETE", "/api/threads/" + id + "/btw", nil},
			{"btw delete", "DELETE", "/api/threads/" + id + "/btw/b-x", nil},
			{"compact", "POST", "/api/threads/" + id + "/compact", nil},
			{"plan decide", "POST", "/api/threads/" + id + "/plans/p-x/decide", map[string]any{"decision": "approve"}},
			{"approval decide", "POST", "/api/threads/" + id + "/approvals/a-x/decide", map[string]any{"decision": "allow"}},
			{"question answer", "POST", "/api/threads/" + id + "/questions/q-x/answer", map[string]any{"skipped": true}},
			{"task stop", "POST", "/api/threads/" + id + "/tasks/t-x/stop", nil},
			{"task resume", "POST", "/api/threads/" + id + "/tasks/t-x/resume", map[string]any{"message": "go"}},
			{"worktree", "POST", "/api/threads/" + id + "/worktree", map[string]any{"branch": ""}},
			{"rename", "PATCH", "/api/threads/" + id, map[string]any{"title": "Renamed"}},
			{"model", "PATCH", "/api/threads/" + id, map[string]any{"modelKey": "m", "effort": "low"}},
			{"pin", "PATCH", "/api/threads/" + id, map[string]any{"pinned": true}},
			{"target", "PATCH", "/api/threads/" + id, map[string]any{"targetId": "tgt-" + f.teamWS.ID}},
			{"pr create", "POST", "/api/github/pulls", map[string]any{"threadId": id, "repo": "o/r", "head": "h", "base": "main", "title": "t"}},
		}
	}

	type caller struct {
		name, tok, ws string
		// want is the expected outcome of each write: "ok" (authorized: anything but
		// 403 read_only/404 not_found), "read_only" or "not_found".
		want map[string]string // visibility -> outcome
	}
	callers := []caller{
		{"creator", f.creatorTok, f.teamWS.ID, map[string]string{"workspace": "ok", "private": "ok"}},
		{"editor", f.editorTok, f.teamWS.ID, map[string]string{"workspace": "ok", "private": "ok"}},
		{"viewer (member)", f.viewerTok, f.teamWS.ID, map[string]string{"workspace": "read_only", "private": "not_found"}},
		{"workspace admin", f.adminTok, f.teamWS.ID, map[string]string{"workspace": "read_only", "private": "not_found"}},
		{"non-member (header)", f.outsideTok, f.teamWS.ID, map[string]string{"workspace": "not_found", "private": "not_found"}},
		{"other workspace", f.outsideTok, f.otherWS.ID, map[string]string{"workspace": "not_found", "private": "not_found"}},
	}

	for _, vis := range []string{"workspace", "private"} {
		for _, c := range callers {
			for _, rt := range routes("ID") {
				th := f.thread(vis, false) // fresh per case: renames, pins etc. never leak
				path := strings.Replace(rt.path, "ID", th.ID, 1)
				var body any = rt.body
				if m, ok := rt.body.(map[string]any); ok && m["threadId"] == "ID" {
					cp := map[string]any{}
					for k, v := range m {
						cp[k] = v
					}
					cp["threadId"] = th.ID
					body = cp
				}
				rec := f.do(c.tok, c.ws, rt.method, path, body)
				got := codeOf(rec)
				want := c.want[vis]
				switch want {
				case "ok":
					if rec.Code == http.StatusNotFound && got == "not_found" && strings.Contains(rec.Body.String(), "thread not found") ||
						got == "read_only" || got == "owner_only" {
						t.Errorf("%s / %s / %s: want authorized, got %d %s", vis, c.name, rt.name, rec.Code, rec.Body)
					}
				case "read_only":
					if rec.Code != http.StatusForbidden || got != "read_only" {
						t.Errorf("%s / %s / %s: want 403 read_only, got %d %s", vis, c.name, rt.name, rec.Code, rec.Body)
					}
				case "not_found":
					if rec.Code != http.StatusNotFound {
						t.Errorf("%s / %s / %s: want 404, got %d %s", vis, c.name, rt.name, rec.Code, rec.Body)
					}
				}
				if want != "ok" {
					after, err := f.store.GetThread(f.ctx, th.ID)
					if err != nil || after.Title != th.Title || after.Pinned != th.Pinned || after.ModelKey != th.ModelKey {
						t.Errorf("%s / %s / %s: refused write still changed the thread: %+v", vis, c.name, rt.name, after)
					}
				}
			}
		}
	}

	// Reads stay open to everyone who can view.
	for _, vis := range []string{"workspace", "private"} {
		th := f.thread(vis, false)
		for _, c := range callers {
			rec := f.do(c.tok, c.ws, "GET", "/api/threads/"+th.ID, nil)
			canView := c.want[vis] != "not_found"
			if canView && rec.Code != http.StatusOK {
				t.Errorf("%s / %s: GET want 200, got %d", vis, c.name, rec.Code)
			}
			if !canView && rec.Code != http.StatusNotFound {
				t.Errorf("%s / %s: GET want 404, got %d", vis, c.name, rec.Code)
			}
		}
	}
}

// TestThreadSharingOwnerActions: changing sharing and deleting are for the creator and
// workspace owners/admins; editors may archive but not delete or re-share; viewers neither.
func TestThreadSharingOwnerActions(t *testing.T) {
	f := newSharingFixture(t)

	for _, tc := range []struct {
		name, tok string
		body      map[string]any
		wantCode  int
		wantErr   string
	}{
		{"editor cannot change visibility", f.editorTok, map[string]any{"visibility": "private"}, 403, "owner_only"},
		{"editor cannot change editors", f.editorTok, map[string]any{"editorUserIds": []string{f.viewer.ID}}, 403, "owner_only"},
		{"viewer cannot change editors", f.viewerTok, map[string]any{"editorUserIds": []string{f.viewer.ID}}, 403, "read_only"},
		{"non-member editors rejected", f.creatorTok, map[string]any{"editorUserIds": []string{f.outsider.ID}}, 400, "not_a_member"},
		{"bad visibility rejected", f.creatorTok, map[string]any{"visibility": "public"}, 400, "validation_error"},
		{"viewer cannot archive", f.viewerTok, map[string]any{"archived": true}, 403, "read_only"},
	} {
		th := f.thread("workspace", false)
		rec := f.do(tc.tok, f.teamWS.ID, "PATCH", "/api/threads/"+th.ID, tc.body)
		if rec.Code != tc.wantCode || codeOf(rec) != tc.wantErr {
			t.Errorf("%s: want %d %s, got %d %s", tc.name, tc.wantCode, tc.wantErr, rec.Code, rec.Body)
		}
		after, _ := f.store.GetThread(f.ctx, th.ID)
		if after.Visibility != th.Visibility || !slices.Equal(after.EditorUserIDs, th.EditorUserIDs) || after.Archived {
			t.Errorf("%s: refused change was applied: %+v", tc.name, after)
		}
	}

	// The creator shares with the viewer, then makes the thread private: the viewer now edits it.
	th := f.thread("workspace", false)
	rec := f.do(f.creatorTok, f.teamWS.ID, "PATCH", "/api/threads/"+th.ID, map[string]any{
		"visibility": "private", "editorUserIds": []string{f.editor.ID, f.viewer.ID, f.creator.ID, " "},
	})
	if rec.Code != 200 {
		t.Fatalf("creator share: %d %s", rec.Code, rec.Body)
	}
	var shared protocol.Thread
	_ = json.Unmarshal(rec.Body.Bytes(), &shared)
	want := []string{f.editor.ID, f.viewer.ID}
	slices.Sort(want)
	if shared.Visibility != "private" || !slices.Equal(shared.EditorUserIDs, want) {
		t.Fatalf("shared thread: visibility %q editors %v, want private %v (creator and blanks dropped)", shared.Visibility, shared.EditorUserIDs, want)
	}
	if rec := f.do(f.viewerTok, f.teamWS.ID, "PATCH", "/api/threads/"+th.ID, map[string]any{"title": "Viewer edit"}); rec.Code != 200 {
		t.Fatalf("new editor rename: %d %s", rec.Code, rec.Body)
	}
	// The workspace admin cannot see the private thread at all.
	if rec := f.do(f.adminTok, f.teamWS.ID, "GET", "/api/threads/"+th.ID, nil); rec.Code != 404 {
		t.Fatalf("admin GET private thread: want 404, got %d", rec.Code)
	}
	// Private thread lists: editors see it, other members do not.
	listHas := func(tok string) bool {
		rec := f.do(tok, f.teamWS.ID, "GET", "/api/threads", nil)
		return strings.Contains(rec.Body.String(), th.ID)
	}
	if !listHas(f.viewerTok) || !listHas(f.editorTok) || !listHas(f.creatorTok) || listHas(f.adminTok) {
		t.Fatalf("private thread list visibility wrong: viewer=%v editor=%v creator=%v admin=%v",
			listHas(f.viewerTok), listHas(f.editorTok), listHas(f.creatorTok), listHas(f.adminTok))
	}

	// Workspace admins may moderate a workspace thread: re-share, archive, delete; not edit content.
	mod := f.thread("workspace", false)
	if rec := f.do(f.adminTok, f.teamWS.ID, "PATCH", "/api/threads/"+mod.ID, map[string]any{"archived": true}); rec.Code != 200 {
		t.Fatalf("admin archive: %d %s", rec.Code, rec.Body)
	}
	if rec := f.do(f.adminTok, f.teamWS.ID, "PATCH", "/api/threads/"+mod.ID, map[string]any{"editorUserIds": []string{}}); rec.Code != 200 {
		t.Fatalf("admin re-share: %d %s", rec.Code, rec.Body)
	}
	if rec := f.do(f.adminTok, f.teamWS.ID, "PATCH", "/api/threads/"+mod.ID, map[string]any{"title": "x"}); rec.Code != 403 || codeOf(rec) != "read_only" {
		t.Fatalf("admin rename: want 403 read_only, got %d %s", rec.Code, rec.Body)
	}
	// Editors may archive.
	arch := f.thread("workspace", false)
	if rec := f.do(f.editorTok, f.teamWS.ID, "PATCH", "/api/threads/"+arch.ID, map[string]any{"archived": true}); rec.Code != 200 {
		t.Fatalf("editor archive: %d %s", rec.Code, rec.Body)
	}

	// DELETE: editor 403 owner_only, viewer 403 read_only, outsider 404, admin and creator 204.
	for _, tc := range []struct {
		name, tok, ws string
		want          int
		code          string
	}{
		{"editor", f.editorTok, f.teamWS.ID, 403, "owner_only"},
		{"viewer", f.viewerTok, f.teamWS.ID, 403, "read_only"},
		{"other workspace", f.outsideTok, f.otherWS.ID, 404, "not_found"},
		{"admin", f.adminTok, f.teamWS.ID, 204, ""},
		{"creator", f.creatorTok, f.teamWS.ID, 204, ""},
	} {
		del := f.thread("workspace", false)
		rec := f.do(tc.tok, tc.ws, "DELETE", "/api/threads/"+del.ID, nil)
		if rec.Code != tc.want || (tc.code != "" && codeOf(rec) != tc.code) {
			t.Errorf("delete by %s: want %d %s, got %d %s", tc.name, tc.want, tc.code, rec.Code, rec.Body)
		}
	}
}

// TestThreadSharingCaptainsAndAgents: bot settings and crew follow the same rules; the bot's
// own agents (turn tokens) keep driving their crew and messaging their captain whoever created
// them; crew threads inherit the captain's sharing.
func TestThreadSharingCaptainsAndAgents(t *testing.T) {
	f := newSharingFixture(t)
	bot := f.thread("workspace", true)

	// Bot settings: viewer read-only, editor ok, admin may only archive.
	if rec := f.do(f.viewerTok, f.teamWS.ID, "PATCH", "/api/bots/"+bot.ID, map[string]any{"description": "x"}); rec.Code != 403 || codeOf(rec) != "read_only" {
		t.Fatalf("viewer bot patch: %d %s", rec.Code, rec.Body)
	}
	if rec := f.do(f.editorTok, f.teamWS.ID, "PATCH", "/api/bots/"+bot.ID, map[string]any{"description": "by editor"}); rec.Code != 200 {
		t.Fatalf("editor bot patch: %d %s", rec.Code, rec.Body)
	}
	if rec := f.do(f.viewerTok, f.teamWS.ID, "DELETE", "/api/bots/"+bot.ID, nil); rec.Code != 403 {
		t.Fatalf("viewer bot delete: %d %s", rec.Code, rec.Body)
	}
	if rec := f.do(f.editorTok, f.teamWS.ID, "DELETE", "/api/bots/"+bot.ID, nil); rec.Code != 403 || codeOf(rec) != "owner_only" {
		t.Fatalf("editor bot delete: %d %s", rec.Code, rec.Body)
	}

	// Crew: a viewer cannot start crew under the bot, nor recruit into it.
	if rec := f.do(f.viewerTok, f.teamWS.ID, "POST", "/api/threads", map[string]any{
		"targetId": "tgt-" + f.teamWS.ID, "captainId": bot.ID, "title": "viewer crew",
	}); rec.Code != 403 || codeOf(rec) != "read_only" {
		t.Fatalf("viewer crew create: %d %s", rec.Code, rec.Body)
	}
	viewerOwn, err := f.store.CreateThread(f.ctx, protocol.Thread{WorkspaceID: f.teamWS.ID, TargetID: "tgt-" + f.teamWS.ID,
		CreatedByUserID: f.viewer.ID, Title: "viewer own", Harness: protocol.HarnessClaudeCode, Status: protocol.ThreadStatusIdle})
	if err != nil {
		t.Fatal(err)
	}
	if rec := f.do(f.viewerTok, f.teamWS.ID, "POST", "/api/bots/"+bot.ID+"/crew", map[string]any{"threadId": viewerOwn.ID}); rec.Code != 403 {
		t.Fatalf("viewer recruit: %d %s", rec.Code, rec.Body)
	}

	// The editor starts a crew thread: it inherits the bot's visibility and editors.
	rec := f.do(f.editorTok, f.teamWS.ID, "POST", "/api/threads", map[string]any{
		"targetId": "tgt-" + f.teamWS.ID, "captainId": bot.ID, "title": "editor crew",
	})
	if rec.Code != 201 {
		t.Fatalf("editor crew create: %d %s", rec.Code, rec.Body)
	}
	var crew protocol.Thread
	_ = json.Unmarshal(rec.Body.Bytes(), &crew)
	// The editor created it; the bot's creator (and its other editors) may edit it too.
	if crew.CaptainID != bot.ID || crew.CreatedByUserID != f.editor.ID ||
		!slices.Equal(crew.EditorUserIDs, []string{f.creator.ID}) || crew.Visibility != bot.Visibility {
		t.Fatalf("crew did not inherit sharing: creator %s editors %v visibility %s", crew.CreatedByUserID, crew.EditorUserIDs, crew.Visibility)
	}

	// The bot's agent (turn token minted for the bot's creator) drives its crew; the crew's agent
	// messages the captain. Neither is a human with edit rights — the agent scope decides.
	botTok, err := f.authn.IssueTurnTokenForUser(f.ctx, f.teamWS.ID, f.creator.ID, bot.ID, "tu-bot", "", "", time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if rec := f.do(botTok, "", "POST", "/api/threads/"+crew.ID+"/cancel", nil); rec.Code != 204 {
		t.Fatalf("bot agent cancels its crew: %d %s", rec.Code, rec.Body)
	}
	crewTok, err := f.authn.IssueTurnTokenForUser(f.ctx, f.teamWS.ID, f.editor.ID, crew.ID, "tu-crew", "", "", time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if rec := f.do(crewTok, "", "POST", "/api/threads/"+bot.ID+"/messages", map[string]any{"message": "done"}); rec.Code == 403 || rec.Code == 404 {
		t.Fatalf("crew agent messages its captain: %d %s", rec.Code, rec.Body)
	}
	// An agent never manages sharing.
	if rec := f.do(botTok, "", "PATCH", "/api/threads/"+crew.ID, map[string]any{"editorUserIds": []string{}}); rec.Code != 403 {
		t.Fatalf("agent re-share: %d %s", rec.Code, rec.Body)
	}
}

// TestThreadSharingWebSocketCommands: viewers may watch a thread over the socket but its
// commands (cancel, steer, approvals, answers, plan decisions) need write access.
func TestThreadSharingWebSocketCommands(t *testing.T) {
	f := newSharingFixture(t)
	th := f.thread("workspace", false)
	priv := f.thread("private", false)

	for _, tc := range []struct {
		name, ws, user, thread string
		view, write            bool
	}{
		{"creator", f.teamWS.ID, f.creator.ID, th.ID, true, true},
		{"editor", f.teamWS.ID, f.editor.ID, th.ID, true, true},
		{"viewer", f.teamWS.ID, f.viewer.ID, th.ID, true, false},
		{"admin", f.teamWS.ID, f.admin.ID, th.ID, true, false},
		{"other workspace", f.otherWS.ID, f.outsider.ID, th.ID, false, false},
		{"editor on private", f.teamWS.ID, f.editor.ID, priv.ID, true, true},
		{"viewer on private", f.teamWS.ID, f.viewer.ID, priv.ID, false, false},
	} {
		ctx := auth.WithPrincipal(f.ctx, auth.Principal{Kind: auth.PrincipalUser, WorkspaceID: tc.ws, UserID: tc.user, Role: auth.RoleMember})
		if got := f.srv.authorizeThreadWS(ctx, tc.ws, tc.user, tc.thread); got != tc.view {
			t.Errorf("%s: WS view = %v, want %v", tc.name, got, tc.view)
		}
		if got := f.srv.authorizeThreadWriteWS(ctx, tc.ws, tc.user, tc.thread); got != tc.write {
			t.Errorf("%s: WS write = %v, want %v", tc.name, got, tc.write)
		}
	}
}

// TestThreadAudience: private thread events reach the creator and editors only.
func TestThreadAudience(t *testing.T) {
	if got := protocol.ThreadAudience(protocol.Thread{Visibility: "workspace", CreatedByUserID: "u1"}); got != nil {
		t.Fatalf("workspace thread audience = %v, want nil (everyone)", got)
	}
	got := protocol.ThreadAudience(protocol.Thread{Visibility: "private", CreatedByUserID: "u1", EditorUserIDs: []string{"u2", "u1", ""}})
	if !slices.Equal(got, []string{"u1", "u2"}) {
		t.Fatalf("private audience = %v", got)
	}
	var ev protocol.WorkspaceEvent
	if ev.ScopeToThread(protocol.Thread{Visibility: "private"}) {
		t.Fatalf("ownerless private thread must not broadcast")
	}
}
