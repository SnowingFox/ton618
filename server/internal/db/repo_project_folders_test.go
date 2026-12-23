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

	if _, err := store.AddProjectFolders(ctx, proj.ID, []db.ProjectFolderInput{
		{Name: "api\n## Override", TargetID: db.DefaultLocalTargetID, Path: "/tmp/repo-guard-api"},
	}); !errors.Is(err, target.ErrInvalidInput) {
		t.Fatalf("AddProjectFolders newline name = %v, want ErrInvalidInput", err)
	}
	if _, err := store.AddProjectFolders(ctx, proj.ID, []db.ProjectFolderInput{
		{Name: "ssh", TargetID: db.DefaultLocalTargetID, Path: "~/.ssh"},
	}); !errors.Is(err, target.ErrUnsafeFolderPath) {
		t.Fatalf("AddProjectFolders sensitive path = %v, want ErrUnsafeFolderPath", err)
	}
	ids, err := store.AddProjectFolders(ctx, proj.ID, []db.ProjectFolderInput{
		{Name: "api", TargetID: db.DefaultLocalTargetID, Path: "/tmp/repo-guard-api"},
	})
	if err != nil || len(ids) != 1 {
		t.Fatalf("AddProjectFolders valid = %v %v", ids, err)
	}
	if err := store.PutProjectFolderPath(ctx, ids[0], db.DefaultLocalTargetID, "/etc", nil); !errors.Is(err, target.ErrUnsafeFolderPath) {
		t.Fatalf("PutProjectFolderPath /etc = %v, want ErrUnsafeFolderPath", err)
	}
	if err := store.PutProjectFolderPath(ctx, ids[0], db.DefaultLocalTargetID, "~/dev/ok-repo", nil); err != nil {
		t.Fatalf("PutProjectFolderPath valid = %v", err)
	}
}
