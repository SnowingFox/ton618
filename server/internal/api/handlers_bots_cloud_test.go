package api

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/config"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/node"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/sandbox"
	"github.com/SnowingFox/ton618/server/internal/target"
)

// cloudSandboxFakeRuntime stands in for a running cloud sandbox daemon registered in NodeHub
// under sandbox.NodeIDFor(sbID), running bothome shell commands inside an isolated temp HOME.
type cloudSandboxFakeRuntime struct {
	*node.EmbeddedLocalNode
	home string
}

func (r *cloudSandboxFakeRuntime) Target(protocol.ExecutionTarget) (target.ExecutionTarget, error) {
	return target.NewLocalTarget(r.home, "", map[string]string{"HOME": r.home}), nil
}

// TestBotHomeEndpointsWorkOnRunningCloudCaptainAndWorkstream verifies TON-278:
// botHomeContext uses execTargetForThread(r.Context(), bot) instead of execTargetFor(ctx, bot.TargetID),
// so /api/bots/{id}/soul, /files, and /file succeed (200 OK) on running Cloud captains and Workstreams
// instead of returning 409 sandbox_not_running, and reject symlinks with 403 symlink_rejected.
func TestBotHomeEndpointsWorkOnRunningCloudCaptainAndWorkstream(t *testing.T) {
	store := openAPITestDB(t)
	ctx := context.Background()

	ws, err := store.CreateWorkspace(ctx, protocol.Workspace{
		Name: "Cloud Bots TON278",
		Slug: "cloud-bots-" + randomHex(4),
	})
	if err != nil {
		t.Fatalf("create workspace: %v", err)
	}
	svcID := fmt.Sprintf("svc_bots_%d", time.Now().UnixNano())
	t.Cleanup(func() {
		c := context.Background()
		_, _ = store.Pool().Exec(c, `DELETE FROM cloud_sandboxes WHERE service_id = $1`, svcID)
		_, _ = store.Pool().Exec(c, `DELETE FROM cloud_services WHERE id = $1`, svcID)
		_, _ = store.Pool().Exec(c, `DELETE FROM workspaces WHERE id = $1`, ws.ID)
	})

	if _, err := store.UpsertCloudService(ctx, db.CloudServiceRow{
		ID: svcID, Name: svcID, Provider: "fake", Enabled: true, Source: "db", Config: json.RawMessage(`{}`),
	}, false); err != nil {
		t.Fatalf("upsert cloud service: %v", err)
	}
	cloudTgt, err := store.EnsureCloudTarget(ctx, ws.ID)
	if err != nil {
		t.Fatalf("EnsureCloudTarget: %v", err)
	}

	hub := node.NewNodeHub(ws.ID, nil)
	sbCfg, _ := sandbox.LoadConfig(func(string) string { return "" })
	cloudSvc := sandbox.New(sandbox.Options{Store: store, Config: sbCfg, Scope: "bots-test"})

	srv := NewServer(Dependencies{
		Config:  config.Load(),
		DB:      store,
		NodeHub: hub,
	})
	srv.workspaceID = ws.ID
	srv.userID = db.DefaultUserID
	srv.SetCloud(cloudSvc)
	router := srv.Router()

	do := func(method, path, body string) *httptest.ResponseRecorder {
		t.Helper()
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(method, path, bytes.NewBufferString(body))
		req.Header.Set(WorkspaceHeader, ws.ID)
		if body != "" {
			req.Header.Set("Content-Type", "application/json")
		}
		router.ServeHTTP(rec, req)
		return rec
	}

	cases := []struct {
		name        string
		captainKind string
	}{
		{name: "cloud_captain", captainKind: "captain"},
		{name: "cloud_workstream", captainKind: "workstream"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			bot, err := store.CreateThread(ctx, protocol.Thread{
				WorkspaceID: ws.ID,
				TargetID:    cloudTgt.ID,
				Title:       "Cloud " + tc.name,
				Harness:     protocol.HarnessClaudeCode,
				IsCaptain:   true,
				CaptainKind: tc.captainKind,
			})
			if err != nil {
				t.Fatalf("create cloud bot: %v", err)
			}

			sbID := "sb-" + tc.name + "-" + randomHex(4)
			now := time.Now().UTC()
			if _, err := store.CreateCloudSandbox(ctx, db.CloudSandboxRow{
				ID:           sbID,
				RequestID:    "req-" + sbID,
				ServiceID:    svcID,
				WorkspaceID:  ws.ID,
				ThreadID:     bot.ID,
				OwnerUserID:  db.DefaultUserID,
				Kind:         string(protocol.CloudSandboxKindThread),
				State:        protocol.CloudSandboxRunning,
				Provider:     "fake",
				ProviderRef:  "ext-" + sbID,
				LastActiveAt: &now,
			}, db.CloudEventRow{Type: "started"}); err != nil {
				t.Fatalf("CreateCloudSandbox: %v", err)
			}

			sbHome := t.TempDir()
			hub.RegisterRuntime(&cloudSandboxFakeRuntime{
				EmbeddedLocalNode: node.NewEmbeddedLocalNode(sandbox.NodeIDFor(sbID), ws.ID, "", sbHome),
				home:              sbHome,
			})

			// 1. GET /api/bots/{id}/soul must return 200 OK (NOT 409 sandbox_not_running).
			rec := do(http.MethodGet, "/api/bots/"+bot.ID+"/soul", "")
			if rec.Code != http.StatusOK {
				t.Fatalf("GET soul on running %s: got %d (%s), want 200", tc.name, rec.Code, rec.Body.String())
			}
			var soul protocol.BotSoul
			if err := json.Unmarshal(rec.Body.Bytes(), &soul); err != nil || soul.Home == "" {
				t.Fatalf("decode soul: err=%v soul=%+v", err, soul)
			}

			// 2. PUT /api/bots/{id}/soul writes cleanly into the running sandbox.
			rec = do(http.MethodPut, "/api/bots/"+bot.ID+"/soul", `{"soul":"# Updated Cloud Soul\n\nRuns in cloud sandbox."}`)
			if rec.Code != http.StatusOK {
				t.Fatalf("PUT soul on running %s: got %d (%s), want 200", tc.name, rec.Code, rec.Body.String())
			}

			// 3. GET /api/bots/{id}/files, PUT /api/bots/{id}/file, GET /api/bots/{id}/file all succeed.
			rec = do(http.MethodGet, "/api/bots/"+bot.ID+"/files", "")
			if rec.Code != http.StatusOK {
				t.Fatalf("GET files on running %s: got %d (%s), want 200", tc.name, rec.Code, rec.Body.String())
			}
			rec = do(http.MethodPut, "/api/bots/"+bot.ID+"/file", `{"path":"NOTES.md","content":"# Notes\n\nCloud note."}`)
			if rec.Code != http.StatusOK {
				t.Fatalf("PUT file on running %s: got %d (%s), want 200", tc.name, rec.Code, rec.Body.String())
			}
			rec = do(http.MethodGet, "/api/bots/"+bot.ID+"/file?path=NOTES.md", "")
			if rec.Code != http.StatusOK || !bytes.Contains(rec.Body.Bytes(), []byte("Cloud note.")) {
				t.Fatalf("GET file on running %s: got %d (%s)", tc.name, rec.Code, rec.Body.String())
			}

			// 4. Planting a symlink at SOUL.md causes GET /soul to return 403 symlink_rejected!
			outsideSecret := filepath.Join(t.TempDir(), "secret.txt")
			if err := os.WriteFile(outsideSecret, []byte("SECRET_DATA"), 0o600); err != nil {
				t.Fatal(err)
			}
			soulPath := filepath.Join(soul.Home, "SOUL.md")
			_ = os.Remove(soulPath)
			if err := os.Symlink(outsideSecret, soulPath); err != nil {
				t.Fatal(err)
			}
			rec = do(http.MethodGet, "/api/bots/"+bot.ID+"/soul", "")
			if rec.Code != http.StatusForbidden || codeOf(rec) != "symlink_rejected" {
				t.Fatalf("GET soul with symlink: got %d (%s), want 403 symlink_rejected", rec.Code, rec.Body.String())
			}
			if bytes.Contains(rec.Body.Bytes(), []byte("SECRET_DATA")) {
				t.Fatalf("symlink exfiltrated host file contents!")
			}
		})
	}
}
