package db

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// ErrUsernameTaken: another password account already has this username (case-insensitive).
var ErrUsernameTaken = errors.New("username already exists")

// PasswordAccount is a username + password sign-in for a user (TON-189, GALAXIA_PASSWORD_SIGNIN).
type PasswordAccount struct {
	UserID            string
	Username          string
	PasswordHash      string
	Email             string // the user's email ("" when the account has none)
	DisabledAt        *time.Time
	PasswordChangedAt time.Time
	CreatedAt         time.Time
}

const passwordAccountColumns = `p.user_id, p.username, p.password_hash, u.email, p.disabled_at, p.password_changed_at, p.created_at`

func scanPasswordAccount(row pgx.Row) (PasswordAccount, error) {
	var a PasswordAccount
	if err := row.Scan(&a.UserID, &a.Username, &a.PasswordHash, &a.Email, &a.DisabledAt, &a.PasswordChangedAt, &a.CreatedAt); err != nil {
		return PasswordAccount{}, mapNotFound(err)
	}
	return a, nil
}

// GetPasswordAccountByLogin finds the account whose username, or whose user's email, equals
// login (case-insensitive). Mock users never match.
func (d *DB) GetPasswordAccountByLogin(ctx context.Context, login string) (PasswordAccount, error) {
	login = strings.TrimSpace(login)
	if login == "" {
		return PasswordAccount{}, ErrNotFound
	}
	return scanPasswordAccount(d.pool.QueryRow(ctx, `
		SELECT `+passwordAccountColumns+`
		FROM password_accounts p JOIN users u ON u.id = p.user_id
		WHERE NOT u.is_mock AND (lower(p.username) = lower($1) OR (u.email <> '' AND lower(u.email) = lower($1)))
		ORDER BY (lower(p.username) = lower($1)) DESC
		LIMIT 1
	`, login))
}

// GetPasswordAccount returns the password account of userID.
func (d *DB) GetPasswordAccount(ctx context.Context, userID string) (PasswordAccount, error) {
	return scanPasswordAccount(d.pool.QueryRow(ctx, `
		SELECT `+passwordAccountColumns+`
		FROM password_accounts p JOIN users u ON u.id = p.user_id
		WHERE p.user_id = $1
	`, userID))
}

// ListPasswordAccounts lists every password account, oldest first.
func (d *DB) ListPasswordAccounts(ctx context.Context) ([]PasswordAccount, error) {
	rows, err := d.pool.Query(ctx, `
		SELECT `+passwordAccountColumns+`
		FROM password_accounts p JOIN users u ON u.id = p.user_id
		ORDER BY p.created_at ASC
	`)
	if err != nil {
		return nil, fmt.Errorf("list password accounts: %w", err)
	}
	defer rows.Close()
	var out []PasswordAccount
	for rows.Next() {
		a, err := scanPasswordAccount(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// CreatePasswordAccount attaches a username + password hash to an existing user.
func (d *DB) CreatePasswordAccount(ctx context.Context, userID, username, hash string) error {
	_, err := d.pool.Exec(ctx, `
		INSERT INTO password_accounts (user_id, username, password_hash)
		VALUES ($1, $2, $3)
	`, userID, strings.TrimSpace(username), hash)
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == "23505" {
		return ErrUsernameTaken
	}
	if err != nil {
		return fmt.Errorf("create password account: %w", err)
	}
	return nil
}

// SetPasswordHash replaces the user's password hash.
func (d *DB) SetPasswordHash(ctx context.Context, userID, hash string) error {
	ct, err := d.pool.Exec(ctx, `
		UPDATE password_accounts SET password_hash = $2, password_changed_at = NOW(), updated_at = NOW()
		WHERE user_id = $1
	`, userID, hash)
	if err != nil {
		return fmt.Errorf("set password: %w", err)
	}
	if ct.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// SetPasswordAccountDisabled disables (true) or re-enables (false) password sign-in for userID.
func (d *DB) SetPasswordAccountDisabled(ctx context.Context, userID string, disabled bool) error {
	ct, err := d.pool.Exec(ctx, `
		UPDATE password_accounts
		SET disabled_at = CASE WHEN $2 THEN COALESCE(disabled_at, NOW()) ELSE NULL END, updated_at = NOW()
		WHERE user_id = $1
	`, userID, disabled)
	if err != nil {
		return fmt.Errorf("set password account disabled: %w", err)
	}
	if ct.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}
