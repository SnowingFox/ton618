package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/automations"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/realtime"
	"github.com/SnowingFox/ton618/server/internal/sandbox"
	"github.com/SnowingFox/ton618/server/internal/sandbox/providers/fake"
	"github.com/SnowingFox/ton618/server/internal/turn"
)

// recordAutomations gives srv automations that start nothing.
func recordAutomations(t *testing.T, srv *Server, store *db.DB) {
	t.Helper()
	hooks := srv.AutomationHooks()
	hooks.Send = func(_ context.Context, threadID string, _ turn.StartTurnInput) (turn.SendResult, error) {
		return turn.SendResult{Turn: &protocol.TurnRecord{ID: "turn-" + randomHex(4), ThreadID: threadID}}, nil
	}
	srv.SetAutomations(automations.NewService(store, hooks, automations.Options{Logf: func(string, ...any) {}}))
}

// listener is one person's open app.
type listener struct {
	conn   *websocket.Conn
	frames chan string
}

func (f *gitFolders) listen(srv *httptest.Server, person string) *listener {
	f.t.Helper()
	conn, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(srv.URL, "http")+"/ws/events?token="+f.session(person), nil)
	if err != nil {
		f.t.Fatal(err)
	}
	f.t.Cleanup(func() { _ = conn.Close() })
	l := &listener{conn: conn, frames: make(chan string, 512)}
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
	l.heard(f.t, "ready")
	return l
}

// heard is everything that arrived up to now.
func (l *listener) heard(t *testing.T, tag string) []string {
	t.Helper()
	if err := l.conn.WriteJSON(map[string]string{"type": "ping", "ts": tag}); err != nil {
		t.Fatal(err)
	}
	var out []string
	for {
		select {
		case raw, ok := <-l.frames:
			if !ok {
				t.Fatal("the socket closed")
			}
			if strings.Contains(raw, `"pong"`) && strings.Contains(raw, tag) {
				return out
			}
			out = append(out, raw)
		case <-time.After(10 * time.Second):
			t.Fatal("no pong")
		}
	}
}

// Live events about somebody's own project reach that person only: the owner and the admins of the
// workspace don't even learn that something happened.
func TestEventsOfAnOnlyUserProjectReachOnlyItsPerson(t *testing.T) {
	f := newGitFolders(t)
	hub := realtime.NewHub(f.store)
	defer hub.Close()
	hub.SetEventScoper(f.srv.scopeWorkspaceEvent)
	f.srv.realtimeHub = hub
	recordAutomations(t, f.srv, f.store)
	server := httptest.NewServer(f.srv.Router())
	defer server.Close()
	bob := f.listen(server, f.bob)
	others := map[string]*listener{"owner": f.listen(server, f.ada), "admin": f.listen(server, f.eve), "member": f.listen(server, f.dan)}

	p := f.create(f.bob, "zebra-secret", onlyBobsRepo)
	do := func(method, path string, body map[string]any) map[string]any {
		t.Helper()
		rec := f.as(f.bob, method, path, body)
		if rec.Code >= 300 {
			t.Fatalf("%s %s: %d %s", method, path, rec.Code, rec.Body)
		}
		out := map[string]any{}
		_ = json.Unmarshal(rec.Body.Bytes(), &out)
		return out
	}
	th := do("POST", "/api/threads", map[string]any{"projectId": p.ID, "title": "zebra-thread"})
	issue := do("POST", "/api/issues", map[string]any{"projectId": p.ID, "title": "zebra-issue"})
	do("PATCH", "/api/issues/"+issue["id"].(string), map[string]any{"status": "in_progress"})
	do("DELETE", "/api/issues/"+issue["id"].(string), nil)
	auto := do("POST", "/api/automations", map[string]any{"name": "zebra", "instructions": "zebra", "targetKind": "project", "projectId": p.ID,
		"triggers": []map[string]any{{"kind": "schedule", "cron": "0 9 * * *", "timezone": "UTC"}}})
	do("DELETE", "/api/automations/"+auto["id"].(string), nil)
	do("PATCH", "/api/projects/"+p.ID, map[string]any{"description": "zebra"})
	env, err := f.srv.envs.GetForProject(f.ctx, p.ID)
	if err != nil {
		t.Fatal(err)
	}
	hub.BroadcastWorkspaceEvent(protocol.WorkspaceEvent{WorkspaceID: f.ws, Type: "prebuild.updated", EnvironmentID: env.ID})
	hub.BroadcastWorkspaceEvent(protocol.WorkspaceEvent{WorkspaceID: f.ws, Type: "git.changed", TargetID: f.target, Cwd: "/zebra", ThreadIDs: []string{th["id"].(string)}})
	f.srv.BroadcastCloudSnapshot(protocol.CloudSnapshot{ID: "zebra-snapshot"}, []string{p.ID}, false)
	do("DELETE", "/api/projects/"+p.ID, nil)

	kinds := map[string]bool{}
	for _, raw := range bob.heard(t, "end") {
		var ev struct{ Type string }
		_ = json.Unmarshal([]byte(raw), &ev)
		kinds[ev.Type] = true
	}
	for _, want := range []string{"projects.updated", "thread.created", "issue.created", "issue.updated", "issue.deleted", "automation.created",
		"automation.deleted", "prebuild.updated", "git.changed", "cloud_snapshot.updated"} {
		if !kinds[want] {
			t.Errorf("bob got no %s, only %v", want, slices.Sorted(maps.Keys(kinds)))
		}
	}
	for who, l := range others {
		for _, raw := range l.heard(t, "end") {
			t.Errorf("the %s got %.300s", who, raw)
		}
	}

	// A shared project still tells everybody, and a folder that several threads work in names only
	// the threads of projects everybody sees.
	shared := f.create(f.ada, "shared", gitHubPublic)
	var open protocol.Thread
	_ = json.Unmarshal(f.as(f.ada, "POST", "/api/threads", map[string]any{"projectId": shared.ID, "title": "open", "visibility": "workspace"}).Body.Bytes(), &open)
	again := f.create(f.bob, "again", onlyBobsRepo)
	secret := do("POST", "/api/threads", map[string]any{"projectId": again.ID, "title": "s"})["id"].(string)
	hub.BroadcastWorkspaceEvent(protocol.WorkspaceEvent{WorkspaceID: f.ws, Type: "git.changed", TargetID: f.target, Cwd: "/both", ThreadIDs: []string{open.ID, secret}})
	got := strings.Join(others["member"].heard(t, "shared"), "\n")
	if !strings.Contains(got, "projects.updated") || !strings.Contains(got, `"/both"`) || strings.Contains(got, secret) {
		t.Errorf("a member hears of a shared project: %s", got)
	}
	// Bob works in the same folder in both projects: he gets both threads.
	if got := strings.Join(bob.heard(t, "both"), "\n"); !strings.Contains(got, open.ID) || !strings.Contains(got, `"threadIds":["`+secret+`"]`) {
		t.Errorf("bob hears of his own threads: %s", got)
	}
}

// cloudWithFake turns the cloud on with a provider that records what it is asked.
func (f *gitFolders) cloudWithFake() (*sandbox.Service, *fake.Driver) {
	f.t.Helper()
	id, drv := "svc_only_"+randomHex(4), fake.New(fake.Options{Record: true})
	f.t.Cleanup(drv.Close)
	if _, err := f.store.UpsertCloudService(f.ctx, db.CloudServiceRow{ID: id, Name: id, Provider: "fake", Enabled: true, Source: "db", Config: json.RawMessage(`{}`)}, false); err != nil {
		f.t.Fatal(err)
	}
	f.t.Cleanup(func() {
		_, _ = f.store.Pool().Exec(context.Background(), `DELETE FROM cloud_sandboxes WHERE service_id = $1`, id)
		_, _ = f.store.Pool().Exec(context.Background(), `DELETE FROM cloud_services WHERE id = $1`, id)
	})
	cfg, _ := sandbox.LoadConfig(func(string) string { return "" })
	cfg.Provider = "e2b"
	svc := sandbox.New(sandbox.Options{Store: f.store, Config: cfg, Scope: "only-user", ServerWSURL: "ws://test/ws/nodes", ServerBaseURL: "https://cloud.example",
		Factories: map[sandbox.ProviderID]sandbox.DriverFactory{sandbox.ProviderFake: func(r db.CloudServiceRow) (sandbox.Driver, error) {
			if r.ID != id {
				return nil, errors.New("another test's service")
			}
			return drv, nil
		}}})
	if err := svc.LoadServices(f.ctx); err != nil {
		f.t.Fatal(err)
	}
	f.srv.SetCloud(svc)
	return svc, drv
}

// Without a saved address nothing of the project gets into the cloud, whatever asks for it. With
// one the cloud is open, and an admin sees that a sandbox runs but not what for.
func TestOnlyUserProjectAndTheCloud(t *testing.T) {
	f := newGitFolders(t)
	svc, _ := f.cloudWithFake()
	recordAutomations(t, f.srv, f.store)
	p := f.create(f.bob, "zebra-secret", onlyBobsRepo)
	path := "/api/projects/" + p.ID
	var th, captain protocol.Thread
	_ = json.Unmarshal(f.as(f.bob, "POST", "/api/threads", map[string]any{"projectId": p.ID, "title": "zebra-thread"}).Body.Bytes(), &th)
	_ = json.Unmarshal(f.as(f.bob, "POST", "/api/captains", map[string]any{"projectId": p.ID, "title": "zebra-captain"}).Body.Bytes(), &captain)
	cloud := db.CloudTargetID(f.ws)
	if _, err := f.store.EnsureCloudTarget(f.ctx, f.ws); err != nil {
		t.Fatal(err)
	}
	env, err := f.srv.envs.GetForProject(f.ctx, p.ID)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		method, path string
		body         map[string]any
	}{
		{"POST", "/api/threads", map[string]any{"projectId": p.ID, "runOn": "cloud"}},
		{"POST", "/api/threads", map[string]any{"projectId": p.ID, "targetId": cloud, "carryLocal": true}},
		{"POST", "/api/threads", map[string]any{"captainId": captain.ID, "runOn": "cloud"}},
		{"PATCH", "/api/threads/" + th.ID, map[string]any{"runOn": "cloud"}},
		{"PATCH", "/api/threads/" + th.ID, map[string]any{"targetId": cloud}},
		{"POST", "/api/captains", map[string]any{"projectId": p.ID, "title": "c", "targetId": cloud}},
		{"PATCH", "/api/captains/" + captain.ID, map[string]any{"runOn": "cloud"}},
		{"POST", "/api/workstreams", map[string]any{"projectId": p.ID, "name": "w", "runOn": "cloud"}},
		{"POST", "/api/environments/" + env.ID + "/prebuilds", map[string]any{}},
		{"PATCH", path, map[string]any{"targetId": cloud}},
	} {
		rec := f.as(f.bob, c.method, c.path, c.body)
		if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "runs only on its device") {
			t.Errorf("%s %s %v: %d %s", c.method, c.path, c.body, rec.Code, rec.Body)
		}
	}
	// It got there another way, for example with an older server: it still doesn't start.
	mustExecAPI(t, f.store, `UPDATE threads SET target_id = $2 WHERE id = $1`, th.ID, cloud)
	if rec := f.as(f.bob, "POST", "/api/threads/"+th.ID+"/sandbox/wake", nil); rec.Code != http.StatusConflict {
		t.Errorf("woke a sandbox: %d %s", rec.Code, rec.Body)
	}
	var sandboxes, uploads int
	for table, n := range map[string]*int{"cloud_sandboxes": &sandboxes, "cloud_sync_uploads": &uploads} {
		if err := f.store.Pool().QueryRow(f.ctx, fmt.Sprintf(`SELECT COUNT(*) FROM %s WHERE workspace_id = $1`, table), f.ws).Scan(n); err != nil {
			t.Fatal(err)
		}
	}
	if sandboxes+uploads != 0 {
		t.Fatalf("%d sandboxes and %d uploads exist", sandboxes, uploads)
	}

	f.read(f.as(f.bob, "PATCH", path, map[string]any{"repoUrl": gitHubPrivate}), http.StatusOK)
	var onCloud protocol.Thread
	rec := f.as(f.bob, "POST", "/api/threads", map[string]any{"projectId": p.ID, "runOn": "cloud", "title": "zebra-cloud"})
	if err := json.Unmarshal(rec.Body.Bytes(), &onCloud); err != nil || rec.Code != http.StatusCreated || onCloud.TargetID != cloud || onCloud.Visibility != "private" {
		t.Fatalf("with an address: %d %s", rec.Code, rec.Body)
	}
	_, _ = svc.Ensure(f.ctx, sandbox.StartRequest{WorkspaceID: f.ws, OwnerUserID: f.bob, ThreadID: onCloud.ID, ProjectID: p.ID, Kind: protocol.CloudSandboxKindThread})
	rows, _, err := f.store.ListCloudSandboxes(f.ctx, db.CloudSandboxFilter{WorkspaceID: f.ws, ThreadID: onCloud.ID})
	if err != nil || len(rows) == 0 {
		t.Fatalf("no sandbox row: %v", err)
	}
	for _, route := range []string{"/api/cloud/sandboxes", "/api/cloud/sandboxes/" + rows[0].ID} {
		admin, bob := f.as(f.eve, "GET", route, nil), f.as(f.bob, "GET", route, nil)
		text := admin.Body.String()
		if admin.Code != http.StatusOK || !strings.Contains(text, rows[0].ID) || strings.Contains(text, "zebra") || strings.Contains(text, p.ID) || strings.Contains(text, onCloud.ID) {
			t.Errorf("%s as an admin: %d %s", route, admin.Code, admin.Body)
		}
		if !strings.Contains(bob.Body.String(), "zebra-secret") {
			t.Errorf("%s as bob: %d %s", route, bob.Code, bob.Body)
		}
	}
	// What an admin reads about it: that it runs and what stops it, field by field.
	var seen struct {
		Sandbox   map[string]any
		CanManage bool
		Events    []any
	}
	if err := json.Unmarshal(f.as(f.eve, "GET", "/api/cloud/sandboxes/"+rows[0].ID, nil).Body.Bytes(), &seen); err != nil || !seen.CanManage || len(seen.Events) != 0 {
		t.Errorf("an admin reads %+v, %v", seen, err)
	}
	allowed := []string{"id", "kind", "state", "display", "busy", "size", "providerLabel", "serviceName", "unavailable", "requestedAt", "startedAt", "pausedAt", "expiresAt", "endedAt", "endReason",
		"used", "useCount", "failure", "savesFirst", "spare", "keepUntil"}
	for field, value := range seen.Sandbox {
		if value != "" && value != false && value != float64(0) && !slices.Contains(allowed, field) {
			t.Errorf("an admin reads %s = %v", field, value)
		}
	}
	// They can stop it, and nothing on the way names a file: neither the refusal of a save nor the operator's list.
	svc.SetWorkSaver(namesAFile{})
	if err := svc.Use(f.ctx, rows[0].ID); err != nil {
		t.Fatal(err)
	}
	end := "/api/cloud/sandboxes/" + rows[0].ID + "/kill"
	first := f.as(f.eve, "POST", end, protocol.CloudDiskUse{Use: 1})
	if first.Code != http.StatusConflict || !strings.Contains(first.Body.String(), "Not everything in it is saved. The sandbox is paused") || strings.Contains(first.Body.String(), "zebra") {
		t.Errorf("an admin ends it: %d %s", first.Code, first.Body)
	}
	if _, err := f.store.Pool().Exec(f.ctx, `UPDATE cloud_sandboxes SET last_used_at = NOW() - INTERVAL '20 days', save_outcome = '' WHERE id = $1`, rows[0].ID); err != nil {
		t.Fatal(err)
	}
	if kept, err := svc.KeptOverview(f.ctx); err != nil || len(kept.CantSave) != 1 {
		t.Fatalf("the operator's list = %+v, %v", kept, err)
	} else if v := f.srv.sandboxView(auth.Principal{Kind: auth.PrincipalUser, UserID: f.eve}, kept.CantSave[0], true, true); v.Error != "" || v.ThreadID != "" || v.UseCount != 1 {
		t.Errorf("an operator reads %+v", v)
	}
	for _, by := range []string{"threadId=" + onCloud.ID, "projectId=" + p.ID, "q=" + onCloud.Code} {
		if rec := f.as(f.eve, "GET", "/api/cloud/sandboxes?"+by, nil); strings.Contains(rec.Body.String(), rows[0].ID) {
			t.Errorf("an admin finds it by %s: %s", by, rec.Body)
		}
	}
}

// namesAFile is a save that is refused because of a file.
type namesAFile struct{}

func (namesAFile) SaveWork(context.Context, *sandbox.Started, string) (sandbox.SavedWork, error) {
	return sandbox.SavedWork{}, sandbox.SecretsInCommits([]string{"zebra.pem"})
}
