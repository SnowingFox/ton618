package api

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// TON-593: a repository project is created without a bound computer or Cloud target (empty targetId).
// Once created, its threads, captains, and workstreams can run in Cloud OR on any local machine.
func TestRepoProjectWithoutRuntimeRunsInCloudAndOnLocalMachine(t *testing.T) {
	f := newGitFolders(t)
	_, _ = f.cloudWithFake()
	recordAutomations(t, f.srv, f.store)
	cloud, err := f.store.EnsureCloudTarget(f.ctx, f.ws)
	if err != nil {
		t.Fatal(err)
	}
	mac := f.mac(f.ada)
	macTgt, err := f.store.GetTarget(f.ctx, mac)
	if err != nil {
		t.Fatal(err)
	}

	for _, scope := range []string{"personal", "workspace"} {
		t.Run(scope, func(t *testing.T) {
			proj := f.read(f.as(f.ada, "POST", "/api/projects/scoped", map[string]any{
				"name":     "web-" + scope,
				"scope":    scope,
				"targetId": "",
				"cwd":      "",
				"repoUrl":  gitHubPrivate,
				"clone":    true,
			}), http.StatusCreated)
			if proj.TargetID != "" || proj.Cwd != "" || proj.RepoURL != gitHubPrivate || proj.LocalFolder {
				t.Fatalf("created = %+v, want empty targetId/cwd and non-local repo project", proj)
			}
			wantOnly := ""
			if scope == "personal" {
				wantOnly = f.ada
			}
			if proj.OnlyUserID != wantOnly {
				t.Fatalf("onlyUserId = %q, want %q", proj.OnlyUserID, wantOnly)
			}
			if why := proj.PlaceProblem(cloud); why != "" {
				t.Errorf("PlaceProblem(cloud) = %q, want empty", why)
			}
			if why := proj.PlaceProblem(macTgt); why != "" {
				t.Errorf("PlaceProblem(mac) = %q, want empty", why)
			}

			// Thread in Cloud AND thread on local machine.
			var cloudTh, localTh protocol.Thread
			rec := f.as(f.ada, "POST", "/api/threads", map[string]any{"projectId": proj.ID, "runOn": "cloud", "title": "cloud-th"})
			if rec.Code != http.StatusCreated || json.Unmarshal(rec.Body.Bytes(), &cloudTh) != nil || cloudTh.TargetID != cloud.ID {
				t.Fatalf("cloud thread: %d %s", rec.Code, rec.Body)
			}
			rec = f.as(f.ada, "POST", "/api/threads", map[string]any{"projectId": proj.ID, "targetId": mac, "title": "local-th"})
			if rec.Code != http.StatusCreated || json.Unmarshal(rec.Body.Bytes(), &localTh) != nil || localTh.TargetID != mac || localTh.Cwd != "" {
				t.Fatalf("local thread: %d %s (cwd=%q)", rec.Code, rec.Body, localTh.Cwd)
			}

			// Captain in Cloud AND captain on local machine.
			var cloudCap, localCap protocol.Thread
			rec = f.as(f.ada, "POST", "/api/captains", map[string]any{"projectId": proj.ID, "targetId": cloud.ID, "title": "cloud-cap"})
			if rec.Code != http.StatusCreated || json.Unmarshal(rec.Body.Bytes(), &cloudCap) != nil || cloudCap.TargetID != cloud.ID {
				t.Fatalf("cloud captain: %d %s", rec.Code, rec.Body)
			}
			rec = f.as(f.ada, "POST", "/api/captains", map[string]any{"projectId": proj.ID, "targetId": mac, "title": "local-cap"})
			if rec.Code != http.StatusCreated || json.Unmarshal(rec.Body.Bytes(), &localCap) != nil || localCap.TargetID != mac {
				t.Fatalf("local captain: %d %s", rec.Code, rec.Body)
			}

			// Workstream in Cloud AND workstream on local machine.
			rec = f.as(f.ada, "POST", "/api/workstreams", map[string]any{"projectId": proj.ID, "runOn": "cloud", "name": "cloud-ws-" + scope})
			if rec.Code != http.StatusCreated || !strings.Contains(rec.Body.String(), db.CloudTargetID(f.ws)) {
				t.Fatalf("cloud workstream: %d %s", rec.Code, rec.Body)
			}
			rec = f.as(f.ada, "POST", "/api/workstreams", map[string]any{"projectId": proj.ID, "runOn": "target", "targetId": mac, "name": "local-ws-" + scope})
			if rec.Code != http.StatusCreated || !strings.Contains(rec.Body.String(), mac) {
				t.Fatalf("local workstream: %d %s", rec.Code, rec.Body)
			}

			// Project detail & overview work without a bound machine.
			if got := f.read(f.as(f.ada, "GET", "/api/projects/"+proj.ID, nil), http.StatusOK); got.TargetID != "" || got.RunsOn == nil || !got.RunsOn.Cloud || !got.RunsOn.AnyDevice {
				t.Errorf("GET project = %+v (runsOn=%+v)", got, got.RunsOn)
			}
			if ov := f.as(f.ada, "GET", "/api/projects/"+proj.ID+"/overview", nil); ov.Code != http.StatusOK {
				t.Errorf("GET overview: %d %s", ov.Code, ov.Body)
			}
		})
	}
}
