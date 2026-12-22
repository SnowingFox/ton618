package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/sandbox"
	"github.com/SnowingFox/ton618/server/internal/sandbox/providers/fake"
)

// keptWork has a workspace with Cloud on a recorded provider.
type keptWork struct {
	*sharingFixture
	drv *fake.Driver
	svc *sandbox.Service
}

type failingSaver struct{}

func (failingSaver) SaveWork(context.Context, *sandbox.Started, string) (sandbox.SavedWork, error) {
	return sandbox.SavedWork{}, errors.New("no network")
}

func newKeptWork(t *testing.T) *keptWork {
	t.Helper()
	f := newSharingFixture(t)
	ctx := context.Background()
	svcID := fmt.Sprintf("svc_kept_%d", time.Now().UnixNano())
	drv := fake.New(fake.Options{Record: true})
	t.Cleanup(drv.Close)
	if _, err := f.store.UpsertCloudService(ctx, db.CloudServiceRow{ID: svcID, Name: svcID, Provider: "fake", Enabled: true, Source: "db", Config: json.RawMessage(`{}`)}, false); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = f.store.Pool().Exec(context.Background(), `DELETE FROM cloud_sandboxes WHERE service_id = $1`, svcID)
		_, _ = f.store.Pool().Exec(context.Background(), `DELETE FROM cloud_services WHERE id = $1`, svcID)
	})
	cfg, _ := sandbox.LoadConfig(func(string) string { return "" })
	cfg.Provider, cfg.SaveRetryGap = "e2b", time.Millisecond
	svc := sandbox.New(sandbox.Options{Store: f.store, Config: cfg, Scope: svcID,
		Factories: map[sandbox.ProviderID]sandbox.DriverFactory{sandbox.ProviderFake: func(r db.CloudServiceRow) (sandbox.Driver, error) {
			if r.ID != svcID {
				return nil, errors.New("not this test's service")
			}
			return drv, nil
		}},
		ServerWSURL: "ws://test/ws/nodes", ServerBaseURL: "https://cloud.example"})
	if err := svc.LoadServices(ctx); err != nil {
		t.Fatal(err)
	}
	f.srv.SetCloud(svc)
	return &keptWork{sharingFixture: f, drv: drv, svc: svc}
}

// sandboxFor starts a sandbox for th. used: something ran in it.
func (k *keptWork) sandboxFor(th protocol.Thread, used bool) db.CloudSandboxRow {
	k.t.Helper()
	ctx := context.Background()
	st, err := k.svc.Ensure(ctx, sandbox.StartRequest{WorkspaceID: k.teamWS.ID, OwnerUserID: k.creator.ID, ThreadID: th.ID, ProjectID: th.ProjectID, SkipAgentBootstrap: true})
	if err != nil {
		k.t.Fatal(err)
	}
	if used {
		if err := k.svc.Use(ctx, st.Row.ID); err != nil {
			k.t.Fatal(err)
		}
	}
	return k.row(st.Row.ID)
}

func (k *keptWork) row(id string) db.CloudSandboxRow {
	k.t.Helper()
	r, err := k.store.GetCloudSandbox(context.Background(), id)
	if err != nil {
		k.t.Fatal(err)
	}
	return r
}

// wait polls until the sandbox is in state: some routes end it in the background.
func (k *keptWork) wait(id string, state protocol.CloudSandboxState) {
	k.t.Helper()
	for end := time.Now().Add(5 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		got := k.row(id)
		if got.State == state {
			return
		}
		if time.Now().After(end) {
			k.t.Fatalf("sandbox %s (%s), want %s", got.State, got.EndReason, state)
		}
	}
}

func (k *keptWork) as(tok, method, path string, want int) string {
	k.t.Helper()
	rec := k.do(tok, k.teamWS.ID, method, path, nil)
	if rec.Code != want {
		k.t.Fatalf("%s %s: %d %s, want %d", method, path, rec.Code, rec.Body, want)
	}
	return rec.Body.String()
}

// A thread or a captain goes together with a used sandbox only when the person says so (TON-362).
func TestDeletingAThreadAsksAboutItsSandbox(t *testing.T) {
	k := newKeptWork(t)
	for _, captain := range []bool{false, true} {
		th := k.thread("workspace", captain)
		path := "/api/threads/" + th.ID
		if captain {
			path = "/api/bots/" + th.ID
		}
		r := k.sandboxFor(th, true)
		body := k.as(k.creatorTok, http.MethodDelete, path, http.StatusConflict)
		if !strings.Contains(body, `"sandbox_has_work"`) {
			t.Fatalf("captain %v: %s", captain, body)
		}
		if _, err := k.store.GetThread(k.ctx, th.ID); err != nil || k.row(r.ID).State != protocol.CloudSandboxRunning {
			t.Fatalf("captain %v: something was deleted: %v, sandbox %s", captain, err, k.row(r.ID).State)
		}
		k.as(k.creatorTok, http.MethodDelete, path+"?deleteSandbox=true", http.StatusNoContent)
		k.wait(r.ID, protocol.CloudSandboxKilled)
	}
	unused := k.thread("workspace", false)
	r := k.sandboxFor(unused, false)
	k.as(k.creatorTok, http.MethodDelete, "/api/threads/"+unused.ID, http.StatusNoContent)
	k.wait(r.ID, protocol.CloudSandboxKilled)
}

func TestArchivingOrDeletingTheProjectKeepsTheSandbox(t *testing.T) {
	k := newKeptWork(t)
	proj, err := k.store.CreateProject(k.ctx, protocol.Project{WorkspaceID: k.teamWS.ID, Name: "Kept " + randomHex(3), TargetID: "tgt-" + k.teamWS.ID,
		Cwd: "/srv/kept", CreatedByUserID: k.creator.ID})
	if err != nil {
		t.Fatal(err)
	}
	th := k.thread("workspace", false)
	th.ProjectID = proj.ID
	r := k.sandboxFor(th, true)
	k.as(k.creatorTok, http.MethodDelete, "/api/projects/"+proj.ID, http.StatusNoContent)
	k.wait(r.ID, protocol.CloudSandboxPaused)

	archived := k.thread("workspace", false)
	if rec := k.do(k.creatorTok, k.teamWS.ID, http.MethodPatch, "/api/threads/"+archived.ID, map[string]any{"runOn": "cloud"}); rec.Code != http.StatusOK {
		t.Fatalf("move to Cloud: %d %s", rec.Code, rec.Body)
	}
	r = k.sandboxFor(archived, true)
	if rec := k.do(k.creatorTok, k.teamWS.ID, http.MethodPatch, "/api/threads/"+archived.ID, map[string]any{"archived": true}); rec.Code != http.StatusOK {
		t.Fatalf("archive: %d %s", rec.Code, rec.Body)
	}
	k.wait(r.ID, protocol.CloudSandboxPaused)
}

// End says why the sandbox is kept. The second End deletes it.
func TestEndExplainsAKeptSandbox(t *testing.T) {
	k := newKeptWork(t)
	k.svc.SetWorkSaver(failingSaver{})
	th := k.thread("workspace", false)
	r := k.sandboxFor(th, true)
	body := k.as(k.creatorTok, http.MethodPost, "/api/cloud/sandboxes/"+r.ID+"/kill", http.StatusConflict)
	if !strings.Contains(body, "Not saved: no network. The sandbox is paused and keeps the work until ") {
		t.Fatal(body)
	}
	// Everybody who reads the thread sees the date. The reason can name files, so only the owner sees it.
	date := k.row(r.ID).KeepUntil.UTC().Format("2006-01-02T15:04")
	for tok, owner := range map[string]bool{k.creatorTok: true, k.viewerTok: false} {
		body := k.as(tok, http.MethodGet, "/api/threads/"+th.ID+"/sandbox", http.StatusOK)
		if !strings.Contains(body, `"stateReason":"not_pushed"`) || !strings.Contains(body, `"keepUntil":"`+date) || strings.Contains(body, "no network") != owner {
			t.Fatalf("owner %v: %s", owner, body)
		}
	}
	k.as(k.creatorTok, http.MethodPost, "/api/cloud/sandboxes/"+r.ID+"/kill", http.StatusOK)
	k.wait(r.ID, protocol.CloudSandboxKilled)
}

// A request that may change files counts as a use before it reaches the sandbox. A read doesn't.
func TestBrowserEditsCountAsUse(t *testing.T) {
	k := newKeptWork(t)
	r := k.sandboxFor(k.thread("workspace", false), false)
	for method, want := range map[string]int64{http.MethodGet: 0, http.MethodPost: 1} {
		req, _ := http.NewRequest(method, "/", nil)
		if err := k.srv.countCloudEdit(withCloudEdit(k.ctx, req), r.ID); err != nil {
			t.Fatal(err)
		}
		if got := k.row(r.ID).UseCount; got < want || (want == 0 && got > 1) {
			t.Fatalf("%s: %d uses, want %d", method, got, want)
		}
	}
	if got := k.row(r.ID).UseCount; got != 1 {
		t.Fatalf("%d uses, want 1", got)
	}
	if _, err := k.svc.Pause(k.ctx, r.ID, sandbox.Actor{Kind: protocol.CloudActorUser}, "user"); err != nil {
		t.Fatal(err)
	}
	req, _ := http.NewRequest(http.MethodPost, "/", nil)
	if err := k.srv.countCloudEdit(withCloudEdit(k.ctx, req), r.ID); !errors.Is(err, errSandboxNotRunning) {
		t.Fatalf("an edit in a paused sandbox = %v", err)
	}
}
