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
)

// PlatformGitHubAppID is the github_apps row id: one platform app per server.
const PlatformGitHubAppID = "platform"

// GitHubAppRow mirrors github_apps. The *Enc fields are SecretBox-sealed.
type GitHubAppRow struct {
	AppID            int64
	Slug             string
	Name             string
	OwnerLogin       string
	OwnerType        string
	HTMLURL          string
	ClientID         string
	ClientSecretEnc  []byte
	WebhookSecretEnc []byte
	PrivateKeyEnc    []byte
	Permissions      map[string]string
	BaseURL          string // browser-facing ton618 URL the manifest's callbacks point at
	CreatedBy        string
	CreatedAt        time.Time
}

// SaveGitHubApp stores the platform app, replacing an earlier one.
func (d *DB) SaveGitHubApp(ctx context.Context, a GitHubAppRow) (GitHubAppRow, error) {
	perms := a.Permissions
	if perms == nil {
		perms = map[string]string{}
	}
	permsJSON, err := json.Marshal(perms)
	if err != nil {
		return GitHubAppRow{}, fmt.Errorf("marshal app permissions: %w", err)
	}
	if a.CreatedAt.IsZero() {
		a.CreatedAt = time.Now().UTC()
	}
	_, err = d.pool.Exec(ctx, `
		INSERT INTO github_apps (id, app_id, slug, name, owner_login, owner_type, html_url, client_id,
			client_secret_enc, webhook_secret_enc, private_key_enc, permissions, created_by, created_at, base_url)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15)
		ON CONFLICT (id) DO UPDATE SET
			app_id = EXCLUDED.app_id, slug = EXCLUDED.slug, name = EXCLUDED.name,
			owner_login = EXCLUDED.owner_login, owner_type = EXCLUDED.owner_type, html_url = EXCLUDED.html_url,
			client_id = EXCLUDED.client_id, client_secret_enc = EXCLUDED.client_secret_enc,
			webhook_secret_enc = EXCLUDED.webhook_secret_enc, private_key_enc = EXCLUDED.private_key_enc,
			permissions = EXCLUDED.permissions, created_by = EXCLUDED.created_by, created_at = EXCLUDED.created_at,
			base_url = EXCLUDED.base_url
	`, PlatformGitHubAppID, a.AppID, a.Slug, a.Name, a.OwnerLogin, a.OwnerType, a.HTMLURL, a.ClientID,
		a.ClientSecretEnc, a.WebhookSecretEnc, a.PrivateKeyEnc, permsJSON, a.CreatedBy, a.CreatedAt.UTC(), a.BaseURL)
	if err != nil {
		return GitHubAppRow{}, fmt.Errorf("save github app: %w", err)
	}
	return d.GetGitHubApp(ctx)
}

// GetGitHubApp returns the platform app (ErrNotFound when none is registered).
func (d *DB) GetGitHubApp(ctx context.Context) (GitHubAppRow, error) {
	var a GitHubAppRow
	var perms []byte
	err := d.pool.QueryRow(ctx, `
		SELECT app_id, slug, name, owner_login, owner_type, html_url, client_id, client_secret_enc,
			webhook_secret_enc, private_key_enc, permissions, created_by, created_at, base_url
		FROM github_apps WHERE id = $1
	`, PlatformGitHubAppID).Scan(&a.AppID, &a.Slug, &a.Name, &a.OwnerLogin, &a.OwnerType, &a.HTMLURL, &a.ClientID,
		&a.ClientSecretEnc, &a.WebhookSecretEnc, &a.PrivateKeyEnc, &perms, &a.CreatedBy, &a.CreatedAt, &a.BaseURL)
	if err != nil {
		return GitHubAppRow{}, mapNotFound(err)
	}
	a.Permissions = map[string]string{}
	_ = json.Unmarshal(perms, &a.Permissions)
	a.CreatedAt = a.CreatedAt.UTC()
	return a, nil
}

// DeleteGitHubApp removes the platform app and every installation synced for it.
func (d *DB) DeleteGitHubApp(ctx context.Context) error {
	tx, err := d.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	tag, err := tx.Exec(ctx, `DELETE FROM github_apps WHERE id = $1`, PlatformGitHubAppID)
	if err != nil {
		return fmt.Errorf("delete github app: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	if _, err := tx.Exec(ctx, `DELETE FROM github_installations`); err != nil {
		return fmt.Errorf("delete github installations: %w", err)
	}
	return tx.Commit(ctx)
}

// --- GitHub users and their tokens ---

// GitHubUserRow is a ton618 user linked to a GitHub account.
type GitHubUserRow struct {
	UserID      string
	WorkspaceID string
	Role        string
	Name        string
	Email       string
	AvatarURL   string
	GitHubID    int64
	GitHubLogin string
	CreatedAt   time.Time
}

const githubUserColumns = `id, workspace_id, role, name, email, avatar_url, COALESCE(github_id, 0), github_login, created_at`

func scanGitHubUser(row pgx.Row) (GitHubUserRow, error) {
	var u GitHubUserRow
	if err := row.Scan(&u.UserID, &u.WorkspaceID, &u.Role, &u.Name, &u.Email, &u.AvatarURL, &u.GitHubID, &u.GitHubLogin, &u.CreatedAt); err != nil {
		return GitHubUserRow{}, mapNotFound(err)
	}
	u.CreatedAt = u.CreatedAt.UTC()
	return u, nil
}

// GetUserByGitHubID returns the user linked to a GitHub account id.
func (d *DB) GetUserByGitHubID(ctx context.Context, githubID int64) (GitHubUserRow, error) {
	return scanGitHubUser(d.pool.QueryRow(ctx, `SELECT `+githubUserColumns+` FROM users WHERE github_id = $1`, githubID))
}

// GetGitHubUser returns a user with its GitHub link (GitHubID 0 when unlinked).
func (d *DB) GetGitHubUser(ctx context.Context, userID string) (GitHubUserRow, error) {
	return scanGitHubUser(d.pool.QueryRow(ctx, `SELECT `+githubUserColumns+` FROM users WHERE id = $1`, userID))
}

// CountGitHubUsers counts users of the workspace linked to GitHub.
func (d *DB) CountGitHubUsers(ctx context.Context, workspaceID string) (int, error) {
	var n int
	err := d.pool.QueryRow(ctx, `SELECT COUNT(*) FROM users WHERE workspace_id = $1 AND github_id IS NOT NULL`, workspaceID).Scan(&n)
	return n, err
}

// LinkUserGitHub links an existing user to a GitHub account and refreshes its profile. Empty
// name/email/avatar keep the current values.
func (d *DB) LinkUserGitHub(ctx context.Context, userID string, githubID int64, login, name, email, avatarURL string) (GitHubUserRow, error) {
	return scanGitHubUser(d.pool.QueryRow(ctx, `
		UPDATE users SET github_id = $2, github_login = $3,
			name = COALESCE(NULLIF($4, ''), name),
			email = COALESCE(NULLIF($5, ''), email),
			avatar_url = COALESCE(NULLIF($6, ''), avatar_url),
			updated_at = NOW()
		WHERE id = $1
		RETURNING `+githubUserColumns,
		userID, githubID, login, name, email, avatarURL))
}

// CreateGitHubUser adds a workspace user linked to a GitHub account. A user without a public
// email gets <id>+<login>@users.noreply.github.com, which keeps (workspace, email) unique.
func (d *DB) CreateGitHubUser(ctx context.Context, workspaceID, role string, githubID int64, login, name, email, avatarURL string) (GitHubUserRow, error) {
	if email == "" {
		email = fmt.Sprintf("%d+%s@users.noreply.github.com", githubID, login)
	}
	if name == "" {
		name = login
	}
	return scanGitHubUser(d.pool.QueryRow(ctx, `
		INSERT INTO users (id, workspace_id, email, name, role, avatar_url, github_id, github_login, created_at, updated_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, NOW(), NOW())
		RETURNING `+githubUserColumns,
		uuid.NewString(), workspaceID, email, name, role, avatarURL, githubID, login))
}

// ListWorkspaceUsers returns the workspace's users with their GitHub links, oldest first.
func (d *DB) ListWorkspaceUsers(ctx context.Context, workspaceID string) ([]GitHubUserRow, error) {
	rows, err := d.pool.Query(ctx, `
		SELECT u.id, $1::text, COALESCE(m.role, u.role), u.name, u.email, u.avatar_url, COALESCE(u.github_id, 0), u.github_login, u.created_at
		FROM users u
		LEFT JOIN workspace_members m ON m.user_id = u.id AND m.workspace_id = $1
		WHERE m.workspace_id = $1 OR u.workspace_id = $1
		ORDER BY u.created_at ASC, u.id ASC
	`, workspaceID)
	if err != nil {
		return nil, fmt.Errorf("list users: %w", err)
	}
	defer rows.Close()
	out := []GitHubUserRow{}
	for rows.Next() {
		u, err := scanGitHubUser(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, u)
	}
	return out, rows.Err()
}

// SetUserRole changes a workspace user's role.
func (d *DB) SetUserRole(ctx context.Context, workspaceID, userID, role string) (GitHubUserRow, error) {
	// Upsert into workspace_members when the user belongs to workspaceID (supports legacy users rows too).
	if err := d.SetWorkspaceMemberRole(ctx, workspaceID, userID, role); errors.Is(err, ErrNotFound) {
		if _, err := d.pool.Exec(ctx, `UPDATE users SET role = $3, updated_at = NOW() WHERE workspace_id = $1 AND id = $2`, workspaceID, userID, role); err != nil {
			return GitHubUserRow{}, err
		}
		_ = d.AddWorkspaceMember(ctx, workspaceID, userID, role)
	} else if err != nil {
		return GitHubUserRow{}, err
	}
	row := d.pool.QueryRow(ctx, `
		SELECT u.id, $1::text, COALESCE(m.role, u.role), u.name, u.email, u.avatar_url, COALESCE(u.github_id, 0), u.github_login, u.created_at
		FROM users u
		LEFT JOIN workspace_members m ON m.user_id = u.id AND m.workspace_id = $1
		WHERE u.id = $2 AND (m.workspace_id = $1 OR u.workspace_id = $1)
	`, workspaceID, userID)
	return scanGitHubUser(row)
}

// UserGitHubTokenRow mirrors user_github_tokens (sealed tokens).
type UserGitHubTokenRow struct {
	UserID           string
	GitHubID         int64
	GitHubLogin      string
	AccessTokenEnc   []byte
	RefreshTokenEnc  []byte
	ExpiresAt        *time.Time
	RefreshExpiresAt *time.Time
	UpdatedAt        time.Time
}

// SaveUserGitHubToken stores (replaces) a user's sealed GitHub token.
func (d *DB) SaveUserGitHubToken(ctx context.Context, t UserGitHubTokenRow) error {
	_, err := d.pool.Exec(ctx, `
		INSERT INTO user_github_tokens (user_id, github_id, github_login, access_token_enc, refresh_token_enc,
			expires_at, refresh_expires_at, updated_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, NOW())
		ON CONFLICT (user_id) DO UPDATE SET
			github_id = EXCLUDED.github_id, github_login = EXCLUDED.github_login,
			access_token_enc = EXCLUDED.access_token_enc, refresh_token_enc = EXCLUDED.refresh_token_enc,
			expires_at = EXCLUDED.expires_at, refresh_expires_at = EXCLUDED.refresh_expires_at, updated_at = NOW()
	`, t.UserID, t.GitHubID, t.GitHubLogin, t.AccessTokenEnc, t.RefreshTokenEnc, utcPtr(t.ExpiresAt), utcPtr(t.RefreshExpiresAt))
	if err != nil {
		return fmt.Errorf("save user github token: %w", err)
	}
	return nil
}

// GetUserGitHubToken returns a user's sealed GitHub token.
func (d *DB) GetUserGitHubToken(ctx context.Context, userID string) (UserGitHubTokenRow, error) {
	var t UserGitHubTokenRow
	err := d.pool.QueryRow(ctx, `
		SELECT user_id, github_id, github_login, access_token_enc, refresh_token_enc, expires_at, refresh_expires_at, updated_at
		FROM user_github_tokens WHERE user_id = $1
	`, userID).Scan(&t.UserID, &t.GitHubID, &t.GitHubLogin, &t.AccessTokenEnc, &t.RefreshTokenEnc, &t.ExpiresAt, &t.RefreshExpiresAt, &t.UpdatedAt)
	if err != nil {
		return UserGitHubTokenRow{}, mapNotFound(err)
	}
	t.ExpiresAt, t.RefreshExpiresAt = utcPtr(t.ExpiresAt), utcPtr(t.RefreshExpiresAt)
	return t, nil
}

// DeleteUserGitHubToken forgets a user's GitHub token (sign-out everywhere, bad refresh).
func (d *DB) DeleteUserGitHubToken(ctx context.Context, userID string) error {
	_, err := d.pool.Exec(ctx, `DELETE FROM user_github_tokens WHERE user_id = $1`, userID)
	return err
}

// --- sessions ---

// SessionRow mirrors sessions.
type SessionRow struct {
	ID                string
	SID               string
	UserID            string
	WorkspaceID       string
	ActiveWorkspaceID string
	ClientKind        string
	TokenHash         string
	UserAgent         string
	CreatedAt         time.Time
	LastSeenAt        time.Time
	ExpiresAt         time.Time
	RevokedAt         *time.Time
	// IsMock marks a developer mock sign-in session (sessions.is_mock). UserIsMock is the
	// session user's users.is_mock (read only).
	IsMock     bool
	UserIsMock bool
}

// CreateSession stores a session (TokenHash is sha256 of the cookie/token value).
func (d *DB) CreateSession(ctx context.Context, s SessionRow) (SessionRow, error) {
	if s.ID == "" {
		s.ID = uuid.NewString()
	}
	if s.SID == "" {
		s.SID = s.ID
	}
	if s.ActiveWorkspaceID == "" {
		s.ActiveWorkspaceID = s.WorkspaceID
	}
	if s.ClientKind == "" {
		s.ClientKind = "web"
	}
	if s.TokenHash == "" || s.UserID == "" || s.WorkspaceID == "" {
		return SessionRow{}, errors.New("session needs a token hash, user and workspace")
	}
	now := time.Now().UTC()
	_, err := d.pool.Exec(ctx, `
		INSERT INTO sessions (id, sid, user_id, workspace_id, active_workspace_id, client_kind, token_hash, user_agent, created_at, last_seen_at, expires_at, is_mock)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $9, $10, $11)
	`, s.ID, s.SID, s.UserID, s.WorkspaceID, s.ActiveWorkspaceID, s.ClientKind, s.TokenHash, s.UserAgent, now, s.ExpiresAt.UTC(), s.IsMock)
	if err != nil {
		return SessionRow{}, fmt.Errorf("create session: %w", err)
	}
	s.CreatedAt, s.LastSeenAt = now, now
	return s, nil
}

// GetSessionByTokenHash returns a session by its token hash (revoked and expired included;
// callers check).
func (d *DB) GetSessionByTokenHash(ctx context.Context, tokenHash string) (SessionRow, error) {
	var s SessionRow
	err := d.pool.QueryRow(ctx, `
		SELECT s.id, COALESCE(NULLIF(s.sid, ''), s.id), s.user_id, s.workspace_id, COALESCE(s.active_workspace_id, s.workspace_id),
			s.client_kind, s.token_hash, s.user_agent, s.created_at, s.last_seen_at, s.expires_at, s.revoked_at,
			s.is_mock, COALESCE(u.is_mock, FALSE)
		FROM sessions s LEFT JOIN users u ON u.id = s.user_id
		WHERE s.token_hash = $1
	`, tokenHash).Scan(
		&s.ID, &s.SID, &s.UserID, &s.WorkspaceID, &s.ActiveWorkspaceID,
		&s.ClientKind, &s.TokenHash, &s.UserAgent, &s.CreatedAt, &s.LastSeenAt, &s.ExpiresAt, &s.RevokedAt,
		&s.IsMock, &s.UserIsMock,
	)
	if err != nil {
		return SessionRow{}, mapNotFound(err)
	}
	return s, nil
}

// TouchSession records activity on a session.
func (d *DB) TouchSession(ctx context.Context, id string, at time.Time) error {
	_, err := d.pool.Exec(ctx, `UPDATE sessions SET last_seen_at = $2 WHERE id = $1`, id, at.UTC())
	return err
}

// ExtendSession slides a session's expiry forward during active use.
func (d *DB) ExtendSession(ctx context.Context, id string, lastSeen, expiresAt time.Time) error {
	_, err := d.pool.Exec(ctx, `UPDATE sessions SET last_seen_at = $2, expires_at = $3 WHERE id = $1 AND revoked_at IS NULL`, id, lastSeen.UTC(), expiresAt.UTC())
	return err
}

// UpdateSessionActiveWorkspace switches the session's active workspace.
func (d *DB) UpdateSessionActiveWorkspace(ctx context.Context, id, workspaceID string) error {
	_, err := d.pool.Exec(ctx, `UPDATE sessions SET active_workspace_id = $2, workspace_id = $2 WHERE id = $1`, id, workspaceID)
	return err
}

// RevokeSession ends a session by its token hash.
func (d *DB) RevokeSession(ctx context.Context, tokenHash string, at time.Time) error {
	_, err := d.pool.Exec(ctx, `UPDATE sessions SET revoked_at = $2 WHERE token_hash = $1 AND revoked_at IS NULL`, tokenHash, at.UTC())
	return err
}

// --- installations ---

// GitHubInstallationRow mirrors github_installations.
type GitHubInstallationRow struct {
	InstallationID      int64
	WorkspaceID         string
	AccountLogin        string
	AccountID           int64
	AccountType         string
	RepositorySelection string
	Repositories        []string
	InstalledByUserID   string
	SuspendedAt         *time.Time
	UpdatedAt           time.Time
}

// UpsertGitHubInstallation stores an installation seen through a user's token. An empty
// InstalledByUserID keeps the earlier one.
func (d *DB) UpsertGitHubInstallation(ctx context.Context, in GitHubInstallationRow) error {
	repos := in.Repositories
	if repos == nil {
		repos = []string{}
	}
	reposJSON, err := json.Marshal(repos)
	if err != nil {
		return err
	}
	_, err = d.pool.Exec(ctx, `
		INSERT INTO github_installations (installation_id, workspace_id, account_login, account_id, account_type,
			repository_selection, repositories, installed_by_user_id, suspended_at, created_at, updated_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, NOW(), NOW())
		ON CONFLICT (workspace_id, installation_id) DO UPDATE SET
			account_login = EXCLUDED.account_login,
			account_id = EXCLUDED.account_id, account_type = EXCLUDED.account_type,
			repository_selection = EXCLUDED.repository_selection, repositories = EXCLUDED.repositories,
			installed_by_user_id = COALESCE(NULLIF(EXCLUDED.installed_by_user_id, ''), github_installations.installed_by_user_id),
			suspended_at = EXCLUDED.suspended_at, updated_at = NOW()
	`, in.InstallationID, in.WorkspaceID, in.AccountLogin, in.AccountID, in.AccountType, in.RepositorySelection,
		reposJSON, in.InstalledByUserID, utcPtr(in.SuspendedAt))
	if err != nil {
		return fmt.Errorf("upsert github installation: %w", err)
	}
	return nil
}

// ListGitHubInstallations returns the workspace's installations by account login.
func (d *DB) ListGitHubInstallations(ctx context.Context, workspaceID string) ([]GitHubInstallationRow, error) {
	rows, err := d.pool.Query(ctx, `
		SELECT installation_id, workspace_id, account_login, account_id, account_type, repository_selection,
			repositories, installed_by_user_id, suspended_at, updated_at
		FROM github_installations WHERE workspace_id = $1 ORDER BY lower(account_login), installation_id
	`, workspaceID)
	if err != nil {
		return nil, fmt.Errorf("list github installations: %w", err)
	}
	defer rows.Close()
	out := []GitHubInstallationRow{}
	for rows.Next() {
		var in GitHubInstallationRow
		var repos []byte
		if err := rows.Scan(&in.InstallationID, &in.WorkspaceID, &in.AccountLogin, &in.AccountID, &in.AccountType,
			&in.RepositorySelection, &repos, &in.InstalledByUserID, &in.SuspendedAt, &in.UpdatedAt); err != nil {
			return nil, err
		}
		in.Repositories = []string{}
		_ = json.Unmarshal(repos, &in.Repositories)
		in.SuspendedAt = utcPtr(in.SuspendedAt)
		out = append(out, in)
	}
	return out, rows.Err()
}

// DeleteGitHubInstallation forgets an installation (uninstalled on GitHub) in every workspace
// that linked it.
func (d *DB) DeleteGitHubInstallation(ctx context.Context, installationID int64) error {
	_, err := d.pool.Exec(ctx, `DELETE FROM github_installations WHERE installation_id = $1`, installationID)
	return err
}

// DeleteGitHubInstallationForWorkspace unlinks an installation from one workspace only
// (false when the workspace hadn't linked it).
func (d *DB) DeleteGitHubInstallationForWorkspace(ctx context.Context, workspaceID string, installationID int64) (bool, error) {
	tag, err := d.pool.Exec(ctx, `DELETE FROM github_installations WHERE workspace_id = $1 AND installation_id = $2`, workspaceID, installationID)
	if err != nil {
		return false, fmt.Errorf("unlink github installation: %w", err)
	}
	return tag.RowsAffected() > 0, nil
}

// GitHubInstallationWorkspaces returns the workspaces that linked an installation.
func (d *DB) GitHubInstallationWorkspaces(ctx context.Context, installationID int64) ([]string, error) {
	rows, err := d.pool.Query(ctx, `SELECT workspace_id FROM github_installations WHERE installation_id = $1 ORDER BY workspace_id`, installationID)
	if err != nil {
		return nil, fmt.Errorf("github installation workspaces: %w", err)
	}
	defer rows.Close()
	out := []string{}
	for rows.Next() {
		var ws string
		if err := rows.Scan(&ws); err != nil {
			return nil, err
		}
		out = append(out, ws)
	}
	return out, rows.Err()
}

// SetGitHubInstallationSuspended records a suspension (at != nil) or its end in every
// workspace that linked the installation.
func (d *DB) SetGitHubInstallationSuspended(ctx context.Context, installationID int64, at *time.Time) error {
	_, err := d.pool.Exec(ctx, `UPDATE github_installations SET suspended_at = $2, updated_at = NOW() WHERE installation_id = $1`, installationID, utcPtr(at))
	return err
}

// FindGitHubInstallationForRepo returns the live installation whose account owns ownerRepo
// ("owner/name") and covers it (all repositories, or the repo is selected).
func (d *DB) FindGitHubInstallationForRepo(ctx context.Context, workspaceID, ownerRepo string) (GitHubInstallationRow, error) {
	owner, _, ok := strings.Cut(ownerRepo, "/")
	if !ok || owner == "" {
		return GitHubInstallationRow{}, ErrNotFound
	}
	list, err := d.ListGitHubInstallations(ctx, workspaceID)
	if err != nil {
		return GitHubInstallationRow{}, err
	}
	for _, in := range list {
		if in.SuspendedAt != nil || !strings.EqualFold(in.AccountLogin, owner) {
			continue
		}
		if in.RepositorySelection != "selected" {
			return in, nil
		}
		for _, r := range in.Repositories {
			if strings.EqualFold(r, ownerRepo) {
				return in, nil
			}
		}
	}
	return GitHubInstallationRow{}, ErrNotFound
}
