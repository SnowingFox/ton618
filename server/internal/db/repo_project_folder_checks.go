package db

import (
	"context"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// CheckedFolders are a project's folders beside its primary one as they were when the cloud could
// clone every one of them (TON-369): on the project's own machine TargetID, each with its address.
type CheckedFolders struct {
	TargetID string
	Folders  []CheckedFolder
}

// CheckedFolder is one of them. Path is where it was on that machine, "" when it wasn't there.
type CheckedFolder struct{ ID, Path, RepoURL string }

// lockCheckedProjectTx locks the row of a project whose folders are about to change. What may be in it was decided for was, as
// the request read it: who sees it, its Git address and its computer. When one of them changed since, it is ErrConflict.
func lockCheckedProjectTx(ctx context.Context, tx pgx.Tx, was protocol.Project) error {
	var onlyUserID, repoURL, targetID string
	if err := tx.QueryRow(ctx, `SELECT only_user_id, repo_url, COALESCE(target_id, '') FROM projects WHERE id = $1 FOR UPDATE`, was.ID).
		Scan(&onlyUserID, &repoURL, &targetID); err != nil {
		return mapNotFound(err)
	}
	if onlyUserID != was.OnlyUserID || targetID != was.TargetID || strings.TrimSpace(repoURL) != strings.TrimSpace(was.RepoURL) {
		return ErrConflict
	}
	return nil
}

// saveCheckedFoldersTx saves the addresses in the transaction that uses them. The project row is
// locked, which every change of its folders waits for: one that was added, removed or put elsewhere
// since the check is ErrConflict.
func saveCheckedFoldersTx(ctx context.Context, tx pgx.Tx, p protocol.Project, checked CheckedFolders) error {
	rows, err := tx.Query(ctx, `
		SELECT f.id, COALESCE(fp.path, '') FROM project_folders f
		LEFT JOIN project_folder_paths fp ON fp.folder_id = f.id AND fp.target_id = $2
		WHERE f.project_id = $1 AND NOT f.is_primary`, p.ID, checked.TargetID)
	if err != nil {
		return fmt.Errorf("read checked folders: %w", err)
	}
	now := map[string]string{}
	var id, path string
	if _, err := pgx.ForEachRow(rows, []any{&id, &path}, func() error { now[id] = path; return nil }); err != nil {
		return fmt.Errorf("read checked folders: %w", err)
	}
	if p.TargetID != checked.TargetID || len(now) != len(checked.Folders) {
		return ErrConflict
	}
	for _, f := range checked.Folders {
		if at, ok := now[f.ID]; !ok || at != f.Path {
			return ErrConflict
		}
		if _, err := tx.Exec(ctx, `UPDATE project_folders SET repo_url = $2, updated_at = NOW() WHERE id = $1 AND repo_url <> $2`, f.ID, f.RepoURL); err != nil {
			return fmt.Errorf("save folder address: %w", err)
		}
	}
	return nil
}
