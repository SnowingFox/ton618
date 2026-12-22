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

// GitHostTokenRow mirrors user_git_host_tokens. AccessToken and RefreshToken are plaintext only
// in memory while being sealed or opened; the database stores only AES-256-GCM sealed ciphertext
// bound to (user_id, host, field) via AAD. JSON tags omit secrets defensively.
type GitHostTokenRow struct {
	ID             string     `json:"id"`
	UserID         string     `json:"userId"`
	Host           string     `json:"host"`
	HostKind       string     `json:"hostKind"`  // gitlab | git
	TokenKind      string     `json:"tokenKind"` // pat | oauth
	AccountLogin   string     `json:"accountLogin,omitempty"`
	AccountEmail   string     `json:"accountEmail,omitempty"`
	GitUsername    string     `json:"gitUsername,omitempty"`
	TokenHint      string     `json:"tokenHint,omitempty"`
	Scopes         []string   `json:"scopes"`
	AllowSandbox   bool       `json:"allowSandbox"`
	AccessToken    string     `json:"-"`
	RefreshToken   string     `json:"-"`
	ExpiresAt      *time.Time `json:"expiresAt,omitempty"`
	LastVerifiedAt *time.Time `json:"lastVerifiedAt,omitempty"`
	CreatedAt      time.Time  `json:"createdAt"`
	UpdatedAt      time.Time  `json:"updatedAt"`
}

func gitHostTokenAAD(userID, host, field string) []byte {
	return []byte("user_git_host_token:" + userID + ":" + strings.ToLower(strings.TrimSpace(host)) + ":" + field)
}

// ComputeGitHostTokenHint returns a safe, non-secret preview of a token (e.g. "glpat-…1234" or
// "••••1234") suitable for UI display. Short tokens are fully masked.
func ComputeGitHostTokenHint(tok string) string {
	s := strings.TrimSpace(tok)
	if s == "" {
		return ""
	}
	if len(s) <= 8 {
		return "••••"
	}
	tail := s[len(s)-4:]
	// Keep recognizable public GitLab/OAuth prefixes (e.g. glpat-, gloas-, gldt-) without exposing entropy.
	for _, pfx := range []string{"glpat-", "gloas-", "glrt-", "gldt-"} {
		if strings.HasPrefix(s, pfx) && len(s) > len(pfx)+4 {
			return pfx + "…" + tail
		}
	}
	return "••••" + tail
}

const gitHostTokenSelectCols = `id, user_id, host, host_kind, token_kind, account_login, account_email,
	git_username, token_hint, scopes, allow_sandbox, access_token_enc, refresh_token_enc, expires_at, last_verified_at,
	created_at, updated_at`

func (d *DB) scanGitHostToken(row pgx.Row, openSecrets bool) (GitHostTokenRow, error) {
	var t GitHostTokenRow
	var scopesRaw, accessEnc, refreshEnc []byte
	err := row.Scan(
		&t.ID, &t.UserID, &t.Host, &t.HostKind, &t.TokenKind,
		&t.AccountLogin, &t.AccountEmail, &t.GitUsername, &t.TokenHint, &scopesRaw, &t.AllowSandbox,
		&accessEnc, &refreshEnc, &t.ExpiresAt, &t.LastVerifiedAt, &t.CreatedAt, &t.UpdatedAt,
	)
	if err != nil {
		return GitHostTokenRow{}, mapNotFound(err)
	}
	t.Scopes = []string{}
	if len(scopesRaw) > 0 {
		_ = json.Unmarshal(scopesRaw, &t.Scopes)
	}
	t.ExpiresAt = utcPtr(t.ExpiresAt)
	t.LastVerifiedAt = utcPtr(t.LastVerifiedAt)
	t.CreatedAt = t.CreatedAt.UTC()
	t.UpdatedAt = t.UpdatedAt.UTC()

	if openSecrets {
		sealer := d.secretSealer()
		if sealer == nil {
			return GitHostTokenRow{}, ErrSecretsUnavailable
		}
		plain, err := sealer.Open(accessEnc, gitHostTokenAAD(t.UserID, t.Host, "access_token"))
		if err != nil {
			return GitHostTokenRow{}, ErrSecretsUnavailable
		}
		t.AccessToken = string(plain)
		if len(refreshEnc) > 0 {
			rp, err := sealer.Open(refreshEnc, gitHostTokenAAD(t.UserID, t.Host, "refresh_token"))
			if err != nil {
				return GitHostTokenRow{}, ErrSecretsUnavailable
			}
			t.RefreshToken = string(rp)
		}
	}
	return t, nil
}

// SaveUserGitHostToken seals and upserts a user's token for (user_id, host). It fails closed
// with ErrSecretsUnavailable when no SecretSealer is configured on the database so credentials
// are never written in plaintext.
func (d *DB) SaveUserGitHostToken(ctx context.Context, in GitHostTokenRow) (GitHostTokenRow, error) {
	sealer := d.secretSealer()
	if sealer == nil {
		return GitHostTokenRow{}, ErrSecretsUnavailable
	}
	userID := strings.TrimSpace(in.UserID)
	host := strings.ToLower(strings.TrimSpace(in.Host))
	access := strings.TrimSpace(in.AccessToken)
	if userID == "" || host == "" || access == "" {
		return GitHostTokenRow{}, errors.New("user_id, host and access token are required")
	}
	if strings.TrimSpace(in.ID) == "" {
		in.ID = "ght_" + strings.ReplaceAll(uuid.NewString(), "-", "")[:16]
	}
	hostKind := strings.ToLower(strings.TrimSpace(in.HostKind))
	if hostKind == "" {
		hostKind = "gitlab"
	}
	tokenKind := strings.ToLower(strings.TrimSpace(in.TokenKind))
	if tokenKind == "" {
		tokenKind = "pat"
	}
	scopes := in.Scopes
	if scopes == nil {
		scopes = []string{}
	}
	scopesJSON, err := json.Marshal(scopes)
	if err != nil {
		return GitHostTokenRow{}, fmt.Errorf("marshal scopes: %w", err)
	}
	accessEnc, err := sealer.Seal([]byte(access), gitHostTokenAAD(userID, host, "access_token"))
	if err != nil {
		return GitHostTokenRow{}, fmt.Errorf("seal git host access token: %w", err)
	}
	var refreshEnc []byte
	if rt := strings.TrimSpace(in.RefreshToken); rt != "" {
		refreshEnc, err = sealer.Seal([]byte(rt), gitHostTokenAAD(userID, host, "refresh_token"))
		if err != nil {
			return GitHostTokenRow{}, fmt.Errorf("seal git host refresh token: %w", err)
		}
	}
	hint := strings.TrimSpace(in.TokenHint)
	if hint == "" {
		hint = ComputeGitHostTokenHint(access)
	}
	row := d.pool.QueryRow(ctx, `
		INSERT INTO user_git_host_tokens (
			id, user_id, host, host_kind, token_kind, account_login, account_email,
			git_username, token_hint, scopes, allow_sandbox, access_token_enc, refresh_token_enc,
			expires_at, last_verified_at, created_at, updated_at
		)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, NOW(), NOW())
		ON CONFLICT (user_id, host) DO UPDATE SET
			host_kind = EXCLUDED.host_kind,
			token_kind = EXCLUDED.token_kind,
			account_login = EXCLUDED.account_login,
			account_email = EXCLUDED.account_email,
			git_username = EXCLUDED.git_username,
			token_hint = EXCLUDED.token_hint,
			scopes = EXCLUDED.scopes,
			allow_sandbox = EXCLUDED.allow_sandbox,
			access_token_enc = EXCLUDED.access_token_enc,
			refresh_token_enc = EXCLUDED.refresh_token_enc,
			expires_at = EXCLUDED.expires_at,
			last_verified_at = EXCLUDED.last_verified_at,
			updated_at = NOW()
		RETURNING `+gitHostTokenSelectCols,
		in.ID, userID, host, hostKind, tokenKind,
		strings.TrimSpace(in.AccountLogin), strings.TrimSpace(in.AccountEmail),
		strings.TrimSpace(in.GitUsername), hint, scopesJSON, in.AllowSandbox,
		accessEnc, refreshEnc, utcPtr(in.ExpiresAt), utcPtr(in.LastVerifiedAt),
	)
	return d.scanGitHostToken(row, false)
}

// GetUserGitHostToken returns a user's token for host with its sealed secret opened for server-side use.
func (d *DB) GetUserGitHostToken(ctx context.Context, userID, host string) (GitHostTokenRow, error) {
	userID = strings.TrimSpace(userID)
	host = strings.ToLower(strings.TrimSpace(host))
	if userID == "" || host == "" {
		return GitHostTokenRow{}, ErrNotFound
	}
	row := d.pool.QueryRow(ctx, `
		SELECT `+gitHostTokenSelectCols+`
		FROM user_git_host_tokens
		WHERE user_id = $1 AND lower(host) = $2
	`, userID, host)
	return d.scanGitHostToken(row, true)
}

// GetUserGitHostTokenByID returns a single token owned by userID with its sealed secret opened.
func (d *DB) GetUserGitHostTokenByID(ctx context.Context, userID, id string) (GitHostTokenRow, error) {
	userID = strings.TrimSpace(userID)
	id = strings.TrimSpace(id)
	if userID == "" || id == "" {
		return GitHostTokenRow{}, ErrNotFound
	}
	row := d.pool.QueryRow(ctx, `
		SELECT `+gitHostTokenSelectCols+`
		FROM user_git_host_tokens
		WHERE id = $1 AND user_id = $2
	`, id, userID)
	return d.scanGitHostToken(row, true)
}

// ListUserGitHostTokens lists a user's stored git host tokens (metadata only; secrets are never opened).
func (d *DB) ListUserGitHostTokens(ctx context.Context, userID string) ([]GitHostTokenRow, error) {
	userID = strings.TrimSpace(userID)
	if userID == "" {
		return []GitHostTokenRow{}, nil
	}
	rows, err := d.pool.Query(ctx, `
		SELECT `+gitHostTokenSelectCols+`
		FROM user_git_host_tokens
		WHERE user_id = $1
		ORDER BY lower(host) ASC
	`, userID)
	if err != nil {
		return nil, fmt.Errorf("list user git host tokens: %w", err)
	}
	defer rows.Close()
	out := []GitHostTokenRow{}
	for rows.Next() {
		t, err := d.scanGitHostToken(rows, false)
		if err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// DeleteUserGitHostToken removes one git host token owned by userID (ErrNotFound when missing or not owned).
func (d *DB) DeleteUserGitHostToken(ctx context.Context, userID, id string) error {
	ct, err := d.pool.Exec(ctx, `DELETE FROM user_git_host_tokens WHERE id = $1 AND user_id = $2`, strings.TrimSpace(id), strings.TrimSpace(userID))
	if err != nil {
		return fmt.Errorf("delete user git host token: %w", err)
	}
	if ct.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// SetUserGitHostTokenAllowSandbox lets a user's own token be used in the cloud and on shared
// computers, or stops that (ErrNotFound when missing or not theirs).
func (d *DB) SetUserGitHostTokenAllowSandbox(ctx context.Context, userID, id string, allow bool) (GitHostTokenRow, error) {
	return d.scanGitHostToken(d.pool.QueryRow(ctx, `
		UPDATE user_git_host_tokens SET allow_sandbox = $3, updated_at = NOW()
		WHERE id = $1 AND user_id = $2
		RETURNING `+gitHostTokenSelectCols, strings.TrimSpace(id), strings.TrimSpace(userID), allow), false)
}

// UpdateUserGitHostTokenVerification updates metadata learned during a live verification call
// without touching the sealed token bytes.
func (d *DB) UpdateUserGitHostTokenVerification(ctx context.Context, userID, id, hostKind, login, email string, scopes []string, expiresAt *time.Time, verifiedAt time.Time) (GitHostTokenRow, error) {
	if scopes == nil {
		scopes = []string{}
	}
	scopesJSON, err := json.Marshal(scopes)
	if err != nil {
		return GitHostTokenRow{}, fmt.Errorf("marshal scopes: %w", err)
	}
	row := d.pool.QueryRow(ctx, `
		UPDATE user_git_host_tokens
		SET host_kind = COALESCE(NULLIF($3, ''), host_kind),
			account_login = COALESCE(NULLIF($4, ''), account_login),
			account_email = COALESCE(NULLIF($5, ''), account_email),
			scopes = $6,
			expires_at = COALESCE($7, expires_at),
			last_verified_at = $8,
			updated_at = NOW()
		WHERE id = $1 AND user_id = $2
		RETURNING `+gitHostTokenSelectCols,
		strings.TrimSpace(id), strings.TrimSpace(userID),
		strings.ToLower(strings.TrimSpace(hostKind)),
		strings.TrimSpace(login), strings.TrimSpace(email),
		scopesJSON, utcPtr(expiresAt), verifiedAt.UTC(),
	)
	return d.scanGitHostToken(row, false)
}
