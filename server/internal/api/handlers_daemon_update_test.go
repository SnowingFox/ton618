package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/config"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/node"
	"github.com/SnowingFox/ton618/server/internal/selfupdate"
)

// GET /api/daemon/release answers with this server's own daemon builds when it hosts them,
// else the cached GitHub release (one GitHub request for every device).
func TestDaemonReleaseEndpoint(t *testing.T) {
	var ghCalls atomic.Int32
	gh := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ghCalls.Add(1)
		fmt.Fprint(w, `{"tag_name":"v0.2.2","html_url":"https://github.com/o/r/releases/tag/v0.2.2","assets":[
			{"name":"galaxia-daemon-linux-arm64","browser_download_url":"https://github.com/o/r/releases/download/v0.2.2/galaxia-daemon-linux-arm64","digest":"sha256:abc"},
			{"name":"galaxia-daemon-checksums.txt","browser_download_url":"https://github.com/o/r/releases/download/v0.2.2/galaxia-daemon-checksums.txt"}]}`)
	}))
	defer gh.Close()
	srv := NewServer(Dependencies{Config: config.Config{PublicURL: "https://galaxia.example"}})
	srv.daemonReleases.github.APIBase = gh.URL
	h := srv.Router()

	rec := doJSON(t, h, http.MethodGet, "/api/daemon/release?os=linux&arch=arm64", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("release: %d %s", rec.Code, rec.Body.String())
	}
	rel := decodeBody[selfupdate.Release](t, rec)
	if rel.Version != "v0.2.2" || rel.AssetName != "galaxia-daemon-linux-arm64" || rel.SHA256 != "abc" || rel.Source != "github" {
		t.Fatalf("release = %+v", rel)
	}
	rec = doJSON(t, h, http.MethodGet, "/api/daemon/release?os=darwin&arch=arm64", nil)
	if rel := decodeBody[selfupdate.Release](t, rec); rel.URL != "" || rel.Version != "v0.2.2" || rel.Message == "" {
		t.Fatalf("missing platform = %+v", rel)
	}
	if ghCalls.Load() != 1 {
		t.Fatalf("GitHub asked %d times; the answer is cached", ghCalls.Load())
	}
	// Device lists read the cache only (never wait on GitHub).
	if v := srv.knownDaemonVersion("linux", "arm64"); v != "v0.2.2" {
		t.Fatalf("known version = %q", v)
	}
	slow := NewServer(Dependencies{Config: config.Config{PublicURL: "https://galaxia.example"}})
	block := make(chan struct{})
	hang := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { <-block }))
	defer hang.Close()
	defer close(block) // runs first: unblock the handler so Close can return
	slow.daemonReleases.github.APIBase = hang.URL
	start := time.Now()
	if v := slow.knownDaemonVersion("linux", "arm64"); v != "" || time.Since(start) > 200*time.Millisecond {
		t.Fatalf("known version with a hanging GitHub = %q after %s", v, time.Since(start))
	}
	if rec := doJSON(t, h, http.MethodGet, "/api/daemon/release?os=windows&arch=amd64", nil); rec.Code != http.StatusBadRequest {
		t.Fatalf("unsupported platform: %d", rec.Code)
	}

	// A server hosting its own builds offers those.
	dir := t.TempDir()
	daemonDir := filepath.Join(dir, "daemon")
	_ = os.MkdirAll(daemonDir, 0o755)
	_ = os.WriteFile(filepath.Join(daemonDir, "galaxia-daemon-linux-arm64"), []byte("bin"), 0o755)
	_ = os.WriteFile(filepath.Join(daemonDir, "galaxia-daemon-checksums.txt"), []byte(strings.Repeat("b", 64)+"  galaxia-daemon-linux-arm64\n"), 0o644)
	_ = os.WriteFile(filepath.Join(daemonDir, "galaxia-daemon-version.txt"), []byte("v0.2.3-internal.1\n"), 0o644)
	own := NewServer(Dependencies{Config: config.Config{PublicURL: "https://int.example", DownloadsDir: dir}})
	rel = decodeBody[selfupdate.Release](t, doJSON(t, own.Router(), http.MethodGet, "/api/daemon/release?os=linux&arch=arm64", nil))
	if rel.Source != "server" || rel.Version != "v0.2.3-internal.1" || rel.URL != "https://int.example/downloads/daemon/galaxia-daemon-linux-arm64" {
		t.Fatalf("own release = %+v", rel)
	}
}

// A daemon reports its update state over node.event; the device row shows it with its version,
// and "Update now" reaches the daemon (owner or admin only).
func TestDeviceUpdateStateAndUpdateNow(t *testing.T) {
	srv, h, _, _, store := newDevicesTestServer(t)
	srv.daemonReleases = nil // no GitHub in tests
	hub := srv.nodeHub
	hub.SetFrameHandler(srv.HandleNodeFrame)
	ts := httptest.NewServer(h)
	defer ts.Close()

	ctx := context.Background()
	nodeID := "device-t198-" + strings.ReplaceAll(uuid.NewString(), "-", "")[:16]
	if _, err := store.CreatePairedDevice(ctx, db.PairedDeviceRow{NodeID: nodeID, Name: "Laptop", Hostname: "lap", OS: "linux", Arch: "amd64",
		Kind: "device", Access: "personal", OwnerUserID: db.DefaultUserID}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = store.Pool().Exec(context.Background(), `DELETE FROM nodes WHERE id = $1`, nodeID) })

	// Offline: no update action.
	if rec := doJSON(t, h, http.MethodPost, "/api/devices/"+nodeID+"/update", nil); rec.Code != http.StatusConflict {
		t.Fatalf("offline update: %d %s", rec.Code, rec.Body.String())
	}

	var asked atomic.Int32
	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	client := node.NewDaemonClient(node.DaemonConfig{
		ServerWSURL: "ws" + strings.TrimPrefix(ts.URL, "http") + "/ws/nodes",
		NodeID:      nodeID, Kind: "device", Version: "v0.2.1", RunsAs: "service", UpdateMode: "auto",
		Token: "ton_nt_test", Logger: discardLogger(),
		OnUpdateCheck: func(req node.UpdateCheckPayload) node.UpdateCheckResultPayload {
			asked.Add(1)
			if req.RequestedBy == "" {
				t.Error("update check without the requesting user")
			}
			return node.UpdateCheckResultPayload{Accepted: true, Mode: "auto", State: "checking"}
		},
	})
	go func() { _ = client.RunWithReconnect(runCtx) }()
	waitFor(t, func() bool { return client.Connected() })

	device := findDevice(t, h, nodeID)
	if !device.Online || device.Version != "v0.2.1" || device.Update == nil || device.Update.Mode != "auto" || !device.Update.CanUpdate {
		t.Fatalf("device = %+v update = %+v", device, device.Update)
	}

	// The daemon reports an update it found.
	client.SendEvent("update.status", map[string]any{"state": "available", "mode": "auto", "current": "v0.2.1", "latest": "v0.2.2", "version": "v0.2.2", "at": time.Now().UTC().Format(time.RFC3339Nano)})
	waitFor(t, func() bool {
		d := findDevice(t, h, nodeID)
		return d.Update != nil && d.Update.State == "available" && d.Update.Latest == "v0.2.2"
	})

	rec := doJSON(t, h, http.MethodPost, "/api/devices/"+nodeID+"/update", nil)
	if rec.Code != http.StatusAccepted {
		t.Fatalf("update now: %d %s", rec.Code, rec.Body.String())
	}
	if d := decodeBody[pairedDevice](t, rec); d.Update == nil || d.Update.State != "checking" {
		t.Fatalf("after update now = %+v", d.Update)
	}
	if asked.Load() != 1 {
		t.Fatalf("daemon asked %d times", asked.Load())
	}

	// A report from an older version (before the restart) does not stick to the new one.
	srv.deviceUpdates.put(nodeID, deviceUpdate{State: "installed", Current: "v0.2.0"})
	if d := findDevice(t, h, nodeID); d.Update != nil && d.Update.State == "installed" {
		t.Fatalf("stale report shown: %+v", d.Update)
	}
}

// Only the device's owner (personal) or an admin (shared) may ask for an update; a daemon that
// does not update itself is refused with a reason.
func TestDeviceUpdatePermissionsAndModes(t *testing.T) {
	store := openAPITestDB(t)
	member := memberAuth{fakeNodeAuth{NoopAuthenticator: auth.NoopAuthenticator{WorkspaceID: db.DefaultWorkspaceID, UserID: "usr-t198-member"}}}
	hub := node.NewNodeHub(db.DefaultWorkspaceID, nil)
	srv := NewServer(Dependencies{Config: config.Config{PublicURL: "https://galaxia.example"}, DB: store, NodeHub: hub, Auth: &member})
	srv.daemonReleases = nil
	hub.SetFrameHandler(srv.HandleNodeFrame)
	h := srv.Router()
	ts := httptest.NewServer(h)
	defer ts.Close()
	ctx := context.Background()

	shared := "device-t198s-" + strings.ReplaceAll(uuid.NewString(), "-", "")[:16]
	if _, err := store.CreatePairedDevice(ctx, db.PairedDeviceRow{NodeID: shared, Name: "Shared box", OS: "linux", Arch: "amd64",
		Kind: "device", Access: "shared", OwnerUserID: "usr-t198-someone-else"}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = store.Pool().Exec(context.Background(), `DELETE FROM nodes WHERE id = $1`, shared) })
	if rec := doJSON(t, h, http.MethodPost, "/api/devices/"+shared+"/update", nil); rec.Code != http.StatusForbidden {
		t.Fatalf("member updating a shared device: %d %s", rec.Code, rec.Body.String())
	}

	mine := "device-t198m-" + strings.ReplaceAll(uuid.NewString(), "-", "")[:16]
	if _, err := store.CreatePairedDevice(ctx, db.PairedDeviceRow{NodeID: mine, Name: "Mine", OS: "linux", Arch: "amd64",
		Kind: "device", Access: "personal", OwnerUserID: "usr-t198-member"}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = store.Pool().Exec(context.Background(), `DELETE FROM nodes WHERE id = $1`, mine) })
	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	client := node.NewDaemonClient(node.DaemonConfig{
		ServerWSURL: "ws" + strings.TrimPrefix(ts.URL, "http") + "/ws/nodes",
		NodeID:      mine, Kind: "device", Version: "v0.2.1", RunsAs: "desktop", UpdateMode: "desktop",
		Token: "ton_nt_test", Logger: discardLogger(),
	})
	go func() { _ = client.RunWithReconnect(runCtx) }()
	waitFor(t, func() bool { return client.Connected() })
	rec := doJSON(t, h, http.MethodPost, "/api/devices/"+mine+"/update", nil)
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "desktop app") {
		t.Fatalf("desktop-managed update: %d %s", rec.Code, rec.Body.String())
	}
	if d := findDevice(t, h, mine); d.Update == nil || d.Update.CanUpdate || d.Update.Mode != "desktop" {
		t.Fatalf("desktop device update = %+v", d.Update)
	}
}

// memberAuth resolves every request as a plain member of the default workspace.
type memberAuth struct{ fakeNodeAuth }

func (m *memberAuth) Resolve(*http.Request) (auth.Principal, error) {
	return auth.Principal{Kind: auth.PrincipalUser, WorkspaceID: m.WorkspaceID, UserID: m.UserID, Role: auth.RoleMember, Scopes: []auth.Scope{auth.ScopeAll}}, nil
}

func findDevice(t *testing.T, h http.Handler, nodeID string) pairedDevice {
	t.Helper()
	rec := doJSON(t, h, http.MethodGet, "/api/devices", nil)
	var list []pairedDevice
	if err := json.Unmarshal(rec.Body.Bytes(), &list); err != nil {
		t.Fatalf("devices: %d %s", rec.Code, rec.Body.String())
	}
	for _, d := range list {
		if d.NodeID == nodeID {
			return d
		}
	}
	t.Fatalf("device %s not listed", nodeID)
	return pairedDevice{}
}

func waitFor(t *testing.T, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatal("timed out")
		}
		time.Sleep(20 * time.Millisecond)
	}
}
