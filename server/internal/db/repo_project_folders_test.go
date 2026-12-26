package db_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/target"
)

// TON-262: defense in depth at the repository layer — FolderNameFromPath sanitizes hostile segments,
// and AddProjectFolders / PutProjectFolderPath reject hostile names and sensitive paths directly.
func TestProjectFolderRepoGuards(t *testing.T) {
	if got := db.FolderNameFromPath("/tmp/bad\nname`inject", "fb"); got != "bad nameinject" {
		t.Fatalf("FolderNameFromPath sanitized = %q", got)
	}
	if got := db.FolderNameFromPath("/tmp/"+strings.Repeat("z", 180), "fb"); len([]rune(got)) != target.MaxProjectFolderNameRunes {
		t.Fatalf("FolderNameFromPath len = %d, want %d", len([]rune(got)), target.MaxProjectFolderNameRunes)
	}
	if got := db.FolderNameFromPath("~", "Home\nInject"); got != "Home Inject" {
		t.Fatalf("FolderNameFromPath fallback sanitized = %q", got)
	}

	store := openIssuesTestStore(t)
	ctx := context.Background()
	proj, err := store.CreateProject(ctx, protocol.Project{
		WorkspaceID: db.DefaultWorkspaceID,
		TargetID:    db.DefaultLocalTargetID,
		Name:        "RepoGuard",
		Cwd:         "/tmp/repo-guard-primary",
	})
	if err != nil {
		t.Fatalf("create project: %v", err)
	}
	t.Cleanup(func() { _ = store.DeleteProject(context.Background(), proj.ID) })

	if _, err := store.AddProjectFolders(ctx, proj, []db.ProjectFolderInput{
		{Name: "api\n## Override", TargetID: db.DefaultLocalTargetID, Path: "/tmp/repo-guard-api"},
	}); !errors.Is(err, target.ErrInvalidInput) {
		t.Fatalf("AddProjectFolders newline name = %v, want ErrInvalidInput", err)
	}
	if _, err := store.AddProjectFolders(ctx, proj, []db.ProjectFolderInput{
		{Name: "ssh", TargetID: db.DefaultLocalTargetID, Path: "~/.ssh"},
	}); !errors.Is(err, target.ErrUnsafeFolderPath) {
		t.Fatalf("AddProjectFolders sensitive path = %v, want ErrUnsafeFolderPath", err)
	}
	ids, err := store.AddProjectFolders(ctx, proj, []db.ProjectFolderInput{
		{Name: "api", TargetID: db.DefaultLocalTargetID, Path: "/tmp/repo-guard-api"},
	})
	if err != nil || len(ids) != 1 {
		t.Fatalf("AddProjectFolders valid = %v %v", ids, err)
	}
	if err := store.PutProjectFolderPath(ctx, proj, ids[0], db.DefaultLocalTargetID, "/etc", nil); !errors.Is(err, target.ErrUnsafeFolderPath) {
		t.Fatalf("PutProjectFolderPath /etc = %v, want ErrUnsafeFolderPath", err)
	}
	if err := store.PutProjectFolderPath(ctx, proj, ids[0], db.DefaultLocalTargetID, "~/dev/ok-repo", nil); err != nil {
		t.Fatalf("PutProjectFolderPath valid = %v", err)
	}
}

// A change of a project's folders was allowed for the project as the request read it (TON-534). When somebody shared it, saved an
// address or moved it since, nothing is saved.
func TestFoldersChangeOnlyInTheProjectThatWasChecked(t *testing.T) {
	store := openIssuesTestStore(t)
	ctx := context.Background()
	for what, change := range map[string]string{
		"shared": `only_user_id = ''`, "an address": `repo_url = 'https://github.com/acme/web.git'`, "another computer": `target_id = NULL`,
	} {
		was, err := store.CreateProject(ctx, protocol.Project{WorkspaceID: db.DefaultWorkspaceID, TargetID: db.DefaultLocalTargetID, Name: "own",
			Cwd: "/tmp/own", OnlyUserID: "ada", CreatedByUserID: "ada"})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = store.DeleteProject(context.Background(), was.ID) })
		add := []db.ProjectFolderInput{{Name: "drafts", TargetID: db.DefaultLocalTargetID, Path: "/tmp/drafts"}}
		ids, err := store.AddProjectFolders(ctx, was, add)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := store.Pool().Exec(ctx, `UPDATE projects SET `+change+` WHERE id = $1`, was.ID); err != nil {
			t.Fatal(err)
		}
		_, added := store.AddProjectFolders(ctx, was, add)
		for name, err := range map[string]error{
			"add": added, "locate": store.PutProjectFolderPath(ctx, was, ids[0], db.DefaultLocalTargetID, "/tmp/other", nil),
			"make primary": store.SwapPrimaryFolder(ctx, was, ids[0], db.DefaultLocalTargetID),
		} {
			if !errors.Is(err, db.ErrConflict) {
				t.Errorf("%s after %s: %v, want a conflict", name, what, err)
			}
		}
		if rows, err := store.ProjectFolders(ctx, was.ID); err != nil || len(rows) != 2 || rows[1].Paths[0].Path != "/tmp/drafts" {
			t.Errorf("after %s: %+v (%v)", what, rows, err)
		}
	}
}
