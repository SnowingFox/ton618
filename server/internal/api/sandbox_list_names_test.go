package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/sandbox"
)

// namesThread reports whether an answer about a sandbox tells which thread it belongs to, or what its work is called.
func namesThread(raw string, th protocol.Thread) bool {
	return strings.Contains(raw, th.ID) || strings.Contains(raw, th.Title) || strings.Contains(raw, `"`+th.Code+`"`) || strings.Contains(raw, "work-of-"+th.Code)
}

// Only people who can open a thread learn from its sandbox which thread it is. Admins still see whose it is, that it runs,
// how big it is and what it costs, and can end it.
func TestSandboxNamesItsThreadToWhoCanOpenIt(t *testing.T) {
	f := newSharingFixture(t)
	shared, private, sharedBox, privateBox := usedSandboxes(t, f)
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := f.store.Pool().Exec(f.ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	for box, th := range map[string]protocol.Thread{sharedBox: shared, privateBox: private} {
		exec(`UPDATE cloud_sandboxes SET error = $2, state_reason = 'not_pushed', save_failed_at = NOW(), save_failures = 1 WHERE id = $1`, box, "Not pushed: work-of-"+th.Code)
		if err := f.store.AppendCloudSandboxEvent(f.ctx, db.CloudEventRow{SandboxID: box, Type: protocol.CloudEventWIPFailed, Data: map[string]any{"branch": "work-of-" + th.Code}}); err != nil {
			t.Fatal(err)
		}
	}
	get := func(tok, path string) (int, string) {
		t.Helper()
		rec := f.do(tok, f.teamWS.ID, http.MethodGet, path, nil)
		return rec.Code, rec.Body.String()
	}
	list := func(tok, query string) protocol.CloudSandboxPage {
		t.Helper()
		code, raw := get(tok, "/api/cloud/sandboxes"+query)
		var out protocol.CloudSandboxPage
		if err := json.Unmarshal([]byte(raw), &out); err != nil || code != http.StatusOK {
			t.Fatalf("%s: %d %.200s", query, code, raw)
		}
		return out
	}
	agent, err := f.authn.IssueTurnTokenForUser(f.ctx, f.teamWS.ID, f.creator.ID, private.ID, "tu-"+randomHex(4), "", "", time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	for _, who := range []struct {
		name, token  string
		shared, priv bool // the list has the sandbox
		names        bool // of the private thread
	}{
		{"creator", f.creatorTok, true, true, true},
		{"admin", f.adminTok, true, true, false},
		{"viewer", f.viewerTok, false, false, false},
		{"agent of the private thread", agent, false, true, true},
	} {
		_, raw := get(who.token, "/api/cloud/sandboxes")
		if strings.Contains(raw, sharedBox) != who.shared || strings.Contains(raw, privateBox) != who.priv {
			t.Errorf("%s: the list has the shared one %v, the private one %v", who.name, strings.Contains(raw, sharedBox), strings.Contains(raw, privateBox))
		}
		if namesThread(raw, private) != who.names || namesThread(raw, shared) != who.shared {
			t.Errorf("%s: the list names the private thread %v, the shared one %v", who.name, namesThread(raw, private), namesThread(raw, shared))
		}
		if code, raw := get(who.token, "/api/cloud/sandboxes/"+privateBox); namesThread(raw, private) != who.names || (code == http.StatusOK) != who.priv {
			t.Errorf("%s: the details: %d, name the thread %v", who.name, code, namesThread(raw, private))
		}
		if code, raw := get(who.token, "/api/cloud/sandboxes/"+privateBox+"/events"); (code == http.StatusOK) != who.names || namesThread(raw, private) != who.names {
			t.Errorf("%s: the events: %d, name the thread %v", who.name, code, namesThread(raw, private))
		}
		for _, q := range []string{"?threadId=" + private.ID, "?q=" + private.Code, "?q=" + private.ID + "&limit=1"} {
			if got := list(who.token, q); (len(got.Sandboxes) > 0) != (who.names) && who.name != "agent of the private thread" || (len(got.Sandboxes) == 0 && got.Next != "") {
				t.Errorf("%s asks for %s: %d rows, next %q", who.name, q, len(got.Sandboxes), got.Next)
			}
		}
	}

	// What an admin keeps.
	for _, sb := range list(f.adminTok, "?q="+privateBox).Sandboxes {
		if sb.ThreadID != "" || sb.Thread != nil || sb.Error != "" || sb.StateReason != "" || sb.OwnerUserID != f.creator.ID || sb.OwnerName == "" ||
			sb.State != protocol.CloudSandboxRunning || sb.MemoryMB == 0 || sb.CostMicros != 456 || sb.Failure != 1 {
			t.Errorf("an admin reads %+v", sb)
		}
	}
	if n := len(list(f.adminTok, "?q="+privateBox).Sandboxes); n != 1 {
		t.Errorf("an admin finds %d sandboxes by the id", n)
	}

	// Live updates.
	srv := httptest.NewServer(f.router)
	t.Cleanup(srv.Close)
	heard := map[string]*listener{}
	for name, tok := range map[string]string{"creator": f.creatorTok, "editor": f.editorTok, "admin": f.adminTok, "viewer": f.viewerTok} {
		conn, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(srv.URL, "http")+"/ws/events?token="+tok+"&workspaceId="+f.teamWS.ID, nil)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = conn.Close() })
		l := &listener{conn: conn, frames: make(chan string, 64)}
		go func() {
			defer close(l.frames)
			for {
				_, raw, err := conn.ReadMessage()
				if err != nil {
					return
				}
				l.frames <- string(raw)
			}
		}()
		l.heard(t, "ready")
		heard[name] = l
	}
	row, err := f.store.GetCloudSandbox(f.ctx, privateBox)
	if err != nil {
		t.Fatal(err)
	}
	f.srv.BroadcastCloudSandbox(f.srv.cloud.View(row))
	for name, want := range map[string]struct{ hears, names bool }{"creator": {true, true}, "editor": {true, true}, "admin": {true, false}, "viewer": {false, false}} {
		raw := strings.Join(heard[name].heard(t, "after"), "\n")
		if strings.Contains(raw, privateBox) != want.hears || namesThread(raw, private) != want.names {
			t.Errorf("%s hears of the sandbox %v, of its thread %v", name, strings.Contains(raw, privateBox), namesThread(raw, private))
		}
	}

	// An admin can still act on it, and the answer doesn't name the thread either.
	if rec := f.do(f.adminTok, f.teamWS.ID, http.MethodPost, "/api/cloud/sandboxes/"+privateBox+"/timeout", map[string]any{"minutes": 30}); rec.Code != http.StatusOK || namesThread(rec.Body.String(), private) {
		t.Errorf("an admin extends it: %d, names the thread %v", rec.Code, namesThread(rec.Body.String(), private))
	}

	// The thread is deleted: its person still knows it, an admin doesn't learn its id.
	exec(`DELETE FROM threads WHERE id = $1`, private.ID)
	if _, raw := get(f.adminTok, "/api/cloud/sandboxes"); strings.Contains(raw, private.ID) || !strings.Contains(raw, privateBox) {
		t.Errorf("an admin, after the thread was deleted: %.300s", raw)
	}
	if _, raw := get(f.creatorTok, "/api/cloud/sandboxes"); !strings.Contains(raw, private.ID) {
		t.Errorf("its person, after the thread was deleted: %.300s", raw)
	}
}

// The operator runs the service: ids, sizes, states and its answers. The thread only when they can open it.
func TestOperatorReadsNoThreadNames(t *testing.T) {
	f := newSharingFixture(t)
	shared, private, sharedBox, privateBox := usedSandboxes(t, f)
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := f.store.Pool().Exec(f.ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	for box, th := range map[string]protocol.Thread{sharedBox: shared, privateBox: private} {
		exec(`UPDATE cloud_sandboxes SET error = $2, state_reason = 'not_pushed', save_failed_at = NOW(), save_failures = 1, use_count = 1, pause_error = 'the provider said no' WHERE id = $1`, box, "Not pushed: work-of-"+th.Code)
		for typ, data := range map[string]map[string]any{protocol.CloudEventWIPFailed: {"branch": "work-of-" + th.Code}, protocol.CloudEventPauseRefused: {"error": "the provider said no"}} {
			if err := f.store.AppendCloudSandboxEvent(f.ctx, db.CloudEventRow{SandboxID: box, Type: typ, TurnID: "turn-of-" + th.ID, Data: data}); err != nil {
				t.Fatal(err)
			}
		}
	}
	for _, who := range []struct {
		name, id, token string
		shared, private bool // can open the thread
	}{
		{"of another workspace", f.outsider.ID, f.outsideTok, false, false},
		{"admin of this one", f.admin.ID, f.adminTok, true, false},
		{"creator of the threads", f.creator.ID, f.creatorTok, true, true},
	} {
		f.srv.cfg.OfficialGateway.OwnerUserID = who.id
		get := func(path string) string {
			t.Helper()
			rec := f.do(who.token, "", http.MethodGet, "/api/admin/cloud/"+path, nil)
			if rec.Code != http.StatusOK {
				t.Fatalf("%s, %s: %d %.200s", who.name, path, rec.Code, rec.Body)
			}
			return rec.Body.String()
		}
		for _, path := range []string{"sandboxes?workspaceId=" + f.teamWS.ID, "kept"} {
			raw := get(path)
			if !strings.Contains(raw, sharedBox) || !strings.Contains(raw, privateBox) || !strings.Contains(raw, "the provider said no") {
				t.Errorf("operator %s, %s: a sandbox or its problem is missing", who.name, path)
			}
			if namesThread(raw, shared) != who.shared || namesThread(raw, private) != who.private {
				t.Errorf("operator %s, %s: names the shared thread %v, the private one %v", who.name, path, namesThread(raw, shared), namesThread(raw, private))
			}
		}
		raw := get("sandboxes/" + privateBox)
		if namesThread(raw, private) != who.private || !strings.Contains(raw, `"providerRef"`) || strings.Count(raw, "the provider said no") != 2 || !strings.Contains(raw, protocol.CloudEventWIPFailed) {
			t.Errorf("operator %s, details: names the thread %v: %.600s", who.name, namesThread(raw, private), raw)
		}
		for q, finds := range map[string]bool{"threadId=" + private.ID: who.private, "q=" + strings.ToLower(private.Code) + "&workspaceId=" + f.teamWS.ID: who.private, "q=" + private.ID: who.private, "q=" + privateBox: true, "q=" + f.teamWS.ID: true} {
			if raw := get("sandboxes?" + q); strings.Contains(raw, privateBox) != finds || (!finds && strings.Contains(raw, `"next"`)) {
				t.Errorf("operator %s searches %s: finds it %v", who.name, q, !finds)
			}
		}
	}
	f.srv.cfg.OfficialGateway.OwnerUserID = f.outsider.ID
	exec(`UPDATE cloud_sandboxes SET spare = TRUE WHERE id = $1`, privateBox)
	rec := f.do(f.outsideTok, "", http.MethodPost, "/api/admin/cloud/sandboxes/"+privateBox+"/end", map[string]any{"use": 1, "failure": 1})
	if rec.Code != http.StatusOK || namesThread(rec.Body.String(), private) {
		t.Errorf("an operator ends a disk without a thread: %d, names the thread %v", rec.Code, namesThread(rec.Body.String(), private))
	}
}

// A project's snapshot build has a project and no thread. An operator from outside its workspace reads the project's id, and
// neither its name nor its repository's; a member of the workspace reads everything.
func TestOperatorReadsNoProjectNames(t *testing.T) {
	f := newSharingFixture(t)
	svc := cloudOn(t, f)
	repo := "example.com/acme/sample-repo"
	p, err := f.store.CreateProject(f.ctx, protocol.Project{WorkspaceID: f.teamWS.ID, Name: "Atlas library", Slug: "atlas-" + randomHex(4), RepoURL: "https://" + repo + ".git", CreatedByUserID: f.creator.ID})
	if err != nil {
		t.Fatal(err)
	}
	st, err := svc.Ensure(f.ctx, sandbox.StartRequest{WorkspaceID: f.teamWS.ID, ProjectID: p.ID, Kind: protocol.CloudSandboxKindPrebuild, NoSnapshot: true})
	if err != nil {
		t.Fatal(err)
	}
	if st.Row.ThreadID != "" || st.Row.ProjectID != p.ID {
		t.Fatal("expected a project build without a thread")
	}
	snap, err := f.store.EnsureCloudSnapshot(f.ctx, "snp_"+randomHex(5), f.teamWS.ID, repo, "main", true)
	if err != nil {
		t.Fatal(err)
	}
	err = f.store.SetCloudSnapshotBuildSteps(f.ctx, snap.ID, []protocol.CheckoutStep{{ID: protocol.SnapshotStepClone, Label: "Clone sample-repo", Status: protocol.CheckoutStepCompleted}}, st.Row.RequestID)
	if err != nil {
		t.Fatal(err)
	}
	if err = f.store.AppendCloudSandboxEvent(f.ctx, db.CloudEventRow{SandboxID: st.Row.ID, Type: protocol.CloudEventSetupStarted, Data: map[string]any{"repo": repo, "branch": "main"}}); err != nil {
		t.Fatal(err)
	}
	// A thread's sandbox that started from the project's snapshot: the snapshot's name has the repository in it.
	name := sandbox.SnapshotName(f.teamWS.ID, repo, "main")
	th := f.thread("private", false)
	box, err := svc.Ensure(f.ctx, sandbox.StartRequest{WorkspaceID: f.teamWS.ID, OwnerUserID: f.creator.ID, ThreadID: th.ID, NoSnapshot: true})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.store.Pool().Exec(f.ctx, `UPDATE cloud_sandboxes SET started_from = 'snapshot', snapshot_ref = $2, template = $2 WHERE id = $1`, box.Row.ID, name); err != nil {
		t.Fatal(err)
	}
	if err := f.store.AppendCloudSandboxEvent(f.ctx, db.CloudEventRow{SandboxID: box.Row.ID, Type: protocol.CloudEventCreateAttemptFailed,
		Data: map[string]any{"snapshot_ref": name, "error": "no template " + name, "attempt": 1}}); err != nil {
		t.Fatal(err)
	}
	gone := sandbox.SnapshotName(f.teamWS.ID, repo, "gone") // it was missing, so the row doesn't have it any more
	if err := f.store.AppendCloudSandboxEvent(f.ctx, db.CloudEventRow{SandboxID: box.Row.ID, Type: protocol.CloudEventCreateAttemptFailed,
		Data: map[string]any{"snapshot_ref": gone, "error": "snapshot missing: " + gone}}); err != nil {
		t.Fatal(err)
	}
	const slug = "sample-repo"
	for tok, names := range map[string]bool{f.outsideTok: false, f.creatorTok: true} {
		f.srv.cfg.OfficialGateway.OwnerUserID = map[string]string{f.outsideTok: f.outsider.ID, f.creatorTok: f.creator.ID}[tok]
		for _, path := range []string{"?workspaceId=" + f.teamWS.ID, "/" + st.Row.ID, "/" + box.Row.ID} {
			raw := f.do(tok, "", http.MethodGet, "/api/admin/cloud/sandboxes"+path, nil).Body.String()
			if strings.Contains(raw, slug) != names || (path != "/"+box.Row.ID && strings.Contains(raw, p.Name) != names) {
				t.Errorf("operator of the workspace %v, %s: names the repository %v, the project %v", names, path, strings.Contains(raw, slug), strings.Contains(raw, p.Name))
			}
			if path == "/"+box.Row.ID && !strings.Contains(raw, `"attempt"`) {
				t.Errorf("operator of the workspace %v: why the start failed is missing", names)
			}
		}
	}

	f.srv.cfg.OfficialGateway.OwnerUserID = f.outsider.ID
	for _, suffix := range []string{"?workspaceId=" + f.teamWS.ID, "/" + st.Row.ID} {
		r := f.do(f.outsideTok, "", http.MethodGet, "/api/admin/cloud/sandboxes"+suffix, nil)
		raw := r.Body.String()
		if r.Code != http.StatusOK || !strings.Contains(raw, st.Row.ID) || !strings.Contains(raw, p.ID) {
			t.Fatalf("missing project and sandbox identifiers, status %d", r.Code)
		}
		var v protocol.CloudSandbox
		if strings.HasPrefix(suffix, "/") {
			var info protocol.CloudSandboxDetail
			if err := json.Unmarshal(r.Body.Bytes(), &info); err != nil {
				t.Fatal(err)
			}
			v = info.Sandbox
			for _, event := range info.Events {
				if event.Type == protocol.CloudEventSetupStarted && len(event.Data) > 0 {
					t.Error("project setup event still includes its data")
				}
			}
			if len(v.SetupSteps) != 0 {
				t.Error("operator sees project setup steps")
			}
		} else {
			var page protocol.CloudSandboxPage
			if err := json.Unmarshal(r.Body.Bytes(), &page); err != nil || len(page.Sandboxes) != 2 {
				t.Fatal("expected the build and the thread's sandbox")
			}
			v = page.Sandboxes[1]
		}
		if v.ProjectName != "" {
			t.Error("expected only the project id, got the project name as well")
		}
	}
}
