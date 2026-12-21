package db

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// ErrIdentityConflict is returned when an external identity already belongs to another user
// (either on concurrent provisioning or a conflicting upsert, M-6 / L-9).
var ErrIdentityConflict = errors.New("external identity already exists")

// ErrEmailConflict is returned when concurrent user provisioning collides on the global unique
// lower(email) index so the caller can roll back and re-resolve the winner safely (L-8).
var ErrEmailConflict = errors.New("user email already exists")

// UserIdentityRow mirrors user_identities (github | google | email | sso).
type UserIdentityRow struct {
	ID                string         `json:"id"`
	UserID            string         `json:"userId"`
	Provider          string         `json:"provider"`
	ProviderNamespace string         `json:"providerNamespace,omitempty"`
	ProviderUserID    string         `json:"providerUserId"`
	Email             string         `json:"email,omitempty"`
	Profile           map[string]any `json:"profile,omitempty"`
	CreatedAt         time.Time      `json:"createdAt"`
	UpdatedAt         time.Time      `json:"updatedAt"`
}

func scanIdentity(row pgx.Row) (UserIdentityRow, error) {
	var r UserIdentityRow
	var rawProfile []byte
	err := row.Scan(&r.ID, &r.UserID, &r.Provider, &r.ProviderNamespace, &r.ProviderUserID, &r.Email, &rawProfile, &r.CreatedAt, &r.UpdatedAt)
	if err != nil {
		return UserIdentityRow{}, mapNotFound(err)
	}
	r.Profile = map[string]any{}
	if len(rawProfile) > 0 {
		_ = json.Unmarshal(rawProfile, &r.Profile)
	}
	r.CreatedAt = r.CreatedAt.UTC()
	r.UpdatedAt = r.UpdatedAt.UTC()
	return r, nil
}

func (d *DB) GetUserIdentity(ctx context.Context, provider, providerUserID string) (UserIdentityRow, error) {
	return d.GetUserIdentityScoped(ctx, provider, "", providerUserID)
}

func (d *DB) GetUserIdentityScoped(ctx context.Context, provider, providerNamespace, providerUserID string) (UserIdentityRow, error) {
	return scanIdentity(d.pool.QueryRow(ctx, `
		SELECT id, user_id, provider, provider_namespace, provider_user_id, email, profile, created_at, updated_at
		FROM user_identities
		WHERE provider = $1 AND provider_namespace = $2 AND provider_user_id = $3
	`, provider, providerNamespace, providerUserID))
}

func (d *DB) ListUserIdentities(ctx context.Context, userID string) ([]UserIdentityRow, error) {
	rows, err := d.pool.Query(ctx, `
		SELECT id, user_id, provider, provider_namespace, provider_user_id, email, profile, created_at, updated_at
		FROM user_identities
		WHERE user_id = $1
		ORDER BY created_at ASC
	`, userID)
	if err != nil {
		return nil, fmt.Errorf("list user identities: %w", err)
	}
	defer rows.Close()
	out := make([]UserIdentityRow, 0)
	for rows.Next() {
		r, err := scanIdentity(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

func (d *DB) UpsertUserIdentity(ctx context.Context, id UserIdentityRow) (UserIdentityRow, error) {
	if id.ID == "" {
		id.ID = uuid.NewString()
	}
	prof := id.Profile
	if prof == nil {
		prof = map[string]any{}
	}
	profJSON, err := json.Marshal(prof)
	if err != nil {
		return UserIdentityRow{}, fmt.Errorf("marshal identity profile: %w", err)
	}
	row, err := scanIdentity(d.pool.QueryRow(ctx, `
		INSERT INTO user_identities (id, user_id, provider, provider_namespace, provider_user_id, email, profile, created_at, updated_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, NOW(), NOW())
		ON CONFLICT (provider, provider_namespace, provider_user_id) DO UPDATE SET
			email = COALESCE(NULLIF(EXCLUDED.email, ''), user_identities.email),
			profile = EXCLUDED.profile,
			updated_at = NOW()
		WHERE user_identities.user_id = EXCLUDED.user_id
		RETURNING id, user_id, provider, provider_namespace, provider_user_id, email, profile, created_at, updated_at
	`, id.ID, id.UserID, id.Provider, id.ProviderNamespace, id.ProviderUserID, strings.ToLower(strings.TrimSpace(id.Email)), profJSON))
	if errors.Is(err, ErrNotFound) {
		return UserIdentityRow{}, ErrIdentityConflict
	}
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" {
			return UserIdentityRow{}, ErrIdentityConflict
		}
		return UserIdentityRow{}, err
	}
	return row, nil
}

// --- Email Verification Codes ---

type EmailVerificationCodeRow struct {
	ID          string
	Email       string
	Purpose     string
	CodeHash    string
	Attempts    int
	MaxAttempts int
	ExpiresAt   time.Time
	ConsumedAt  *time.Time
	CreatedAt   time.Time
}

func (d *DB) CreateEmailVerificationCode(ctx context.Context, email, purpose, codeHash string, ttl time.Duration, maxAttempts int) (EmailVerificationCodeRow, error) {
	email = strings.ToLower(strings.TrimSpace(email))
	if purpose == "" {
		purpose = "signin"
	}
	if maxAttempts <= 0 {
		maxAttempts = 5
	}
	now := time.Now().UTC()
	exp := now.Add(ttl)
	id := uuid.NewString()

	tx, err := d.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return EmailVerificationCodeRow{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	// Invalidate prior unused codes for the same (email, purpose).
	if _, err := tx.Exec(ctx, `
		UPDATE email_verification_codes SET consumed_at = $3
		WHERE lower(email) = $1 AND purpose = $2 AND consumed_at IS NULL
	`, email, purpose, now); err != nil {
		return EmailVerificationCodeRow{}, fmt.Errorf("invalidate prior email codes: %w", err)
	}

	var r EmailVerificationCodeRow
	err = tx.QueryRow(ctx, `
		INSERT INTO email_verification_codes (id, email, purpose, code_hash, attempts, max_attempts, expires_at, created_at)
		VALUES ($1, $2, $3, $4, 0, $5, $6, $7)
		RETURNING id, email, purpose, code_hash, attempts, max_attempts, expires_at, consumed_at, created_at
	`, id, email, purpose, codeHash, maxAttempts, exp, now).Scan(
		&r.ID, &r.Email, &r.Purpose, &r.CodeHash, &r.Attempts, &r.MaxAttempts, &r.ExpiresAt, &r.ConsumedAt, &r.CreatedAt,
	)
	if err != nil {
		return EmailVerificationCodeRow{}, fmt.Errorf("insert email code: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return EmailVerificationCodeRow{}, err
	}
	r.ExpiresAt = r.ExpiresAt.UTC()
	r.CreatedAt = r.CreatedAt.UTC()
	return r, nil
}

// GetLatestPendingEmailCode returns the newest unconsumed, unexpired code for (email, purpose).
func (d *DB) GetLatestPendingEmailCode(ctx context.Context, email, purpose string) (EmailVerificationCodeRow, error) {
	email = strings.ToLower(strings.TrimSpace(email))
	if purpose == "" {
		purpose = "signin"
	}
	var r EmailVerificationCodeRow
	err := d.pool.QueryRow(ctx, `
		SELECT id, email, purpose, code_hash, attempts, max_attempts, expires_at, consumed_at, created_at
		FROM email_verification_codes
		WHERE lower(email) = $1 AND purpose = $2 AND consumed_at IS NULL AND expires_at > NOW()
		ORDER BY created_at DESC
		LIMIT 1
	`, email, purpose).Scan(
		&r.ID, &r.Email, &r.Purpose, &r.CodeHash, &r.Attempts, &r.MaxAttempts, &r.ExpiresAt, &r.ConsumedAt, &r.CreatedAt,
	)
	if err != nil {
		return EmailVerificationCodeRow{}, mapNotFound(err)
	}
	r.ExpiresAt = r.ExpiresAt.UTC()
	r.CreatedAt = r.CreatedAt.UTC()
	return r, nil
}

// IncrementEmailCodeAttempt atomically increments attempts and returns the updated row (or ErrNotFound if exhausted/consumed).
func (d *DB) IncrementEmailCodeAttempt(ctx context.Context, id string) (EmailVerificationCodeRow, error) {
	var r EmailVerificationCodeRow
	err := d.pool.QueryRow(ctx, `
		UPDATE email_verification_codes
		SET attempts = attempts + 1
		WHERE id = $1 AND consumed_at IS NULL AND expires_at > NOW() AND attempts < max_attempts
		RETURNING id, email, purpose, code_hash, attempts, max_attempts, expires_at, consumed_at, created_at
	`, id).Scan(
		&r.ID, &r.Email, &r.Purpose, &r.CodeHash, &r.Attempts, &r.MaxAttempts, &r.ExpiresAt, &r.ConsumedAt, &r.CreatedAt,
	)
	if err != nil {
		return EmailVerificationCodeRow{}, mapNotFound(err)
	}
	return r, nil
}

// ConsumeEmailVerificationCode marks the code consumed exactly once.
func (d *DB) ConsumeEmailVerificationCode(ctx context.Context, id string) (bool, error) {
	ct, err := d.pool.Exec(ctx, `
		UPDATE email_verification_codes
		SET consumed_at = NOW()
		WHERE id = $1 AND consumed_at IS NULL AND expires_at > NOW()
	`, id)
	if err != nil {
		return false, err
	}
	return ct.RowsAffected() > 0, nil
}

// LastEmailCodeCreatedAt returns the timestamp of the most recent code issued to email.
func (d *DB) LastEmailCodeCreatedAt(ctx context.Context, email, purpose string) (time.Time, bool, error) {
	email = strings.ToLower(strings.TrimSpace(email))
	if purpose == "" {
		purpose = "signin"
	}
	var at time.Time
	err := d.pool.QueryRow(ctx, `
		SELECT created_at FROM email_verification_codes
		WHERE lower(email) = $1 AND purpose = $2
		ORDER BY created_at DESC LIMIT 1
	`, email, purpose).Scan(&at)
	if errors.Is(err, pgx.ErrNoRows) {
		return time.Time{}, false, nil
	}
	if err != nil {
		return time.Time{}, false, err
	}
	return at.UTC(), true, nil
}

// --- Multi-tenant New User Provisioning ---

var nonSlugRe = regexp.MustCompile(`[^a-z0-9]+`)

// MakeWorkspaceSlug turns a display name or email local-part into a clean unique slug.
func MakeWorkspaceSlug(base string) string {
	s := strings.ToLower(strings.TrimSpace(base))
	if idx := strings.IndexByte(s, '@'); idx > 0 {
		s = s[:idx]
	}
	s = nonSlugRe.ReplaceAllString(s, "-")
	s = strings.Trim(s, "-")
	if s == "" {
		s = "workspace"
	}
	if len(s) > 32 {
		s = strings.TrimRight(s[:32], "-")
	}
	suffix := strings.ReplaceAll(uuid.NewString(), "-", "")[:6]
	return s + "-" + suffix
}

// ProvisionUserInput describes a newly signing-up human account.
type ProvisionUserInput struct {
	Email string
	// IdentityEmail optionally records an unverified/pending email on user_identities.email
	// without reserving the globally unique users.email slot (M-8). Defaults to Email when empty.
	IdentityEmail     string
	Name              string
	AvatarURL         string
	EmailVerified     bool
	Provider          string // github | google | email | sso
	ProviderNamespace string
	ProviderUserID    string
	ProviderProfile   map[string]any
	GitHubID        *int64
	GitHubLogin     string
	WorkspaceName   string
	// IsMock provisions a developer mock sign-in user and personal workspace (is_mock; the
	// email must be in the reserved @mock.ton618.test domain, Provider a mock_* provider).
	IsMock bool
}

// ProvisionUserWithPersonalWorkspace atomically creates a user, their personal workspace
// (kind='personal'), owner membership, user_preferences, billing_account (plan='free'),
// and external identity row.
func (d *DB) ProvisionUserWithPersonalWorkspace(ctx context.Context, in ProvisionUserInput) (protocol.User, protocol.Workspace, error) {
	email := strings.ToLower(strings.TrimSpace(in.Email))
	identEmail := strings.ToLower(strings.TrimSpace(in.IdentityEmail))
	if identEmail == "" {
		identEmail = email
	}
	nameEmailHint := identEmail
	if nameEmailHint == "" && in.ProviderProfile != nil {
		if pending, ok := in.ProviderProfile["pendingEmail"].(string); ok {
			nameEmailHint = strings.ToLower(strings.TrimSpace(pending))
		}
	}
	name := strings.TrimSpace(in.Name)
	if name == "" {
		if in.GitHubLogin != "" {
			name = in.GitHubLogin
		} else if idx := strings.IndexByte(nameEmailHint, '@'); idx > 0 {
			name = nameEmailHint[:idx]
		} else {
			name = "User"
		}
	}
	wsName := strings.TrimSpace(in.WorkspaceName)
	if wsName == "" {
		wsName = name + "'s Workspace"
	}
	wsID := "ws-" + strings.ReplaceAll(uuid.NewString(), "-", "")[:12]
	wsSlug := MakeWorkspaceSlug(name)
	userID := "usr-" + strings.ReplaceAll(uuid.NewString(), "-", "")[:12]
	now := time.Now().UTC()

	var verifiedAt *time.Time
	if in.EmailVerified {
		verifiedAt = &now
	}

	tx, err := d.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return protocol.User{}, protocol.Workspace{}, fmt.Errorf("begin provision tx: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	ws, err := scanWorkspace(tx.QueryRow(ctx, `
		INSERT INTO workspaces (id, slug, name, kind, default_thread_visibility, allow_private_threads, credits_fallback, created_at, updated_at, is_mock)
		VALUES ($1, $2, $3, 'personal', 'workspace', TRUE, 'ask_before_credits', $4, $4, $5)
		RETURNING `+workspaceColumns,
		wsID, wsSlug, wsName, now, in.IsMock,
	))
	if err != nil {
		return protocol.User{}, protocol.Workspace{}, fmt.Errorf("create personal workspace: %w", err)
	}

	u, err := scanUser(tx.QueryRow(ctx, `
		INSERT INTO users (id, workspace_id, default_workspace_id, email, name, role, avatar_url, github_id, github_login, email_verified_at, created_at, updated_at, is_mock)
		VALUES ($1, $2, $2, $3, $4, 'owner', $5, $6, $7, $8, $9, $9, $10)
		RETURNING `+userColumns,
		userID, wsID, email, name, in.AvatarURL, in.GitHubID, in.GitHubLogin, verifiedAt, now, in.IsMock,
	))
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" {
			return protocol.User{}, protocol.Workspace{}, ErrEmailConflict
		}
		return protocol.User{}, protocol.Workspace{}, fmt.Errorf("create user: %w", err)
	}

	if _, err := tx.Exec(ctx, `
		INSERT INTO workspace_members (workspace_id, user_id, role, joined_at)
		VALUES ($1, $2, 'owner', $3)
	`, wsID, userID, now); err != nil {
		return protocol.User{}, protocol.Workspace{}, fmt.Errorf("create workspace member: %w", err)
	}

	if _, err := tx.Exec(ctx, `
		INSERT INTO user_preferences (
			user_id, workspace_id, theme_mode, color_theme, code_font_size,
			diff_view, diff_colors, bg_effect, enter_to_send,
			default_harness, default_model_key, default_route_id, default_effort,
			default_fast_mode, model_grouping, favorites, updated_at
		)
		VALUES ($1, $2, 'system', 'default', 13, 'unified', 'red-green', 'none', TRUE, $3, '', '', 'high', FALSE, 'route', '[]'::jsonb, $4)
		ON CONFLICT (user_id) DO NOTHING
	`, userID, wsID, string(protocol.HarnessClaudeCode), now); err != nil {
		return protocol.User{}, protocol.Workspace{}, fmt.Errorf("seed user preferences: %w", err)
	}

	if _, err := tx.Exec(ctx, `
		INSERT INTO billing_accounts (workspace_id, plan_id, updated_at)
		VALUES ($1, 'free', $2)
		ON CONFLICT (workspace_id) DO NOTHING
	`, wsID, now); err != nil {
		return protocol.User{}, protocol.Workspace{}, fmt.Errorf("seed billing account: %w", err)
	}

	if in.Provider != "" && in.ProviderUserID != "" {
		prof := in.ProviderProfile
		if prof == nil {
			prof = map[string]any{}
		}
		profJSON, _ := json.Marshal(prof)
		ct, err := tx.Exec(ctx, `
			INSERT INTO user_identities (id, user_id, provider, provider_namespace, provider_user_id, email, profile, created_at, updated_at)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $8)
			ON CONFLICT (provider, provider_namespace, provider_user_id) DO NOTHING
		`, uuid.NewString(), userID, in.Provider, in.ProviderNamespace, in.ProviderUserID, identEmail, profJSON, now)
		if err != nil {
			var pgErr *pgconn.PgError
			if errors.As(err, &pgErr) && pgErr.Code == "23505" {
				return protocol.User{}, protocol.Workspace{}, ErrIdentityConflict
			}
			return protocol.User{}, protocol.Workspace{}, fmt.Errorf("insert identity: %w", err)
		}
		if ct.RowsAffected() == 0 {
			// Another concurrent login won the identity insert: roll back this orphaned user/workspace (M-6).
			return protocol.User{}, protocol.Workspace{}, ErrIdentityConflict
		}
	}

	if err := tx.Commit(ctx); err != nil {
		return protocol.User{}, protocol.Workspace{}, fmt.Errorf("commit provision tx: %w", err)
	}
	ws.Role = "owner"
	return u, ws, nil
}
