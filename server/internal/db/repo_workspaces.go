package db

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

func formatTS(t time.Time) string {
	return t.UTC().Format(time.RFC3339Nano)
}

func formatOptionalTS(t *time.Time) string {
	if t == nil || t.IsZero() {
		return ""
	}
	return t.UTC().Format(time.RFC3339Nano)
}

// --- Workspaces ---

const workspaceColumns = `id, slug, name, kind, default_thread_visibility, allow_private_threads, credits_fallback, created_at, updated_at`

func scanWorkspace(row pgx.Row) (protocol.Workspace, error) {
	var ws protocol.Workspace
	var createdAt, updatedAt time.Time
	err := row.Scan(
		&ws.ID, &ws.Slug, &ws.Name, &ws.Kind, &ws.DefaultThreadVisibility,
		&ws.AllowPrivateThreads, &ws.CreditsFallback, &createdAt, &updatedAt,
	)
	if err != nil {
		return protocol.Workspace{}, mapNotFound(err)
	}
	ws.CreatedAt = formatTS(createdAt)
	ws.UpdatedAt = formatTS(updatedAt)
	return ws, nil
}

func (d *DB) CreateWorkspace(ctx context.Context, ws protocol.Workspace) (protocol.Workspace, error) {
	if ws.ID == "" {
		ws.ID = uuid.NewString()
	}
	if ws.Kind == "" {
		ws.Kind = "personal"
	}
	if ws.DefaultThreadVisibility == "" {
		ws.DefaultThreadVisibility = "workspace"
	}
	if ws.CreditsFallback == "" {
		ws.CreditsFallback = "ask_before_credits"
	}
	allowPrivate := ws.AllowPrivateThreads
	// Default allowPrivate to true for freshly constructed structs unless explicitly false on team config.
	if ws.Kind == "personal" {
		allowPrivate = true
	}
	now := time.Now().UTC()
	out, err := scanWorkspace(d.pool.QueryRow(ctx, `
		INSERT INTO workspaces (id, slug, name, kind, default_thread_visibility, allow_private_threads, credits_fallback, created_at, updated_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $8)
		RETURNING `+workspaceColumns,
		ws.ID, ws.Slug, ws.Name, ws.Kind, ws.DefaultThreadVisibility, allowPrivate, ws.CreditsFallback, now,
	))
	if err != nil {
		return protocol.Workspace{}, fmt.Errorf("create workspace: %w", err)
	}
	// Ensure a billing_accounts row exists for every workspace.
	_, _ = d.pool.Exec(ctx, `INSERT INTO billing_accounts (workspace_id, updated_at) VALUES ($1, $2) ON CONFLICT DO NOTHING`, out.ID, now)
	return out, nil
}

// CreateWorkspaceWithOwner atomically creates a workspace, adds ownerUserID as owner, and seeds its billing account.
func (d *DB) CreateWorkspaceWithOwner(ctx context.Context, ws protocol.Workspace, ownerUserID string) (protocol.Workspace, error) {
	if ws.ID == "" {
		ws.ID = uuid.NewString()
	}
	if ws.Kind == "" {
		ws.Kind = "personal"
	}
	if ws.DefaultThreadVisibility == "" {
		ws.DefaultThreadVisibility = "workspace"
	}
	if ws.CreditsFallback == "" {
		ws.CreditsFallback = "ask_before_credits"
	}
	now := time.Now().UTC()

	tx, err := d.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return protocol.Workspace{}, fmt.Errorf("begin create workspace tx: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	out, err := scanWorkspace(tx.QueryRow(ctx, `
		INSERT INTO workspaces (id, slug, name, kind, default_thread_visibility, allow_private_threads, credits_fallback, created_at, updated_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $8)
		RETURNING `+workspaceColumns,
		ws.ID, ws.Slug, ws.Name, ws.Kind, ws.DefaultThreadVisibility, ws.AllowPrivateThreads, ws.CreditsFallback, now,
	))
	if err != nil {
		return protocol.Workspace{}, fmt.Errorf("create workspace: %w", err)
	}
	if ownerUserID != "" {
		if _, err := tx.Exec(ctx, `
			INSERT INTO workspace_members (workspace_id, user_id, role, joined_at)
			VALUES ($1, $2, 'owner', $3)
			ON CONFLICT (workspace_id, user_id) DO NOTHING
		`, out.ID, ownerUserID, now); err != nil {
			return protocol.Workspace{}, fmt.Errorf("add workspace owner: %w", err)
		}
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO billing_accounts (workspace_id, updated_at)
		VALUES ($1, $2)
		ON CONFLICT (workspace_id) DO NOTHING
	`, out.ID, now); err != nil {
		return protocol.Workspace{}, fmt.Errorf("seed workspace billing: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return protocol.Workspace{}, fmt.Errorf("commit create workspace tx: %w", err)
	}
	out.Role = "owner"
	return out, nil
}

// WorkspacePatch holds optional updates to a workspace.
type WorkspacePatch struct {
	Name                    *string
	Kind                    *string
	DefaultThreadVisibility *string
	AllowPrivateThreads     *bool
	CreditsFallback         *string
}

func (d *DB) UpdateWorkspace(ctx context.Context, id string, patch WorkspacePatch) (protocol.Workspace, error) {
	now := time.Now().UTC()
	out, err := scanWorkspace(d.pool.QueryRow(ctx, `
		UPDATE workspaces SET
			name = COALESCE($2, name),
			kind = COALESCE($3, kind),
			default_thread_visibility = COALESCE($4, default_thread_visibility),
			allow_private_threads = COALESCE($5, allow_private_threads),
			credits_fallback = COALESCE($6, credits_fallback),
			updated_at = $7
		WHERE id = $1
		RETURNING `+workspaceColumns,
		id, patch.Name, patch.Kind, patch.DefaultThreadVisibility, patch.AllowPrivateThreads, patch.CreditsFallback, now,
	))
	if err != nil {
		return protocol.Workspace{}, err
	}
	return out, nil
}

func (d *DB) GetWorkspace(ctx context.Context, id string) (protocol.Workspace, error) {
	return scanWorkspace(d.pool.QueryRow(ctx, `SELECT `+workspaceColumns+` FROM workspaces WHERE id = $1`, id))
}

func (d *DB) GetWorkspaceBySlug(ctx context.Context, slug string) (protocol.Workspace, error) {
	return scanWorkspace(d.pool.QueryRow(ctx, `SELECT `+workspaceColumns+` FROM workspaces WHERE slug = $1`, slug))
}

func (d *DB) ListWorkspaces(ctx context.Context) ([]protocol.Workspace, error) {
	rows, err := d.pool.Query(ctx, `SELECT `+workspaceColumns+` FROM workspaces ORDER BY created_at ASC`)
	if err != nil {
		return nil, fmt.Errorf("list workspaces: %w", err)
	}
	defer rows.Close()

	out := make([]protocol.Workspace, 0)
	for rows.Next() {
		ws, err := scanWorkspace(rows)
		if err != nil {
			return nil, fmt.Errorf("scan workspace: %w", err)
		}
		out = append(out, ws)
	}
	return out, rows.Err()
}

// ListUserWorkspaces returns all workspaces the user belongs to, with caller's Role populated.
func (d *DB) ListUserWorkspaces(ctx context.Context, userID string) ([]protocol.Workspace, error) {
	rows, err := d.pool.Query(ctx, `
		SELECT w.id, w.slug, w.name, w.kind, w.default_thread_visibility, w.allow_private_threads,
			w.credits_fallback, w.created_at, w.updated_at, m.role
		FROM workspaces w
		INNER JOIN workspace_members m ON m.workspace_id = w.id
		WHERE m.user_id = $1
		ORDER BY m.joined_at ASC, w.created_at ASC
	`, userID)
	if err != nil {
		return nil, fmt.Errorf("list user workspaces: %w", err)
	}
	defer rows.Close()

	out := make([]protocol.Workspace, 0)
	for rows.Next() {
		var ws protocol.Workspace
		var createdAt, updatedAt time.Time
		if err := rows.Scan(
			&ws.ID, &ws.Slug, &ws.Name, &ws.Kind, &ws.DefaultThreadVisibility,
			&ws.AllowPrivateThreads, &ws.CreditsFallback, &createdAt, &updatedAt, &ws.Role,
		); err != nil {
			return nil, fmt.Errorf("scan user workspace: %w", err)
		}
		ws.CreatedAt = formatTS(createdAt)
		ws.UpdatedAt = formatTS(updatedAt)
		out = append(out, ws)
	}
	return out, rows.Err()
}

// --- Workspace Members ---

// WorkspaceMemberRow combines workspace_members with user profile columns.
type WorkspaceMemberRow struct {
	WorkspaceID string
	UserID      string
	Role        string
	Name        string
	Email       string
	AvatarURL   string
	GitHubLogin string
	JoinedAt    time.Time
}

func (d *DB) AddWorkspaceMember(ctx context.Context, workspaceID, userID, role string) error {
	if role == "" {
		role = "member"
	}
	_, err := d.pool.Exec(ctx, `
		INSERT INTO workspace_members (workspace_id, user_id, role, joined_at)
		VALUES ($1, $2, $3, NOW())
		ON CONFLICT (workspace_id, user_id) DO UPDATE SET role = EXCLUDED.role
	`, workspaceID, userID, role)
	if err != nil {
		return fmt.Errorf("add workspace member: %w", err)
	}
	return nil
}

// GetWorkspaceMemberRole returns the user's role in workspaceID or ErrNotFound if not a member.
func (d *DB) GetWorkspaceMemberRole(ctx context.Context, workspaceID, userID string) (string, error) {
	var role string
	err := d.pool.QueryRow(ctx, `
		SELECT role FROM workspace_members WHERE workspace_id = $1 AND user_id = $2
	`, workspaceID, userID).Scan(&role)
	if err != nil {
		return "", mapNotFound(err)
	}
	return role, nil
}

func (d *DB) ListWorkspaceMembers(ctx context.Context, workspaceID string) ([]WorkspaceMemberRow, error) {
	rows, err := d.pool.Query(ctx, `
		SELECT m.workspace_id, m.user_id, m.role, u.name, u.email, u.avatar_url, u.github_login, m.joined_at
		FROM workspace_members m
		INNER JOIN users u ON u.id = m.user_id
		WHERE m.workspace_id = $1
		ORDER BY m.joined_at ASC, u.id ASC
	`, workspaceID)
	if err != nil {
		return nil, fmt.Errorf("list workspace members: %w", err)
	}
	defer rows.Close()

	out := make([]WorkspaceMemberRow, 0)
	for rows.Next() {
		var m WorkspaceMemberRow
		if err := rows.Scan(&m.WorkspaceID, &m.UserID, &m.Role, &m.Name, &m.Email, &m.AvatarURL, &m.GitHubLogin, &m.JoinedAt); err != nil {
			return nil, fmt.Errorf("scan workspace member: %w", err)
		}
		m.JoinedAt = m.JoinedAt.UTC()
		out = append(out, m)
	}
	return out, rows.Err()
}

func (d *DB) SetWorkspaceMemberRole(ctx context.Context, workspaceID, userID, role string) error {
	ct, err := d.pool.Exec(ctx, `
		UPDATE workspace_members SET role = $3 WHERE workspace_id = $1 AND user_id = $2
	`, workspaceID, userID, role)
	if err != nil {
		return fmt.Errorf("set workspace member role: %w", err)
	}
	if ct.RowsAffected() == 0 {
		return ErrNotFound
	}
	// Keep users.role synced if this is the user's primary workspace.
	_, _ = d.pool.Exec(ctx, `UPDATE users SET role = $3, updated_at = NOW() WHERE id = $2 AND workspace_id = $1`, workspaceID, userID, role)
	return nil
}

// RemoveWorkspaceMember removes userID from workspaceID and, in the same transaction, takes
// back the credentials they hold there (TON-105):
//   - their API keys in the workspace are revoked (a removed member's key must stop working at
//     once, not only fail the membership check on its next use);
//   - the devices they added to it (kind device: their own computers, personal or shared) are
//     revoked with their node tokens, so the workspace no longer runs agents on a former
//     member's computer. Pool hosts are workspace infrastructure and stay.
//
// The caller disconnects the revoked devices' live daemons (node hub) and the member's sockets.
// RemoveWorkspaceMember removes userID from workspaceID, revoking the API keys they made there
// and the devices they added. removedBy is who removed them: when it's someone else (an admin),
// the removal is recorded so an invite link made before it doesn't let them back in (TON-197,
// TON-118). Leaving on your own (removedBy == userID) records nothing.
func (d *DB) RemoveWorkspaceMember(ctx context.Context, workspaceID, userID, removedBy string) error {
	tx, err := d.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return fmt.Errorf("remove workspace member: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	ct, err := tx.Exec(ctx, `DELETE FROM workspace_members WHERE workspace_id = $1 AND user_id = $2`, workspaceID, userID)
	if err != nil {
		return fmt.Errorf("remove workspace member: %w", err)
	}
	if ct.RowsAffected() == 0 {
		return ErrNotFound
	}
	if _, err := tx.Exec(ctx, `
		UPDATE api_keys SET revoked_at = NOW()
		WHERE workspace_id = $1 AND user_id = $2 AND user_id <> '' AND revoked_at IS NULL`, workspaceID, userID); err != nil {
		return fmt.Errorf("revoke removed member's api keys: %w", err)
	}
	if _, err := tx.Exec(ctx, `
		WITH revoked AS (
			UPDATE nodes SET revoked_at = COALESCE(revoked_at, NOW()), status = 'offline', updated_at = NOW()
			WHERE workspace_id = $1 AND owner_user_id = $2 AND owner_user_id <> '' AND kind IN ('device', 'ssh') AND revoked_at IS NULL
			RETURNING id
		)
		UPDATE node_tokens SET revoked_at = NOW()
		WHERE node_id IN (SELECT id FROM revoked) AND revoked_at IS NULL`, workspaceID, userID); err != nil {
		return fmt.Errorf("revoke removed member's devices: %w", err)
	}
	if removedBy != "" && removedBy != userID {
		if _, err := tx.Exec(ctx, `
			INSERT INTO workspace_member_removals (workspace_id, user_id, removed_by_user_id, removed_at)
			VALUES ($1, $2, $3, NOW())
			ON CONFLICT (workspace_id, user_id) DO UPDATE SET removed_by_user_id = EXCLUDED.removed_by_user_id, removed_at = EXCLUDED.removed_at`,
			workspaceID, userID, removedBy); err != nil {
			return fmt.Errorf("record member removal: %w", err)
		}
	}
	return tx.Commit(ctx)
}

// ListMemberDeviceIDs returns the ids of the devices (kind device) userID added to workspaceID,
// revoked ones included.
func (d *DB) ListMemberDeviceIDs(ctx context.Context, workspaceID, userID string) ([]string, error) {
	rows, err := d.pool.Query(ctx, `
		SELECT id FROM nodes WHERE workspace_id = $1 AND owner_user_id = $2 AND owner_user_id <> '' AND kind = 'device'
		ORDER BY id`, workspaceID, userID)
	if err != nil {
		return nil, fmt.Errorf("list member devices: %w", err)
	}
	defer rows.Close()
	out := []string{}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

func (d *DB) CountWorkspaceOwners(ctx context.Context, workspaceID string) (int, error) {
	var n int
	err := d.pool.QueryRow(ctx, `SELECT COUNT(*) FROM workspace_members WHERE workspace_id = $1 AND role = 'owner'`, workspaceID).Scan(&n)
	return n, err
}

// --- Workspace Invitations ---

type WorkspaceInvitationRow struct {
	ID              string
	WorkspaceID     string
	WorkspaceName   string
	WorkspaceSlug   string
	Email           string
	Role            string
	InvitedByUserID string
	InvitedByName   string
	TokenHash       string
	ExpiresAt       time.Time
	AcceptedAt      *time.Time
	RevokedAt       *time.Time
	CreatedAt       time.Time
}

func (d *DB) CreateWorkspaceInvitation(ctx context.Context, inv WorkspaceInvitationRow) (WorkspaceInvitationRow, error) {
	if inv.ID == "" {
		inv.ID = uuid.NewString()
	}
	if inv.Role == "" {
		inv.Role = "member"
	}
	inv.Email = strings.ToLower(strings.TrimSpace(inv.Email))
	now := time.Now().UTC()
	if inv.ExpiresAt.IsZero() {
		inv.ExpiresAt = now.Add(7 * 24 * time.Hour)
	}
	// Revoke any older pending invite for the same (workspace, email) so only one is active.
	_, _ = d.pool.Exec(ctx, `
		UPDATE workspace_invitations SET revoked_at = $3
		WHERE workspace_id = $1 AND lower(email) = lower($2) AND accepted_at IS NULL AND revoked_at IS NULL
	`, inv.WorkspaceID, inv.Email, now)

	_, err := d.pool.Exec(ctx, `
		INSERT INTO workspace_invitations (id, workspace_id, email, role, invited_by_user_id, token_hash, expires_at, created_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
	`, inv.ID, inv.WorkspaceID, inv.Email, inv.Role, inv.InvitedByUserID, inv.TokenHash, inv.ExpiresAt.UTC(), now)
	if err != nil {
		return WorkspaceInvitationRow{}, fmt.Errorf("create workspace invitation: %w", err)
	}
	inv.CreatedAt = now
	return d.GetWorkspaceInvitation(ctx, inv.ID)
}

func scanInvitation(row pgx.Row) (WorkspaceInvitationRow, error) {
	var inv WorkspaceInvitationRow
	err := row.Scan(
		&inv.ID, &inv.WorkspaceID, &inv.WorkspaceName, &inv.WorkspaceSlug,
		&inv.Email, &inv.Role, &inv.InvitedByUserID, &inv.InvitedByName,
		&inv.TokenHash, &inv.ExpiresAt, &inv.AcceptedAt, &inv.RevokedAt, &inv.CreatedAt,
	)
	if err != nil {
		return WorkspaceInvitationRow{}, mapNotFound(err)
	}
	inv.ExpiresAt = inv.ExpiresAt.UTC()
	inv.CreatedAt = inv.CreatedAt.UTC()
	inv.AcceptedAt = utcPtr(inv.AcceptedAt)
	inv.RevokedAt = utcPtr(inv.RevokedAt)
	return inv, nil
}

const invitationSelect = `
	SELECT i.id, i.workspace_id, w.name, w.slug, i.email, i.role,
		i.invited_by_user_id, COALESCE(u.name, ''), i.token_hash,
		i.expires_at, i.accepted_at, i.revoked_at, i.created_at
	FROM workspace_invitations i
	INNER JOIN workspaces w ON w.id = i.workspace_id
	LEFT JOIN users u ON u.id = i.invited_by_user_id
`

func (d *DB) GetWorkspaceInvitation(ctx context.Context, id string) (WorkspaceInvitationRow, error) {
	return scanInvitation(d.pool.QueryRow(ctx, invitationSelect+` WHERE i.id = $1`, id))
}

func (d *DB) ListWorkspaceInvitations(ctx context.Context, workspaceID string) ([]WorkspaceInvitationRow, error) {
	rows, err := d.pool.Query(ctx, invitationSelect+`
		WHERE i.workspace_id = $1 AND i.accepted_at IS NULL AND i.revoked_at IS NULL AND i.expires_at > NOW()
		ORDER BY i.created_at DESC
	`, workspaceID)
	if err != nil {
		return nil, fmt.Errorf("list workspace invitations: %w", err)
	}
	defer rows.Close()
	out := make([]WorkspaceInvitationRow, 0)
	for rows.Next() {
		inv, err := scanInvitation(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, inv)
	}
	return out, rows.Err()
}

func (d *DB) ListPendingInvitationsForEmail(ctx context.Context, email string) ([]WorkspaceInvitationRow, error) {
	email = strings.ToLower(strings.TrimSpace(email))
	if email == "" {
		return []WorkspaceInvitationRow{}, nil
	}
	rows, err := d.pool.Query(ctx, invitationSelect+`
		WHERE lower(i.email) = $1 AND i.accepted_at IS NULL AND i.revoked_at IS NULL AND i.expires_at > NOW()
		ORDER BY i.created_at DESC
	`, email)
	if err != nil {
		return nil, fmt.Errorf("list pending invitations: %w", err)
	}
	defer rows.Close()
	out := make([]WorkspaceInvitationRow, 0)
	for rows.Next() {
		inv, err := scanInvitation(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, inv)
	}
	return out, rows.Err()
}

// AcceptWorkspaceInvitation atomically marks the invitation accepted and adds userID to the workspace.
func (d *DB) AcceptWorkspaceInvitation(ctx context.Context, invitationID, userID, userEmail string) (WorkspaceInvitationRow, error) {
	tx, err := d.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return WorkspaceInvitationRow{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var wsID, email, role string
	err = tx.QueryRow(ctx, `
		UPDATE workspace_invitations
		SET accepted_at = NOW()
		WHERE id = $1 AND lower(email) = lower($2) AND accepted_at IS NULL AND revoked_at IS NULL AND expires_at > NOW()
		RETURNING workspace_id, email, role
	`, invitationID, strings.TrimSpace(userEmail)).Scan(&wsID, &email, &role)
	if err != nil {
		return WorkspaceInvitationRow{}, mapNotFound(err)
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO workspace_members (workspace_id, user_id, role, joined_at)
		VALUES ($1, $2, $3, NOW())
		ON CONFLICT (workspace_id, user_id) DO NOTHING
	`, wsID, userID, role); err != nil {
		return WorkspaceInvitationRow{}, fmt.Errorf("accept invitation membership: %w", err)
	}
	// An admin invited them by name again, so an earlier removal no longer stands (TON-197).
	if _, err := tx.Exec(ctx, `DELETE FROM workspace_member_removals WHERE workspace_id = $1 AND user_id = $2`, wsID, userID); err != nil {
		return WorkspaceInvitationRow{}, fmt.Errorf("clear member removal: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return WorkspaceInvitationRow{}, err
	}
	return d.GetWorkspaceInvitation(ctx, invitationID)
}

func (d *DB) RevokeWorkspaceInvitation(ctx context.Context, workspaceID, invitationID string) error {
	ct, err := d.pool.Exec(ctx, `
		UPDATE workspace_invitations SET revoked_at = NOW()
		WHERE id = $1 AND ($2 = '' OR workspace_id = $2) AND accepted_at IS NULL AND revoked_at IS NULL
	`, invitationID, workspaceID)
	if err != nil {
		return fmt.Errorf("revoke workspace invitation: %w", err)
	}
	if ct.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// --- Users ---

const userColumns = `id, workspace_id, COALESCE(default_workspace_id, workspace_id), email, name, role, avatar_url, onboarded_at, email_verified_at, created_at`

func scanUser(row pgx.Row) (protocol.User, error) {
	var u protocol.User
	var onboardedAt, emailVerifiedAt *time.Time
	var createdAt time.Time
	err := row.Scan(
		&u.ID, &u.WorkspaceID, &u.DefaultWorkspaceID, &u.Email, &u.Name, &u.Role,
		&u.AvatarURL, &onboardedAt, &emailVerifiedAt, &createdAt,
	)
	if err != nil {
		return protocol.User{}, mapNotFound(err)
	}
	u.OnboardedAt = formatOptionalTS(onboardedAt)
	u.EmailVerifiedAt = formatOptionalTS(emailVerifiedAt)
	u.CreatedAt = formatTS(createdAt)
	return u, nil
}

func (d *DB) CreateUser(ctx context.Context, u protocol.User) (protocol.User, error) {
	if u.ID == "" {
		u.ID = uuid.NewString()
	}
	if u.WorkspaceID == "" {
		u.WorkspaceID = DefaultWorkspaceID
	}
	if u.DefaultWorkspaceID == "" {
		u.DefaultWorkspaceID = u.WorkspaceID
	}
	if u.Role == "" {
		u.Role = "member"
	}
	now := time.Now().UTC()
	out, err := scanUser(d.pool.QueryRow(ctx, `
		INSERT INTO users (id, workspace_id, default_workspace_id, email, name, role, avatar_url, created_at, updated_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $8)
		RETURNING `+userColumns,
		u.ID, u.WorkspaceID, u.DefaultWorkspaceID, strings.TrimSpace(u.Email), u.Name, u.Role, u.AvatarURL, now,
	))
	if err != nil {
		return protocol.User{}, fmt.Errorf("create user: %w", err)
	}
	_, _ = d.pool.Exec(ctx, `
		INSERT INTO workspace_members (workspace_id, user_id, role, joined_at)
		VALUES ($1, $2, $3, $4)
		ON CONFLICT (workspace_id, user_id) DO NOTHING
	`, out.WorkspaceID, out.ID, out.Role, now)
	return out, nil
}

func (d *DB) GetUser(ctx context.Context, id string) (protocol.User, error) {
	return scanUser(d.pool.QueryRow(ctx, `SELECT `+userColumns+` FROM users WHERE id = $1`, id))
}

func (d *DB) GetUserByEmail(ctx context.Context, workspaceID, email string) (protocol.User, error) {
	return scanUser(d.pool.QueryRow(ctx, `
		SELECT u.id, u.workspace_id, COALESCE(u.default_workspace_id, u.workspace_id), u.email, u.name, u.role, u.avatar_url, u.onboarded_at, u.email_verified_at, u.created_at
		FROM users u
		LEFT JOIN workspace_members m ON m.user_id = u.id AND m.workspace_id = $1
		WHERE (u.workspace_id = $1 OR m.workspace_id = $1) AND lower(u.email) = lower($2)
		LIMIT 1
	`, workspaceID, strings.TrimSpace(email)))
}

func (d *DB) GetUserByEmailGlobal(ctx context.Context, email string) (protocol.User, error) {
	email = strings.TrimSpace(email)
	if email == "" {
		return protocol.User{}, ErrNotFound
	}
	return scanUser(d.pool.QueryRow(ctx, `SELECT `+userColumns+` FROM users WHERE lower(email) = lower($1) LIMIT 1`, email))
}

func (d *DB) UpdateUserProfile(ctx context.Context, userID string, name, avatarURL *string) (protocol.User, error) {
	return scanUser(d.pool.QueryRow(ctx, `
		UPDATE users SET
			name = COALESCE(NULLIF($2, ''), name),
			avatar_url = COALESCE($3, avatar_url),
			updated_at = NOW()
		WHERE id = $1
		RETURNING `+userColumns, userID, name, avatarURL))
}

func (d *DB) MarkUserOnboarded(ctx context.Context, userID string) (protocol.User, error) {
	return scanUser(d.pool.QueryRow(ctx, `
		UPDATE users SET onboarded_at = COALESCE(onboarded_at, NOW()), updated_at = NOW()
		WHERE id = $1
		RETURNING `+userColumns, userID))
}

func (d *DB) SetUserDefaultWorkspace(ctx context.Context, userID, workspaceID string) error {
	ct, err := d.pool.Exec(ctx, `
		UPDATE users SET default_workspace_id = $2, updated_at = NOW() WHERE id = $1
	`, userID, workspaceID)
	if err != nil {
		return fmt.Errorf("set user default workspace: %w", err)
	}
	if ct.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

func (d *DB) ListUsers(ctx context.Context, workspaceID string) ([]protocol.User, error) {
	rows, err := d.pool.Query(ctx, `
		SELECT u.id, u.workspace_id, COALESCE(u.default_workspace_id, u.workspace_id), u.email, u.name,
			COALESCE(m.role, u.role), u.avatar_url, u.onboarded_at, u.email_verified_at, u.created_at
		FROM workspace_members m
		INNER JOIN users u ON u.id = m.user_id
		WHERE m.workspace_id = $1
		ORDER BY m.joined_at ASC, u.id ASC
	`, workspaceID)
	if err != nil {
		return nil, fmt.Errorf("list users: %w", err)
	}
	defer rows.Close()

	out := make([]protocol.User, 0)
	for rows.Next() {
		u, err := scanUser(rows)
		if err != nil {
			return nil, fmt.Errorf("scan user: %w", err)
		}
		out = append(out, u)
	}
	return out, rows.Err()
}

// --- Nodes ---

const nodeColumns = `id, workspace_id, name, hostname, os, arch, embedded, kind, owner_user_id, access, status, version, capabilities, last_seen_at, created_at`

func scanNode(row pgx.Row) (protocol.NodeInfo, error) {
	var n protocol.NodeInfo
	var status string
	var rawCaps []byte
	var lastSeenAt, createdAt time.Time
	err := row.Scan(
		&n.ID, &n.WorkspaceID, &n.Name, &n.Hostname, &n.OS, &n.Arch, &n.Embedded,
		&n.Kind, &n.OwnerUserID, &n.Access,
		&status, &n.Version, &rawCaps, &lastSeenAt, &createdAt,
	)
	if err != nil {
		return protocol.NodeInfo{}, mapNotFound(err)
	}
	n.Status = protocol.NodeStatus(status)
	_ = json.Unmarshal(rawCaps, &n.Capabilities)
	n.LastSeenAt = formatTS(lastSeenAt)
	n.CreatedAt = formatTS(createdAt)
	return n, nil
}

func (d *DB) UpsertNode(ctx context.Context, n protocol.NodeInfo) (protocol.NodeInfo, error) {
	if n.ID == "" {
		n.ID = uuid.NewString()
	}
	if n.WorkspaceID == "" {
		n.WorkspaceID = DefaultWorkspaceID
	}
	if n.Status == "" {
		n.Status = protocol.NodeStatusOnline
	}
	if n.Kind == "" {
		if n.Embedded {
			n.Kind = "embedded"
		} else {
			n.Kind = "daemon"
		}
	}
	if n.Access == "" {
		n.Access = "personal"
	}
	caps := n.Capabilities
	if caps == nil {
		caps = []string{}
	}
	capsJSON, err := json.Marshal(caps)
	if err != nil {
		return protocol.NodeInfo{}, fmt.Errorf("marshal node capabilities: %w", err)
	}

	now := time.Now().UTC()
	out, err := scanNode(d.pool.QueryRow(ctx, `
		INSERT INTO nodes (
			id, workspace_id, name, hostname, os, arch, embedded,
			kind, owner_user_id, access,
			status, version, capabilities, last_seen_at, created_at, updated_at
		)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $14, $14)
		ON CONFLICT (id) DO UPDATE SET
			name = EXCLUDED.name,
			hostname = EXCLUDED.hostname,
			os = EXCLUDED.os,
			arch = EXCLUDED.arch,
			embedded = EXCLUDED.embedded,
			kind = CASE WHEN nodes.kind IN ('device', 'pool', 'machine') THEN nodes.kind ELSE EXCLUDED.kind END,
			owner_user_id = CASE WHEN nodes.owner_user_id <> '' THEN nodes.owner_user_id ELSE EXCLUDED.owner_user_id END,
			status = EXCLUDED.status,
			version = EXCLUDED.version,
			capabilities = EXCLUDED.capabilities,
			last_seen_at = EXCLUDED.last_seen_at,
			updated_at = EXCLUDED.updated_at
		RETURNING `+nodeColumns,
		n.ID, n.WorkspaceID, n.Name, n.Hostname, n.OS, n.Arch, n.Embedded,
		n.Kind, n.OwnerUserID, n.Access, string(n.Status), n.Version, capsJSON, now,
	))
	if err != nil {
		return protocol.NodeInfo{}, fmt.Errorf("upsert node: %w", err)
	}
	return out, nil
}

func (d *DB) GetNode(ctx context.Context, id string) (protocol.NodeInfo, error) {
	return scanNode(d.pool.QueryRow(ctx, `SELECT `+nodeColumns+` FROM nodes WHERE id = $1`, id))
}

func (d *DB) ListNodes(ctx context.Context, workspaceID string) ([]protocol.NodeInfo, error) {
	if workspaceID == "" {
		workspaceID = DefaultWorkspaceID
	}
	rows, err := d.pool.Query(ctx, `
		SELECT `+nodeColumns+`
		FROM nodes WHERE workspace_id = $1 AND revoked_at IS NULL AND kind NOT IN ('cloud', 'sandbox')
		ORDER BY embedded DESC, created_at ASC
	`, workspaceID)
	if err != nil {
		return nil, fmt.Errorf("list nodes: %w", err)
	}
	defer rows.Close()

	out := make([]protocol.NodeInfo, 0)
	for rows.Next() {
		n, err := scanNode(rows)
		if err != nil {
			return nil, fmt.Errorf("scan node: %w", err)
		}
		out = append(out, n)
	}
	return out, rows.Err()
}

func (d *DB) UpdateNodeStatus(ctx context.Context, id string, status protocol.NodeStatus) error {
	now := time.Now().UTC()
	ct, err := d.pool.Exec(ctx, `
		UPDATE nodes SET status = $2, last_seen_at = $3, updated_at = $3
		WHERE id = $1
	`, id, string(status), now)
	if err != nil {
		return fmt.Errorf("update node status: %w", err)
	}
	if ct.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

func (d *DB) DeleteNode(ctx context.Context, id string) error {
	ct, err := d.pool.Exec(ctx, `DELETE FROM nodes WHERE id = $1`, id)
	if err != nil {
		return fmt.Errorf("delete node: %w", err)
	}
	if ct.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// errSentinel keeps errors import used even if refactored.
var _ = errors.Is

// WorkspaceOwnerUserID returns the workspace's earliest owner ("" with ErrNotFound when none).
func (d *DB) WorkspaceOwnerUserID(ctx context.Context, workspaceID string) (string, error) {
	var uid string
	err := d.pool.QueryRow(ctx, `SELECT user_id FROM workspace_members
		WHERE workspace_id = $1 AND role = 'owner' ORDER BY created_at ASC, user_id ASC LIMIT 1`, workspaceID).Scan(&uid)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", ErrNotFound
	}
	if err != nil {
		return "", fmt.Errorf("workspace owner: %w", err)
	}
	return uid, nil
}
