package db_test

import (
	"context"
	"os"
	"testing"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// Migration 127 (TON-511) takes open port previews back to the people of their thread, and touches nothing else.
func TestPortPreviewVisibilityMigration(t *testing.T) {
	d := openTestDB(t)
	ctx := context.Background()
	th, err := d.CreateThread(ctx, protocol.Thread{WorkspaceID: db.DefaultWorkspaceID, Title: "previews", Harness: protocol.HarnessClaudeCode})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.DeleteThread(context.Background(), th.ID) })
	rows := map[string]struct {
		kind         protocol.SandboxPreviewKind
		revoked      bool
		before, want protocol.SandboxPreviewVisibility
	}{
		"mig127-open-port":    {"port", false, "link", "workspace"},
		"mig127-own-port":     {"port", false, "private", "private"},
		"mig127-revoked-port": {"port", true, "link", "link"},
		"mig127-file":         {"html", false, "link", "link"},
	}
	for id, r := range rows {
		if _, err := d.CreateSandboxPreview(ctx, db.SandboxPreviewRow{ID: id, WorkspaceID: db.DefaultWorkspaceID, ThreadID: th.ID, Kind: r.kind, Port: 3000, Visibility: r.before}); err != nil {
			t.Fatal(err)
		}
		if r.revoked {
			if _, err := d.RevokeSandboxPreview(ctx, id); err != nil {
				t.Fatal(err)
			}
		}
	}
	sql, err := os.ReadFile("migrations/127_port_preview_visibility.sql")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.Pool().Exec(ctx, string(sql)); err != nil {
		t.Fatal(err)
	}
	for id, r := range rows {
		if got, err := d.GetSandboxPreview(ctx, id); err != nil || got.Visibility != r.want {
			t.Errorf("%s: %q, %v, want %q", id, got.Visibility, err, r.want)
		}
	}
}
