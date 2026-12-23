package drive

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/SnowingFox/ton618/server/internal/blobstore"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/target"
)

// A copy to Drive can leave files out without an error. SandboxFilesNotInDrive names each of them (TON-362).
func TestSandboxFilesNotInDrive(t *testing.T) {
	store, ctx := openDriveTestDB(t), context.Background()
	blobs, err := blobstore.NewLocalFS(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	svc := NewService(store, blobs, Options{})
	ws, err := store.CreateWorkspace(ctx, protocol.Workspace{Name: "Left", Slug: "drive-left-" + strings.ToLower(t.Name())})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = store.Pool().Exec(context.Background(), `DELETE FROM workspaces WHERE id = $1`, ws.ID) })
	captain := func(title string) string {
		th, err := store.CreateThread(ctx, protocol.Thread{WorkspaceID: ws.ID, TargetID: db.DefaultLocalTargetID, Title: title, IsCaptain: true})
		if err != nil {
			t.Fatal(err)
		}
		return th.ID
	}
	a, b := "a", captain("B") // every case has its own A
	write := func(dir, name string) {
		p := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("text of "+name), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for name, tc := range map[string]struct {
		change func(dir, captain string)
		pushTo string // "" = no copy, "a" = the folder's captain
		fails  bool
		left   []string
	}{
		"no folder":                 {func(dir, _ string) { _ = os.RemoveAll(dir) }, "", false, nil},
		"everything is copied":      {func(dir, _ string) { write(dir, "report.md"); write(dir, "a/b.txt") }, a, false, nil},
		"no copy at all":            {func(dir, _ string) { write(dir, "report.md") }, "", false, []string{"report.md"}},
		"changed after the copy":    {func(dir, _ string) { write(dir, "synced.txt") }, "", false, []string{"synced.txt"}},
		"mirror of another captain": {func(dir, _ string) { write(dir, "report.md") }, b, false, []string{"report.md"}},
		"a link":                    {func(dir, _ string) { _ = os.Symlink("/etc/hosts", filepath.Join(dir, "hosts")) }, a, false, []string{"hosts"}},
		"a name Drive can't have":   {func(dir, _ string) { write(dir, "x/two\nlines.md"); write(dir, `back\slash.md`) }, a, false, []string{`back\slash.md`, "x/two\nlines.md"}},
		"a name Drive changes":      {func(dir, _ string) { write(dir, "trailing.md ") }, a, true, []string{"trailing.md", "trailing.md "}},
		"a folder nobody can open": {func(dir, _ string) {
			write(dir, "closed/report.md")
			_ = os.Chmod(filepath.Join(dir, "closed"), 0)
		}, a, false, []string{"closed"}},
		"a file nobody can read": {func(dir, _ string) { write(dir, "report.md"); _ = os.Chmod(filepath.Join(dir, "report.md"), 0) }, a, false, []string{"report.md"}},
		"a folder in the way": {func(dir, captain string) {
			if _, err := svc.CreateFolder(ctx, ws.ID, captain, "taken", db.DriveAuthor{Kind: "user", ID: "u"}); err != nil {
				t.Fatal(err)
			}
			write(dir, "taken")
		}, a, true, []string{"taken"}},
		"only Finder's file": {func(dir, _ string) { write(dir, ".DS_Store") }, a, false, nil},
	} {
		t.Run(name, func(t *testing.T) {
			root, a := t.TempDir(), captain("A")
			dir, tgt := filepath.Join(root, SandboxDriveDirName), target.NewLocalTarget(root, "", nil)
			if _, _, err := svc.PutFile(ctx, PutFileInput{WorkspaceID: ws.ID, CaptainID: a, Path: "synced.txt", Author: db.DriveAuthor{Kind: "user", ID: "u"}, Body: strings.NewReader("v1")}); err != nil {
				t.Fatal(err)
			}
			if _, err := svc.SyncSandboxPull(ctx, tgt, dir, ws.ID, a); err != nil {
				t.Fatal(err)
			}
			tc.change(dir, a)
			t.Cleanup(func() { _ = os.Chmod(filepath.Join(dir, "closed"), 0o755) })
			if to := tc.pushTo; to != "" {
				if to == "a" {
					to = a
				}
				if _, err := svc.SyncSandboxPush(ctx, tgt, dir, ws.ID, to, "crew", "TH-1"); (err != nil) != tc.fails {
					t.Fatalf("push: %v, want an error: %v", err, tc.fails)
				}
			}
			if left, err := SandboxFilesNotInDrive(ctx, tgt, dir); err != nil || !slices.Equal(left, tc.left) {
				t.Errorf("not in Drive: %q, %v, want %q", left, err, tc.left)
			}
		})
	}
}
