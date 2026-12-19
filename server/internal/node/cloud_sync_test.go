package node

import (
	"context"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/SnowingFox/ton618/server/internal/blobstore"
	"github.com/SnowingFox/ton618/server/internal/cloudsync"
)

func TestRemoteDaemonCloudSyncOverWebSocket(t *testing.T) {
	hub := NewNodeHub("ws-1", nil)
	r := chi.NewRouter()
	hub.Mount(r)
	srv := httptest.NewServer(r)
	defer srv.Close()

	wsURL := "ws" + strings.TrimPrefix(srv.URL, "http") + "/ws/nodes"
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	// Start a device daemon and a sandbox daemon connected over real WebSockets.
	deviceClient := NewDaemonClient(DaemonConfig{
		ServerWSURL: wsURL,
		NodeID:      "dev-node-1",
		WorkspaceID: "ws-1",
		Name:        "Studio Mac",
		Kind:        "device",
	})
	sandboxClient := NewDaemonClient(DaemonConfig{
		ServerWSURL: wsURL,
		NodeID:      "sandbox-sbx1",
		WorkspaceID: "ws-1",
		Name:        "Cloud sandbox",
		Kind:        "sandbox",
	})
	go func() { _ = deviceClient.RunOnce(ctx) }()
	go func() { _ = sandboxClient.RunOnce(ctx) }()

	waitNode := func(id string) CloudSyncRuntime {
		t.Helper()
		deadline := time.Now().Add(5 * time.Second)
		for time.Now().Before(deadline) {
			if rt, ok := hub.GetNode(id); ok {
				if cs, ok := rt.(CloudSyncRuntime); ok {
					return cs
				}
			}
			time.Sleep(20 * time.Millisecond)
		}
		t.Fatalf("node %s did not connect", id)
		return nil
	}
	devNode := waitNode("dev-node-1")
	sbNode := waitNode("sandbox-sbx1")

	// Device folder with a normal file and a denied secret.
	srcDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(srcDir, "hello.txt"), []byte("from device\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(srcDir, ".env"), []byte("TOP_SECRET=1\n"), 0600); err != nil {
		t.Fatal(err)
	}

	blobs, err := blobstore.NewLocalFS(filepath.Join(t.TempDir(), "blobs"))
	if err != nil {
		t.Fatal(err)
	}
	uploader := &cloudsync.Uploader{Blobs: blobs, Store: cloudsync.NewMemoryUploadStore()}

	// Pull folder from device over /ws/nodes.
	pull, err := cloudsync.PullFromNode(ctx, devNode.CloudSync, uploader, cloudsync.PullRequest{
		WorkspaceID: "ws-1",
		ProjectID:   "p-1",
		ThreadID:    "th-1",
		UserID:      "u-1",
		FolderKey:   "primary",
		NodeReq:     cloudsync.Request{Kind: cloudsync.Folder, Dir: srcDir, Limits: cloudsync.Policy()},
	})
	if err != nil {
		t.Fatalf("PullFromNode: %v", err)
	}
	if pull.Summary.Files != 1 || pull.Summary.Secrets != 1 {
		t.Fatalf("unexpected pull summary: %+v", pull.Summary)
	}

	// Direction guard: device must refuse receive(Folder) over WS!
	if _, err := devNode.CloudSync(ctx, cloudsync.Request{Action: "receive", Kind: cloudsync.Folder, Dir: filepath.Join(t.TempDir(), "nope")}); err == nil {
		t.Fatal("device daemon accepted receive(Folder)")
	}

	// Push base archive into sandbox over /ws/nodes.
	sbDir := filepath.Join(t.TempDir(), "workspace", "notes")
	if _, err := cloudsync.PushToNode(ctx, sbNode.CloudSync, blobs, pull.BlobKey, "", cloudsync.Request{
		Kind:   cloudsync.Folder,
		Dir:    sbDir,
		Limits: cloudsync.Policy(),
	}); err != nil {
		t.Fatalf("PushToNode to sandbox: %v", err)
	}
	got, err := os.ReadFile(filepath.Join(sbDir, "hello.txt"))
	if err != nil || string(got) != "from device\n" {
		t.Fatalf("sandbox file = %q err=%v", string(got), err)
	}
	if _, err := os.Stat(filepath.Join(sbDir, ".env")); !os.IsNotExist(err) {
		t.Fatal("secret reached sandbox")
	}

	// Sandbox edits hello.txt -> pull change set -> apply back to device over /ws/nodes!
	if err := os.WriteFile(filepath.Join(sbDir, "hello.txt"), []byte("from cloud\n"), 0600); err != nil {
		t.Fatal(err)
	}
	chg, err := cloudsync.PullFromNode(ctx, sbNode.CloudSync, uploader, cloudsync.PullRequest{
		WorkspaceID: "ws-1",
		ProjectID:   "p-1",
		ThreadID:    "th-1",
		UserID:      "u-1",
		FolderKey:   "primary",
		NodeReq:     cloudsync.Request{Kind: cloudsync.Changes, Dir: sbDir, Limits: cloudsync.Policy()},
	})
	if err != nil {
		t.Fatalf("pull changes from sandbox: %v", err)
	}
	applyResp, err := cloudsync.PushToNode(ctx, devNode.CloudSync, blobs, chg.BlobKey, pull.BlobKey, cloudsync.Request{
		Kind:   cloudsync.Changes,
		Dir:    srcDir,
		Limits: cloudsync.Policy(),
	})
	if err != nil {
		t.Fatalf("apply changes on device: %v", err)
	}
	if applyResp.Applied.Files != 1 || len(applyResp.Applied.Conflicts) != 0 {
		t.Fatalf("unexpected applied result: %+v", applyResp.Applied)
	}
	gotBack, err := os.ReadFile(filepath.Join(srcDir, "hello.txt"))
	if err != nil || string(gotBack) != "from cloud\n" {
		t.Fatalf("device file after apply = %q err=%v", string(gotBack), err)
	}
}
