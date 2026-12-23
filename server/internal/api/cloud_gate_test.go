package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/config"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/sandbox"
	"github.com/SnowingFox/ton618/server/internal/sandbox/providers/fake"
	"github.com/SnowingFox/ton618/server/internal/selfupdate"
)

// Cloud for one person only: everybody else gets, on every route, the answer of a server without Cloud (TON-418).
func TestCloudOnlyForNamedPeople(t *testing.T) {
	f := newSharingFixture(t)
	ctx := context.Background()
	th, moved := f.thread("workspace", false), f.thread("workspace", false)
	type request struct {
		method, path string
		body         any
	}
	var requests []request
	ask := func(tok string) (out []string) {
		for _, r := range requests {
			rec := f.do(tok, f.teamWS.ID, r.method, r.path, r.body)
			out = append(out, fmt.Sprintf("%s %s: %d %s", r.method, r.path, rec.Code, rec.Body))
		}
		return out
	}

	svcID := fmt.Sprintf("svc_gate_%d", time.Now().UnixNano())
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
	cfg.Provider, cfg.OnlyUsers, cfg.AgentWait = "e2b", sandbox.ParseOnlyUsers(f.creator.ID), time.Second
	svc := sandbox.New(sandbox.Options{Store: f.store, Config: cfg, Scope: "gate-test", ServerWSURL: "ws://test/ws/nodes", ServerBaseURL: "https://cloud.example",
		Factories: map[sandbox.ProviderID]sandbox.DriverFactory{sandbox.ProviderFake: func(r db.CloudServiceRow) (sandbox.Driver, error) {
			if r.ID != svcID {
				return nil, errors.New("not this test's service")
			}
			return drv, nil
		}}})
	if err := svc.LoadServices(ctx); err != nil {
		t.Fatal(err)
	}
	f.srv.SetCloud(svc)
	if rec := f.do(f.creatorTok, f.teamWS.ID, "PATCH", "/api/threads/"+moved.ID, map[string]any{"runOn": "cloud"}); rec.Code != http.StatusOK {
		t.Fatalf("the named person: %d %s", rec.Code, rec.Body)
	}
	_, _ = svc.Ensure(ctx, sandbox.StartRequest{WorkspaceID: f.teamWS.ID, OwnerUserID: f.creator.ID, ThreadID: moved.ID})
	rows, _, err := f.store.ListCloudSandboxes(ctx, db.CloudSandboxFilter{WorkspaceID: f.teamWS.ID, ThreadID: moved.ID, Limit: 1})
	if err != nil || len(rows) == 0 {
		t.Fatalf("no sandbox: %v", err)
	}
	box := "/api/cloud/sandboxes/" + rows[0].ID
	requests = []request{
		{"GET", "/api/cloud", nil}, {"GET", "/api/cloud/memory", nil}, {"GET", "/api/cloud/sandboxes", nil}, {"GET", box, nil}, {"GET", box + "/events", nil}, {"GET", box + "/logs", nil},
		{"POST", box + "/resume", nil}, {"POST", box + "/pause", nil}, {"POST", box + "/kill", map[string]any{"use": 0}}, {"POST", box + "/desktop/start", nil},
		{"GET", "/api/threads/" + moved.ID + "/sandbox", nil}, {"GET", "/api/threads/" + moved.ID + "/cloud-usage", nil}, {"POST", "/api/threads/" + moved.ID + "/sandbox/wake", nil},
		{"PATCH", "/api/cloud/default-size", map[string]any{"size": "large"}}, {"PATCH", "/api/threads/" + th.ID, map[string]any{"runOn": "cloud"}},
		{"POST", "/api/threads", map[string]any{"title": "x", "runOn": "cloud"}}, {"POST", "/api/workstreams", map[string]any{"title": "x", "goal": "y"}},
	}
	if got := f.do(f.creatorTok, f.teamWS.ID, "GET", "/api/cloud", nil).Body.String(); !strings.Contains(got, `"enabled":true`) {
		t.Fatalf("off for the named person: %s", got)
	}
	gated := ask(f.adminTok)
	f.srv.SetCloud(nil)
	off := ask(f.adminTok)
	f.srv.SetCloud(svc)
	for i := range off {
		if gated[i] != off[i] && !strings.Contains(off[i], `"id":`) { // a thread that is created has an id of its own
			t.Errorf("not the answer of a server without Cloud:\n  gated %s\n  off   %s", gated[i], off[i])
		}
	}
	if strings.Contains(strings.Join(gated, "\n"), rows[0].ID+`"`) {
		t.Error("an answer names the sandbox")
	}
	if n := svc.Running(ctx, f.teamWS.ID); n > 1 {
		t.Errorf("%d sandboxes run", n)
	}
	// Events: only people who may use Cloud, and it says so when not everybody may.
	if got := f.srv.cloudMembers(ctx, f.teamWS.ID); len(got) != 1 || got[0] != f.creator.ID {
		t.Errorf("events go to %v", got)
	}
	for name, ids := range map[string][]string{"the workspace": nil, "some people": {f.creator.ID, f.viewer.ID}, "others only": {f.viewer.ID}} {
		ev := protocol.WorkspaceEvent{WorkspaceID: f.teamWS.ID, OnlyUserIDs: ids}
		f.srv.onlyWithCloud(ctx, &ev)
		if want := len(ids) != 1; ev.OnlyUserIDs == nil || (len(ev.OnlyUserIDs) == 1) != want || (want && ev.OnlyUserIDs[0] != f.creator.ID) {
			t.Errorf("an event for %s goes to %v", name, ev.OnlyUserIDs)
		}
	}
}

// TON618_CLOUD_AGENT_DIR is for sandboxes only: people's computers are still offered the release (TON-418).
func TestCloudAgentDirIsForSandboxesOnly(t *testing.T) {
	dir := t.TempDir()
	const sum = "ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad" // of "abc"
	for name, text := range map[string]string{"ton618-daemon-linux-amd64": "abc", "ton618-daemon-checksums.txt": sum + "  ton618-daemon-linux-amd64\n", "ton618-daemon-version.txt": "v0.2.8\n"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	const agent = "/api/cloud/agent/ton618-daemon?arch=amd64"
	srv := NewServer(Dependencies{Config: config.Config{PublicURL: "https://ton.example", CloudAgentDir: dir}})
	srv.daemonReleases = nil // no GitHub in tests
	h := srv.Router()
	if rec := doJSON(t, h, http.MethodGet, agent, nil); rec.Code != http.StatusOK || rec.Body.String() != "abc" || rec.Header().Get("X-Checksum-Sha256") != sum {
		t.Fatalf("a sandbox gets %d %q", rec.Code, rec.Body)
	}
	for _, q := range []string{"os=linux&arch=amd64", "os=darwin&arch=arm64"} {
		rec := doJSON(t, h, http.MethodGet, "/api/daemon/release?"+q, nil)
		if strings.Contains(rec.Body.String(), "v0.2.8") || strings.Contains(rec.Body.String(), sum) {
			t.Errorf("a computer is offered the agent for sandboxes: %s", rec.Body)
		}
	}
	if v := srv.knownDaemonVersion("linux", "amd64"); v != "" {
		t.Errorf("devices are told about %s", v)
	}
	// Without the setting both get the same, as before.
	downloads := t.TempDir()
	if err := os.Rename(dir, filepath.Join(downloads, "daemon")); err != nil {
		t.Fatal(err)
	}
	srv = NewServer(Dependencies{Config: config.Config{PublicURL: "https://ton.example", DownloadsDir: downloads}})
	srv.daemonReleases = nil
	h = srv.Router()
	if rec := doJSON(t, h, http.MethodGet, agent, nil); rec.Body.String() != "abc" {
		t.Errorf("from the downloads: %d %q", rec.Code, rec.Body)
	}
	if rel := decodeBody[selfupdate.Release](t, doJSON(t, h, http.MethodGet, "/api/daemon/release?os=linux&arch=amd64", nil)); rel.Version != "v0.2.8" {
		t.Errorf("release: %+v", rel)
	}
}
