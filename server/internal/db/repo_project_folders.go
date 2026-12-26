package db

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/target"
)

// Project folders (TON-194): a project is an ordered list of at most protocol.MaxProjectFolders
// local folders. The primary folder's paths are the project's own (projects.target_id + cwd, and
// project_checkouts on other machines); every other folder keeps its paths per machine in
// project_folder_paths.

// ErrTooManyFolders is returned when a project already has protocol.MaxProjectFolders folders.
var ErrTooManyFolders = fmt.Errorf("a project has at most %d folders", protocol.MaxProjectFolders)

// ProjectFolderRow is one row of project_folders with its recorded per-machine paths (extra
// folders only; the primary's paths come from the project and its checkouts).
type ProjectFolderRow struct {
	ID        string
	ProjectID string
	Position  int
	Name      string
	Primary   bool
	RepoURL   string
	Paths     []protocol.ProjectFolderPath
}

// ProjectFolderInput is one extra folder to add: its name and its path on one machine.
type ProjectFolderInput struct {
	Name     string
	TargetID string
	Path     string
	RepoURL  string
}

// ListProjectFolders returns the folders of the given projects in order (primary first, then by
// position) with their recorded paths, in two queries. A project without any row (created by a
// build that predates TON-194) has none here; callers fall back to its one implicit primary.
func (d *DB) ListProjectFolders(ctx context.Context, projectIDs []string) (map[string][]ProjectFolderRow, error) {
	out := map[string][]ProjectFolderRow{}
	if len(projectIDs) == 0 {
		return out, nil
	}
	rows, err := d.pool.Query(ctx, `
		SELECT id, project_id, position, name, is_primary, repo_url
		FROM project_folders
		WHERE project_id = ANY($1)
		ORDER BY project_id, is_primary DESC, position ASC, created_at ASC, id ASC
	`, projectIDs)
	if err != nil {
		return nil, fmt.Errorf("list project folders: %w", err)
	}
	byID := map[string]*ProjectFolderRow{}
	order := []string{}
	for rows.Next() {
		var r ProjectFolderRow
		if err := rows.Scan(&r.ID, &r.ProjectID, &r.Position, &r.Name, &r.Primary, &r.RepoURL); err != nil {
			rows.Close()
			return nil, fmt.Errorf("scan project folder: %w", err)
		}
		r.Paths = []protocol.ProjectFolderPath{}
		row := r
		byID[r.ID] = &row
		order = append(order, r.ID)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if len(order) > 0 {
		prow, err := d.pool.Query(ctx, `
			SELECT folder_id, target_id, path FROM project_folder_paths
			WHERE folder_id = ANY($1)
			ORDER BY folder_id, created_at ASC, target_id ASC
		`, order)
		if err != nil {
			return nil, fmt.Errorf("list project folder paths: %w", err)
		}
		for prow.Next() {
			var fid string
			var p protocol.ProjectFolderPath
			if err := prow.Scan(&fid, &p.TargetID, &p.Path); err != nil {
				prow.Close()
				return nil, fmt.Errorf("scan project folder path: %w", err)
			}
			if f := byID[fid]; f != nil {
				f.Paths = append(f.Paths, p)
			}
		}
		prow.Close()
		if err := prow.Err(); err != nil {
			return nil, err
		}
	}
	for _, id := range order {
		f := byID[id]
		out[f.ProjectID] = append(out[f.ProjectID], *f)
	}
	return out, nil
}

// ProjectFolders is ListProjectFolders for one project.
func (d *DB) ProjectFolders(ctx context.Context, projectID string) ([]ProjectFolderRow, error) {
	m, err := d.ListProjectFolders(ctx, []string{projectID})
	if err != nil {
		return nil, err
	}
	return m[projectID], nil
}

// ensurePrimaryFolderTx makes sure the project has its primary folder row (projects created by an
// older build have none) and returns it.
func ensurePrimaryFolderTx(ctx context.Context, tx pgx.Tx, projectID string) (string, error) {
	var id string
	err := tx.QueryRow(ctx, `SELECT id FROM project_folders WHERE project_id = $1 AND is_primary`, projectID).Scan(&id)
	if err == nil {
		return id, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return "", err
	}
	var cwd, name string
	if err := tx.QueryRow(ctx, `SELECT cwd, name FROM projects WHERE id = $1`, projectID).Scan(&cwd, &name); err != nil {
		return "", mapNotFound(err)
	}
	id = "pf-" + projectID
	if _, err := tx.Exec(ctx, `
		INSERT INTO project_folders (id, project_id, position, name, is_primary)
		VALUES ($1, $2, 0, $3, TRUE)
		ON CONFLICT (id) DO UPDATE SET is_primary = TRUE
	`, id, projectID, FolderNameFromPath(cwd, name)); err != nil {
		return "", fmt.Errorf("record primary folder: %w", err)
	}
	return id, nil
}

// EnsureProjectPrimaryFolder records the primary folder of a project (CreateProject calls it;
// also used for projects created before TON-194 that missed the backfill).
func (d *DB) EnsureProjectPrimaryFolder(ctx context.Context, projectID string) error {
	tx, err := d.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err := ensurePrimaryFolderTx(ctx, tx, projectID); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// AddProjectFolders appends extra folders to a project in order, each with its path on one
// machine, in one transaction. ErrTooManyFolders when the project would pass the limit (nothing
// is added then), ErrConflict when the project isn't what it was checked as any more.
func (d *DB) AddProjectFolders(ctx context.Context, was protocol.Project, folders []ProjectFolderInput) ([]string, error) {
	if len(folders) == 0 {
		return nil, nil
	}
	for _, f := range folders {
		if err := target.ValidateProjectFolderName(f.Name); err != nil {
			return nil, err
		}
		if strings.TrimSpace(f.Path) != "" {
			if err := target.ValidateProjectFolderPath(f.Path); err != nil {
				return nil, err
			}
		}
	}
	tx, err := d.pool.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	projectID := was.ID
	if err := lockCheckedProjectTx(ctx, tx, was); err != nil { // also one add after the other, so that the limit holds
		return nil, err
	}
	if _, err := ensurePrimaryFolderTx(ctx, tx, projectID); err != nil {
		return nil, err
	}
	var count, maxPos int
	if err := tx.QueryRow(ctx, `SELECT COUNT(*), COALESCE(MAX(position), 0) FROM project_folders WHERE project_id = $1`, projectID).Scan(&count, &maxPos); err != nil {
		return nil, err
	}
	if count+len(folders) > protocol.MaxProjectFolders {
		return nil, ErrTooManyFolders
	}
	ids := make([]string, 0, len(folders))
	now := time.Now().UTC()
	for i, f := range folders {
		id := uuid.NewString()
		if _, err := tx.Exec(ctx, `
			INSERT INTO project_folders (id, project_id, position, name, is_primary, repo_url, created_at, updated_at)
			VALUES ($1, $2, $3, $4, FALSE, $5, $6, $6)
		`, id, projectID, maxPos+1+i, strings.TrimSpace(f.Name), strings.TrimSpace(f.RepoURL), now); err != nil {
			return nil, fmt.Errorf("add project folder: %w", err)
		}
		if strings.TrimSpace(f.TargetID) != "" && strings.TrimSpace(f.Path) != "" {
			if _, err := tx.Exec(ctx, `
				INSERT INTO project_folder_paths (folder_id, target_id, path, created_at, updated_at)
				VALUES ($1, $2, $3, $4, $4)
			`, id, f.TargetID, strings.TrimSpace(f.Path), now); err != nil {
				return nil, fmt.Errorf("add project folder path: %w", err)
			}
		}
		ids = append(ids, id)
	}
	if _, err := tx.Exec(ctx, `UPDATE projects SET updated_at = $2 WHERE id = $1`, projectID, now); err != nil {
		return nil, err
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, err
	}
	return ids, nil
}

// PutProjectFolderPath records (or replaces) where an extra folder is on one machine. address, when
// given, is the Git address of the folder there, for the project's own machine: it goes with the path. ErrConflict when the
// project isn't what it was checked as any more.
func (d *DB) PutProjectFolderPath(ctx context.Context, was protocol.Project, folderID, targetID, path string, address *string) error {
	if strings.TrimSpace(folderID) == "" || strings.TrimSpace(targetID) == "" || strings.TrimSpace(path) == "" {
		return errors.New("a folder path needs a folder, a target and a path")
	}
	if err := target.ValidateProjectFolderPath(path); err != nil {
		return err
	}
	tx, err := d.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if err := lockCheckedProjectTx(ctx, tx, was); err != nil { // saveCheckedFoldersTx compares the path that was checked
		return err
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO project_folder_paths (folder_id, target_id, path)
		VALUES ($1, $2, $3)
		ON CONFLICT (folder_id, target_id) DO UPDATE SET path = EXCLUDED.path, updated_at = NOW()
	`, folderID, targetID, strings.TrimSpace(path)); err != nil {
		return fmt.Errorf("put project folder path: %w", err)
	}
	if address != nil {
		if _, err := tx.Exec(ctx, `UPDATE project_folders SET repo_url = $2, updated_at = NOW() WHERE id = $1`, folderID, strings.TrimSpace(*address)); err != nil {
			return fmt.Errorf("put project folder path: address: %w", err)
		}
	}
	return tx.Commit(ctx)
}

// DeleteProjectFolderPath forgets where an extra folder is on one machine.
func (d *DB) DeleteProjectFolderPath(ctx context.Context, folderID, targetID string) error {
	_, err := d.pool.Exec(ctx, `DELETE FROM project_folder_paths WHERE folder_id = $1 AND target_id = $2`, folderID, targetID)
	return err
}

// RemoveProjectFolder deletes an extra folder (its paths go with it; files are never touched).
// The primary can't be removed here: make another folder primary first.
func (d *DB) RemoveProjectFolder(ctx context.Context, projectID, folderID string) error {
	tx, err := d.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	// The project row lock serializes this with SwapPrimaryFolder and AddProjectFolders.
	if _, err := tx.Exec(ctx, `SELECT id FROM projects WHERE id = $1 FOR UPDATE`, projectID); err != nil {
		return mapNotFound(err)
	}
	tag, err := tx.Exec(ctx, `DELETE FROM project_folders WHERE id = $1 AND project_id = $2 AND NOT is_primary`, folderID, projectID)
	if err != nil {
		return fmt.Errorf("remove project folder: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	if _, err := tx.Exec(ctx, `UPDATE projects SET updated_at = NOW() WHERE id = $1`, projectID); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// SwapPrimaryFolder makes folderID the project's primary folder in one transaction. Its paths
// become the project's own (home target + cwd, checkouts on other machines) and the old primary's
// own paths (every member's machines) move into project_folder_paths, so nothing about either
// folder is lost: on a machine where the new primary has no path yet, the primary is "Not on" it
// and the old folder stays found where it was. homeTarget is the machine the project's home moves
// to (one where the new primary has a path). A Git address belongs to its folder: the new primary's
// becomes the project's, and the old one keeps the project's. The old primary takes the new one's
// position. The default branch is cleared here; the caller sets the new primary's current branch.
// ErrConflict when the project isn't what it was checked as any more.
func (d *DB) SwapPrimaryFolder(ctx context.Context, was protocol.Project, folderID, homeTarget string) error {
	tx, err := d.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	projectID := was.ID
	if err := lockCheckedProjectTx(ctx, tx, was); err != nil {
		return err
	}

	var oldTarget, oldCwd, oldRepo, workspaceID, onlyUserID string
	if err := tx.QueryRow(ctx, `SELECT COALESCE(target_id, ''), cwd, repo_url, workspace_id, only_user_id FROM projects WHERE id = $1`, projectID).
		Scan(&oldTarget, &oldCwd, &oldRepo, &workspaceID, &onlyUserID); err != nil {
		return mapNotFound(err)
	}
	oldID, err := ensurePrimaryFolderTx(ctx, tx, projectID)
	if err != nil {
		return err
	}
	if oldID == folderID {
		return tx.Commit(ctx)
	}
	var newPos int
	var newRepo string
	if err := tx.QueryRow(ctx, `SELECT position, repo_url FROM project_folders WHERE id = $1 AND project_id = $2`, folderID, projectID).
		Scan(&newPos, &newRepo); err != nil {
		return mapNotFound(err)
	}
	if onlyUserID != "" && oldRepo == "" {
		newRepo = "" // it runs only on its device: an address would open the cloud (TON-369)
	}

	// The old primary's paths: home + recorded checkouts.
	oldPaths := map[string]string{}
	if strings.TrimSpace(oldTarget) != "" && strings.TrimSpace(oldCwd) != "" {
		oldPaths[oldTarget] = oldCwd
	}
	// Device checkouts only: a cloud machine's checkout is per-thread scratch space, not a folder
	// anyone picked, so it is dropped rather than carried over as a folder path.
	crow, err := tx.Query(ctx, `
		SELECT c.target_id, c.path FROM project_checkouts c
		WHERE c.project_id = $1 AND NOT EXISTS (SELECT 1 FROM machines m WHERE m.target_id = c.target_id)`, projectID)
	if err != nil {
		return err
	}
	for crow.Next() {
		var t, p string
		if err := crow.Scan(&t, &p); err != nil {
			crow.Close()
			return err
		}
		if _, ok := oldPaths[t]; !ok {
			oldPaths[t] = p
		}
	}
	crow.Close()

	// The new primary's paths.
	newPaths := map[string]string{}
	prow, err := tx.Query(ctx, `SELECT target_id, path FROM project_folder_paths WHERE folder_id = $1`, folderID)
	if err != nil {
		return err
	}
	for prow.Next() {
		var t, p string
		if err := prow.Scan(&t, &p); err != nil {
			prow.Close()
			return err
		}
		newPaths[t] = p
	}
	prow.Close()
	homePath, ok := newPaths[homeTarget]
	if !ok {
		return fmt.Errorf("the folder has no path on that machine: %w", ErrNotFound)
	}

	now := time.Now().UTC()
	// Old primary → extra folder at the new primary's position, keeping its paths and repository.
	if _, err := tx.Exec(ctx, `UPDATE project_folders SET is_primary = FALSE, position = $2, repo_url = $3, updated_at = $4 WHERE id = $1`,
		oldID, newPos, oldRepo, now); err != nil {
		return fmt.Errorf("demote primary folder: %w", err)
	}
	if _, err := tx.Exec(ctx, `DELETE FROM project_folder_paths WHERE folder_id = $1`, oldID); err != nil {
		return err
	}
	for t, p := range oldPaths {
		if _, err := tx.Exec(ctx, `INSERT INTO project_folder_paths (folder_id, target_id, path) VALUES ($1, $2, $3)`, oldID, t, p); err != nil {
			return fmt.Errorf("keep old primary path: %w", err)
		}
	}
	// New primary: position 0, its paths become the project's.
	promoted, err := tx.Exec(ctx, `UPDATE project_folders SET is_primary = TRUE, position = 0, repo_url = '', updated_at = $2 WHERE id = $1`,
		folderID, now)
	if err != nil {
		return fmt.Errorf("promote folder: %w", err)
	}
	if promoted.RowsAffected() == 0 {
		return ErrNotFound
	}
	if _, err := tx.Exec(ctx, `DELETE FROM project_folder_paths WHERE folder_id = $1`, folderID); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `DELETE FROM project_checkouts WHERE project_id = $1`, projectID); err != nil {
		return err
	}
	for t, p := range newPaths {
		if t == homeTarget {
			continue
		}
		if _, err := tx.Exec(ctx, `INSERT INTO project_checkouts (project_id, target_id, path) VALUES ($1, $2, $3)`, projectID, t, p); err != nil {
			return fmt.Errorf("record checkout: %w", err)
		}
	}
	// A plain folder has no branch to carry over; the repository's default branch is re-detected.
	if _, err := tx.Exec(ctx, `UPDATE projects SET target_id = $2, cwd = $3, repo_url = $4, default_branch = '', updated_at = $5 WHERE id = $1`,
		projectID, homeTarget, homePath, newRepo, now); err != nil {
		return fmt.Errorf("move project home: %w", err)
	}
	if err := releaseCloudSnapshotsTx(ctx, tx, workspaceID, oldRepo, newRepo); err != nil {
		return fmt.Errorf("release cloud snapshots: %w", err)
	}
	return tx.Commit(ctx)
}

// FolderNameFromPath is a folder's default display name: the sanitized last path segment, else fallback.
func FolderNameFromPath(path, fallback string) string {
	p := strings.TrimRight(strings.TrimSpace(path), "/")
	if i := strings.LastIndex(p, "/"); i >= 0 {
		p = p[i+1:]
	}
	if p == "" || p == "~" {
		return target.SanitizeProjectFolderName(fallback, "folder")
	}
	return target.SanitizeProjectFolderName(p, fallback)
}
