package db

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// WorkspaceDeletion is what the caller has to clean up after DeleteWorkspace.
type WorkspaceDeletion struct {
	Members      []string // their sockets are still open
	Nodes        []string // computers that may still be connected
	Connectors   []string // chat connections: their runners have to stop
	BlobKeys     []string // files of its captains and messages
	PreviewBlobs []string
	LogoURL      string
}

// WorkspaceInUseError refuses to delete an organization (TON-622).
type WorkspaceInUseError struct{ Reason string }

const (
	WorkspaceBuiltIn      = "built_in"     // the one a server starts with
	WorkspaceOnlyOne      = "only_one"     // the person has no other
	WorkspaceWorks        = "working"      // an agent is at work, or waits for its turn
	WorkspaceSandboxes    = "sandboxes"    // a sandbox or a machine still exists at its provider
	WorkspaceSubscription = "subscription" // it is still being paid for
)

func (e *WorkspaceInUseError) Error() string { return "organization in use: " + e.Reason }

// DeleteWorkspace deletes an organization with everything in it, in one transaction (TON-622). Nobody loses their account:
// whoever has it as their home, or is signed in there, moves to another of their organizations, and gets a personal one if
// they have none. person asked for it and needs another one to go to. A sandbox service of its own stays: the operator set it
// up, and the reconciler still deletes the snapshots there. What it asked about Enterprise stays for the operator too.
func (d *DB) DeleteWorkspace(ctx context.Context, id, person string) (out WorkspaceDeletion, err error) {
	if id == DefaultWorkspaceID {
		return out, &WorkspaceInUseError{WorkspaceBuiltIn}
	}
	tx, err := d.pool.Begin(ctx)
	if err != nil {
		return out, fmt.Errorf("delete workspace: %w", err)
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()
	if _, err := tx.Exec(ctx, `SET LOCAL lock_timeout = '5s'`); err != nil {
		return out, fmt.Errorf("delete workspace: %w", err)
	}
	// With these rows locked nothing new comes into it: a member, a project or a thread needs the first, a turn the second.
	if err := tx.QueryRow(ctx, `SELECT logo_url FROM workspaces WHERE id = $1 FOR UPDATE`, id).Scan(&out.LogoURL); err != nil {
		return out, mapNotFound(err)
	}
	if _, err := tx.Exec(ctx, `SELECT 1 FROM threads WHERE workspace_id = $1 ORDER BY id FOR UPDATE`, id); err != nil {
		return out, fmt.Errorf("lock the threads of a workspace: %w", err)
	}
	if err := workspaceDeletable(ctx, tx, id, person); err != nil {
		return out, err
	}
	for _, q := range []struct {
		sql string
		to  *[]string
	}{
		{`SELECT user_id FROM workspace_members WHERE workspace_id = $1`, &out.Members},
		{`SELECT id FROM nodes WHERE workspace_id = $1 AND revoked_at IS NULL`, &out.Nodes},
		{`SELECT id FROM connectors WHERE workspace_id = $1`, &out.Connectors},
		{`SELECT blob_key FROM drive_entry_versions WHERE workspace_id = $1 AND blob_key <> ''
			UNION SELECT blob_key FROM drive_entries WHERE workspace_id = $1 AND blob_key <> ''
			UNION SELECT blob_key FROM uploaded_attachments WHERE workspace_id = $1 AND blob_key <> ''
			UNION SELECT s.copy_key FROM agent_sessions s JOIN threads t ON t.id = s.thread_id WHERE t.workspace_id = $1 AND s.copy_key <> ''`, &out.BlobKeys},
		{`SELECT DISTINCT blob_key FROM sandbox_previews WHERE workspace_id = $1 AND blob_key <> ''`, &out.PreviewBlobs},
	} {
		rows, err := tx.Query(ctx, q.sql, id)
		if err != nil {
			return out, fmt.Errorf("list what a workspace leaves: %w", err)
		}
		if *q.to, err = pgx.CollectRows(rows, pgx.RowTo[string]); err != nil {
			return out, fmt.Errorf("list what a workspace leaves: %w", err)
		}
	}
	if err := queueWorkspaceSnapshotDeletesTx(ctx, tx, id); err != nil {
		return out, err
	}
	// Threads and projects before their computers, which can't go while one of them names them. The others have no key to the
	// workspace. Model connections stay: they are a person's, for all their organizations.
	for _, table := range []string{"threads", "projects", "device_setup_keys", "uploaded_attachments", "cloud_sandboxes"} {
		where := ` WHERE workspace_id = $1`
		if table == "cloud_sandboxes" {
			where += ` AND state IN ('killed', 'failed')`
		}
		if _, err := tx.Exec(ctx, `DELETE FROM `+table+where, id); err != nil {
			return out, fmt.Errorf("delete the %s of a workspace: %w", table, err)
		}
	}
	// A sandbox has no key to the workspace, so one can have come since the look above. Without its row nobody would end it.
	if err := refuseLiveSandboxesTx(ctx, tx, id); err != nil {
		return out, err
	}
	if err := movePeopleOutTx(ctx, tx, id); err != nil {
		return out, err
	}
	if _, err := tx.Exec(ctx, `DELETE FROM workspaces WHERE id = $1`, id); err != nil {
		return out, fmt.Errorf("delete workspace: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return out, fmt.Errorf("delete workspace: %w", err)
	}
	return out, nil
}

func refuseLiveSandboxesTx(ctx context.Context, tx pgx.Tx, id string) error {
	var live bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM cloud_sandboxes WHERE workspace_id = $1 AND state NOT IN ('killed', 'failed'))
		OR EXISTS (SELECT 1 FROM machines WHERE workspace_id = $1 AND state <> 'deleted')`, id).Scan(&live); err != nil {
		return fmt.Errorf("which sandboxes a workspace has: %w", err)
	}
	if live {
		return &WorkspaceInUseError{WorkspaceSandboxes}
	}
	return nil
}

func workspaceDeletable(ctx context.Context, tx pgx.Tx, id, person string) error {
	for _, check := range []struct{ reason, sql string }{
		{WorkspaceOnlyOne, `SELECT NOT EXISTS (SELECT 1 FROM workspace_members WHERE user_id = $2 AND workspace_id <> $1)`},
		{WorkspaceWorks, `SELECT $2::text IS NOT NULL AND EXISTS (SELECT 1 FROM turns r JOIN threads t ON t.id = r.thread_id
			WHERE t.workspace_id = $1 AND r.status IN ('running', 'queued'))`},
		{WorkspaceSubscription, `SELECT $2::text IS NOT NULL AND EXISTS (SELECT 1 FROM billing_accounts
			WHERE workspace_id = $1 AND stripe_subscription_id <> '')`},
	} {
		var refused bool
		if err := tx.QueryRow(ctx, check.sql, id, person).Scan(&refused); err != nil {
			return fmt.Errorf("may a workspace be deleted: %w", err)
		}
		if refused {
			return &WorkspaceInUseError{check.reason}
		}
	}
	return refuseLiveSandboxesTx(ctx, tx, id)
}

// queueWorkspaceSnapshotDeletesTx lets the reconciler delete the snapshots at their services.
func queueWorkspaceSnapshotDeletesTx(ctx context.Context, tx pgx.Tx, id string) error {
	rows, err := tx.Query(ctx, `SELECT `+cloudSnapshotCols+cloudSnapshotFrom+` WHERE c.workspace_id = $1 FOR UPDATE OF c`, id)
	if err != nil {
		return fmt.Errorf("list the snapshots of a workspace: %w", err)
	}
	snapshots, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (CloudSnapshotRow, error) { return scanCloudSnapshot(r) })
	if err != nil {
		return fmt.Errorf("list the snapshots of a workspace: %w", err)
	}
	for _, s := range snapshots {
		if err := queueSnapshotDeletesTx(ctx, tx, id, snapshotRefs(s)); err != nil {
			return fmt.Errorf("release the snapshots of a workspace: %w", err)
		}
	}
	return nil
}

// movePeopleOutTx: the row of a person and of a session goes with the workspace it names.
func movePeopleOutTx(ctx context.Context, tx pgx.Tx, id string) error {
	// See RemoveWorkspaceMember: whether somebody has another workspace is read once nobody can take it from them.
	if _, err := tx.Exec(ctx, `SELECT 1 FROM users u WHERE u.workspace_id = $1
		OR EXISTS (SELECT 1 FROM workspace_members m WHERE m.user_id = u.id AND m.workspace_id = $1) ORDER BY u.id FOR NO KEY UPDATE`, id); err != nil {
		return fmt.Errorf("lock the people of a workspace: %w", err)
	}
	rows, err := tx.Query(ctx, `SELECT u.id, u.name FROM users u
		WHERE (u.workspace_id = $1 OR EXISTS (SELECT 1 FROM workspace_members m WHERE m.user_id = u.id AND m.workspace_id = $1)
			OR EXISTS (SELECT 1 FROM user_preferences p WHERE p.user_id = u.id AND p.workspace_id = $1)
			OR EXISTS (SELECT 1 FROM sessions s WHERE s.user_id = u.id AND $1 IN (s.workspace_id, s.active_workspace_id)))
			AND NOT EXISTS (SELECT 1 FROM workspace_members m WHERE m.user_id = u.id AND m.workspace_id <> $1)
		ORDER BY u.id`, id)
	if err != nil {
		return fmt.Errorf("who is only in this workspace: %w", err)
	}
	type human struct{ ID, Name string }
	alone, err := pgx.CollectRows(rows, pgx.RowToStructByPos[human])
	if err != nil {
		return fmt.Errorf("who is only in this workspace: %w", err)
	}
	for _, h := range alone {
		if err := giveOwnWorkspaceTx(ctx, tx, h.ID, h.Name); err != nil {
			return err
		}
	}
	// The same order as FallbackWorkspaceForUser.
	const next = `(SELECT m.workspace_id FROM workspace_members m WHERE m.user_id = %s AND m.workspace_id <> $1
		ORDER BY (m.workspace_id = COALESCE(u.default_workspace_id, '')) DESC, m.joined_at LIMIT 1)`
	for _, sql := range []string{
		`UPDATE sessions s SET workspace_id = ` + fmt.Sprintf(next, "s.user_id") + `, active_workspace_id = ` + fmt.Sprintf(next, "s.user_id") + `
			FROM users u WHERE u.id = s.user_id AND $1 IN (s.workspace_id, s.active_workspace_id)`,
		`UPDATE user_preferences p SET workspace_id = ` + fmt.Sprintf(next, "p.user_id") + ` FROM users u WHERE u.id = p.user_id AND p.workspace_id = $1`,
		`UPDATE users u SET workspace_id = ` + fmt.Sprintf(next, "u.id") + `, updated_at = NOW() WHERE u.workspace_id = $1`,
	} {
		if _, err := tx.Exec(ctx, sql, id); err != nil {
			return fmt.Errorf("move people out of a workspace: %w", err)
		}
	}
	return nil
}

// giveOwnWorkspaceTx: whoever is in no organization can't use their account.
func giveOwnWorkspaceTx(ctx context.Context, tx pgx.Tx, userID, given string) error {
	name := strings.TrimSpace(given)
	if name == "" {
		name = "User"
	}
	own := "ws-" + strings.ReplaceAll(uuid.NewString(), "-", "")[:12]
	for _, q := range []struct {
		sql  string
		args []any
	}{
		{`INSERT INTO workspaces (id, slug, name, kind, default_thread_visibility, allow_private_threads, created_at, updated_at)
			VALUES ($1, $2, $3, 'personal', 'workspace', TRUE, $4, $4)`,
			[]any{own, MakeWorkspaceSlug(name), name + "'s Workspace", time.Now().UTC()}},
		{`INSERT INTO workspace_members (workspace_id, user_id, role, joined_at) VALUES ($1, $2, 'owner', NOW())`, []any{own, userID}},
		{`INSERT INTO billing_accounts (workspace_id, updated_at) VALUES ($1, NOW()) ON CONFLICT DO NOTHING`, []any{own}},
	} {
		if _, err := tx.Exec(ctx, q.sql, q.args...); err != nil {
			return fmt.Errorf("give a person a workspace of their own: %w", err)
		}
	}
	return nil
}

// AsWorkspaceInUse returns the reason for which an organization can't be deleted, or "".
func AsWorkspaceInUse(err error) string {
	var used *WorkspaceInUseError
	if errors.As(err, &used) {
		return used.Reason
	}
	return ""
}
