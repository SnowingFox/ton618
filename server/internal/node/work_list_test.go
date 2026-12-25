package node

import (
	"bytes"
	"context"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/SnowingFox/ton618/server/internal/savedwork"
)

// The list of a sandbox's work comes over the real connection. A person's own device gives none (TON-362).
func TestWorkListOverWebSocket(t *testing.T) {
	hub, r := NewNodeHub("ws-1", nil), chi.NewRouter()
	hub.Mount(r)
	srv := httptest.NewServer(r)
	defer srv.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	connect := func(id, kind string) CloudSyncRuntime {
		t.Helper()
		c := NewDaemonClient(DaemonConfig{ServerWSURL: "ws" + strings.TrimPrefix(srv.URL, "http") + "/ws/nodes", NodeID: id, WorkspaceID: "ws-1", Name: id, Kind: kind})
		go func() { _ = c.RunOnce(ctx) }()
		for ctx.Err() == nil {
			if rt, ok := hub.GetNode(id); ok {
				return rt.(CloudSyncRuntime)
			}
			time.Sleep(10 * time.Millisecond)
		}
		t.Fatalf("%s did not connect", id)
		return nil
	}
	dir := t.TempDir()
	for name, text := range map[string]string{"report.csv": strings.Repeat("a,b\n", 200000), ".env": "A=1"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	box, device := connect("sandbox-1", "sandbox"), connect("device-1", "device")
	inv, err := savedwork.FetchInventory(ctx, box.CloudSync, dir)
	if err != nil || len(inv.Files.Entries) != 1 || inv.Files.Entries[0].Size != 800000 || len(inv.Files.Secret) != 1 || len(inv.Doubts()) != 0 {
		t.Fatalf("%+v, %v", inv, err)
	}
	if inv, err := savedwork.FetchInventory(ctx, device.CloudSync, dir); err == nil {
		t.Fatalf("a device lists %+v", inv)
	}
	// The work itself comes the same way, and brings back what was there.
	limit := savedwork.Limits{Bytes: 4 << 20, FileBytes: 4 << 20}
	var save bytes.Buffer
	if err := savedwork.FetchSave(ctx, box.CloudSync, dir, limit, &save); err != nil {
		t.Fatal(err)
	}
	if p, err := savedwork.CheckSave(ctx, &save, t.TempDir(), limit); err != nil || p.Complete || len(p.NotSaved) != 1 || p.NotSaved[0] != ".env" {
		t.Fatalf("%+v, %v", p, err)
	}
	if err := savedwork.FetchSave(ctx, device.CloudSync, dir, limit, &save); err == nil {
		t.Fatal("a device sends a save")
	}
}
