package db

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
)

// ErrProjectInUse: somebody else has something in the project, so only an admin deletes it (TON-526).
var ErrProjectInUse = errors.New("other people use this project")

// ProjectContents counts what is deleted with a project. Its threads stay without a project, and so do the issues of a
// workstream (trigger ton618_detach_workstream_project), which are not in Issues.
type ProjectContents struct {
	Issues      int
	Automations int
}

// othersInProject is true when somebody other than $2 has something in project $1. What nobody is known to have made counts
// as somebody else's: an issue that was imported, a thread whose person is gone. Copies of cloud work go with the project too,
// also when their thread has left it. Only admins write the instructions, the setup script, the environment and the project's
// MCP servers, so these are somebody else's unless they name $2. A location doesn't say who added it. On a
// personal computer it is the owner's. On a shared one only admins add it by hand, so it is somebody else's, unless it is
// where the project was made or a thread of the project (theirs, by then) runs there.
const othersInProject = `SELECT
	EXISTS (SELECT 1 FROM threads t WHERE t.project_id = $1 AND t.created_by_user_id IS DISTINCT FROM $2)
	OR EXISTS (SELECT 1 FROM automations a WHERE a.project_id = $1
		AND (a.created_by_user_id IS DISTINCT FROM $2 OR a.run_as_user_id IS DISTINCT FROM $2))
	OR EXISTS (SELECT 1 FROM issues i WHERE i.project_id = $1 AND NOT EXISTS (
		SELECT 1 FROM issue_events e LEFT JOIN threads t ON e.actor_kind IN ('thread', 'bot') AND t.id = e.actor_id
		WHERE e.issue_id = i.id AND e.kind = 'created'
			AND ((e.actor_kind = 'user' AND e.actor_id = $2) OR t.created_by_user_id = $2)))
	OR EXISTS (SELECT 1 FROM projects p WHERE p.id = $1 AND (btrim(p.instructions) <> '' OR btrim(p.setup_script) <> ''))
	OR EXISTS (SELECT 1 FROM environments e JOIN environment_versions v ON v.environment_id = e.id
		WHERE e.project_id = $1 AND v.author NOT IN ('system', $2)) -- 'system' made the default one
	OR EXISTS (SELECT 1 FROM mcp_servers m WHERE m.project_id = $1 AND m.owner_user_id <> $2)
	OR EXISTS (SELECT 1 FROM cloud_sync_uploads u WHERE u.project_id = $1 AND u.user_id NOT IN ('', $2) AND u.expires_at > now())
	OR EXISTS (SELECT 1 FROM cloud_folder_copies c WHERE c.project_id = $1 AND c.owner_user_id NOT IN ('', $2))
	OR EXISTS (SELECT 1 FROM cloud_save_threads c JOIN cloud_save_threads o ON o.save_id = c.save_id JOIN threads t ON t.id = o.thread_id
		WHERE c.project_id = $1 AND t.created_by_user_id IS DISTINCT FROM $2)
	OR EXISTS (SELECT 1 FROM (
			SELECT target_id, TRUE AS home FROM projects WHERE id = $1
			UNION ALL SELECT target_id, FALSE FROM project_checkouts WHERE project_id = $1
			UNION ALL SELECT p.target_id, FALSE FROM project_folder_paths p JOIN project_folders f ON f.id = p.folder_id WHERE f.project_id = $1
		) l JOIN execution_targets x ON x.id = l.target_id JOIN nodes n ON n.id = x.node_id
		WHERE CASE WHEN n.access = 'personal' AND NOT n.selected_members AND n.owner_user_id <> '' THEN n.owner_user_id <> $2
			ELSE NOT l.home AND NOT EXISTS (SELECT 1 FROM projects WHERE id = $1 AND target_id = l.target_id)
				AND NOT EXISTS (SELECT 1 FROM threads WHERE project_id = $1 AND target_id = l.target_id) END)`

// projectDeletableBy checks what a person who isn't an admin needs to delete a project: it is personal and theirs, or they
// made it and nobody else has anything in it. ErrNotFound when they made neither.
func projectDeletableBy(ctx context.Context, tx pgx.Tx, id, person string) error {
	var only, maker string
	if err := tx.QueryRow(ctx, `SELECT only_user_id, created_by_user_id FROM projects WHERE id = $1`, id).Scan(&only, &maker); err != nil {
		return mapNotFound(err)
	}
	if person != "" && only == person {
		return nil
	}
	if person == "" || only != "" || maker != person {
		return ErrNotFound
	}
	var others bool
	if err := tx.QueryRow(ctx, othersInProject, id, person).Scan(&others); err != nil {
		return fmt.Errorf("who uses the project: %w", err)
	}
	if others {
		return ErrProjectInUse
	}
	return nil
}

// LookAtProjectDeletion says what would go with a project if person deleted it now (nil = an admin), or why they may not
// (projectDeletableBy). Both are of the same moment. DeleteProjectAs asks again in the step that deletes.
func (d *DB) LookAtProjectDeletion(ctx context.Context, id string, person *string) (ProjectContents, error) {
	var c ProjectContents
	err := pgx.BeginTxFunc(ctx, d.pool, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		if person != nil {
			if err := projectDeletableBy(ctx, tx, id, *person); err != nil {
				return err
			}
		}
		if err := tx.QueryRow(ctx, `SELECT (SELECT COUNT(*) FROM issues i WHERE i.project_id = $1
				AND i.workstream_id IS NULL AND NOT EXISTS (SELECT 1 FROM threads t WHERE t.id = i.captain_id AND t.captain_kind = 'workstream')),
			(SELECT COUNT(*) FROM automations WHERE project_id = $1)`, id).Scan(&c.Issues, &c.Automations); err != nil {
			return fmt.Errorf("count project contents: %w", err)
		}
		return nil
	})
	return c, err
}

// DeleteProject removes a project. When it was the workspace's last project on its repository,
// the repository's cloud snapshots go with it (TON-212): the rows now, the snapshots at their
// services through the reconciler's delete queue. It is refused with *SharedWorkUnsavedError while work of its threads is only
// on a disk that several of them share. proofs: the saves of such disks made for this deletion.
func (d *DB) DeleteProject(ctx context.Context, id string, proofs ...CloudSaveProof) error {
	return d.deleteProject(ctx, id, nil, proofs)
}

// DeleteProjectAs is DeleteProject by a person who isn't an admin (projectDeletableBy).
func (d *DB) DeleteProjectAs(ctx context.Context, id, person string, proofs ...CloudSaveProof) error {
	return d.deleteProject(ctx, id, &person, proofs)
}

func (d *DB) deleteProject(ctx context.Context, id string, person *string, proofs []CloudSaveProof) error {
	tx, err := d.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return fmt.Errorf("delete project: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	// First, so that no thread of it joins a sandbox after the look at them (JoinCloudSandbox). Whatever refers to the
	// project (a thread, an issue, a location, an automation) needs this row too: it is there before the look, or fails.
	if err := tx.QueryRow(ctx, `SELECT id FROM projects WHERE id = $1 FOR UPDATE`, id).Scan(new(string)); err != nil {
		return mapNotFound(err)
	}
	if person != nil {
		// A new version of the environment needs only the environment's row.
		if _, err := tx.Exec(ctx, `SELECT 1 FROM environments WHERE project_id = $1 FOR UPDATE`, id); err != nil {
			return fmt.Errorf("delete project: %w", err)
		}
		if err := projectDeletableBy(ctx, tx, id, *person); err != nil {
			return err
		}
	}
	if err := lockWorkOf(ctx, tx, id, `SELECT id FROM threads WHERE project_id = $1`, `SELECT id FROM issues WHERE project_id = $1`); err != nil {
		return err
	}
	if err := refuseUnsavedSharedWorkTx(ctx, tx, `t.project_id = $1`, id, proofs); err != nil {
		return err
	}
	var workspaceID, repoURL string
	if err := tx.QueryRow(ctx, `DELETE FROM projects WHERE id = $1 RETURNING workspace_id, repo_url`, id).Scan(&workspaceID, &repoURL); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		return fmt.Errorf("delete project: %w", err)
	}
	if err := releaseCloudSnapshotsTx(ctx, tx, workspaceID, repoURL, ""); err != nil {
		return fmt.Errorf("delete project: release cloud snapshots: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("delete project: %w", err)
	}
	return nil
}
