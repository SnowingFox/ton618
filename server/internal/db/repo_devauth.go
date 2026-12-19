package db

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/SnowingFox/ton618/server/internal/config"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// Developer mock sign-in (GALAXIA_DEV_AUTH, `make dev-mock`). Every write here only touches
// rows flagged is_mock, so these helpers can never change real users, sessions or workspaces.

// CreateDatabaseIfMissing creates the database named in dsn through the maintenance database
// when it does not exist yet (true when it created it). `make dev-mock` uses it so the
// throwaway ton618_dev database appears on first run.
func CreateDatabaseIfMissing(ctx context.Context, dsn string) (bool, error) {
	if testing.Testing() {
		if err := config.CheckTestDatabaseURL(dsn); err != nil { // TON-193
			return false, fmt.Errorf("refusing to create a non-test database from a test binary: %w", err)
		}
	}
	cfg, err := pgx.ParseConfig(dsn)
	if err != nil {
		return false, fmt.Errorf("parse database url: %w", err)
	}
	name := cfg.Database
	if name == "" {
		return false, errors.New("database url has no database name")
	}
	var lastErr error
	for _, maint := range []string{"postgres", "template1"} {
		mc := cfg.Copy()
		mc.Database = maint
		conn, err := pgx.ConnectConfig(ctx, mc)
		if err != nil {
			lastErr = err
			continue
		}
		var exists bool
		if err := conn.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM pg_database WHERE datname = $1)`, name).Scan(&exists); err != nil {
			_ = conn.Close(context.Background())
			return false, fmt.Errorf("check database %q: %w", name, err)
		}
		if exists {
			_ = conn.Close(context.Background())
			return false, nil
		}
		_, err = conn.Exec(ctx, "CREATE DATABASE "+pgx.Identifier{name}.Sanitize())
		_ = conn.Close(context.Background())
		var pgErr *pgconn.PgError
		if err == nil {
			return true, nil
		}
		if errors.As(err, &pgErr) && (pgErr.Code == "42P04" || pgErr.Code == "23505") {
			return false, nil
		}
		return false, fmt.Errorf("create database %q: %w", name, err)
	}
	return false, fmt.Errorf("create database %q: connect maintenance database: %w", name, lastErr)
}

// IsMockUser reports whether userID is a developer mock user (false when unknown).
func (d *DB) IsMockUser(ctx context.Context, userID string) (bool, error) {
	var mock bool
	err := d.pool.QueryRow(ctx, `SELECT is_mock FROM users WHERE id = $1`, userID).Scan(&mock)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return mock, nil
}

// EnsureMockTeamWorkspace creates (or returns) the shared mock team workspace id with a free
// billing account. Only an is_mock workspace is ever returned or updated.
func (d *DB) EnsureMockTeamWorkspace(ctx context.Context, id, slug, name string) (protocol.Workspace, error) {
	now := time.Now().UTC()
	ws, err := scanWorkspace(d.pool.QueryRow(ctx, `
		INSERT INTO workspaces (id, slug, name, kind, default_thread_visibility, allow_private_threads, credits_fallback, created_at, updated_at, is_mock)
		VALUES ($1, $2, $3, 'team', 'workspace', TRUE, 'ask_before_credits', $4, $4, TRUE)
		ON CONFLICT (id) DO UPDATE SET updated_at = workspaces.updated_at
		WHERE workspaces.is_mock
		RETURNING `+workspaceColumns, id, slug, name, now))
	if err != nil {
		return protocol.Workspace{}, fmt.Errorf("ensure mock team workspace: %w", err)
	}
	if _, err := d.pool.Exec(ctx, `
		INSERT INTO billing_accounts (workspace_id, plan_id, updated_at) VALUES ($1, 'free', $2)
		ON CONFLICT (workspace_id) DO NOTHING
	`, ws.ID, now); err != nil {
		return protocol.Workspace{}, fmt.Errorf("seed mock team billing: %w", err)
	}
	return ws, nil
}

// SetMockUserOnboarded sets (onboarded) or clears a mock user's onboarded_at.
func (d *DB) SetMockUserOnboarded(ctx context.Context, userID string, onboarded bool) error {
	ct, err := d.pool.Exec(ctx, `
		UPDATE users SET onboarded_at = CASE WHEN $2 THEN COALESCE(onboarded_at, NOW()) ELSE NULL END, updated_at = NOW()
		WHERE id = $1 AND is_mock
	`, userID, onboarded)
	if err != nil {
		return fmt.Errorf("set mock user onboarded: %w", err)
	}
	if ct.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// SetMockWorkspaceBilling puts a mock workspace on planID with balanceMicros of purchased
// balance and fresh allowances.
func (d *DB) SetMockWorkspaceBilling(ctx context.Context, workspaceID, planID string, balanceMicros int64) error {
	ct, err := d.pool.Exec(ctx, `
		UPDATE billing_accounts a SET plan_id = $2, balance_micros = $3, machine_minutes_used = 0,
			model_micros_used = 0, updated_at = NOW()
		FROM workspaces w
		WHERE a.workspace_id = $1 AND w.id = a.workspace_id AND w.is_mock
	`, workspaceID, planID, balanceMicros)
	if err != nil {
		return fmt.Errorf("set mock workspace billing: %w", err)
	}
	if ct.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// RevokeMockSessions deletes every developer mock sign-in session (and any session of a mock
// user) and returns how many it removed.
func (d *DB) RevokeMockSessions(ctx context.Context) (int64, error) {
	ct, err := d.pool.Exec(ctx, `
		DELETE FROM sessions WHERE is_mock OR user_id IN (SELECT id FROM users WHERE is_mock)
	`)
	if err != nil {
		return 0, fmt.Errorf("revoke mock sessions: %w", err)
	}
	return ct.RowsAffected(), nil
}

// DeleteMockData removes every mock user and every workspace dev auth created (is_mock), with
// everything that cascades from them (members, sessions, identities, invitations, threads of
// those workspaces). Real rows are never touched.
func (d *DB) DeleteMockData(ctx context.Context) (users, workspaces int64, err error) {
	tx, err := d.pool.Begin(ctx)
	if err != nil {
		return 0, 0, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if err := tx.QueryRow(ctx, `SELECT COUNT(*) FROM users WHERE is_mock`).Scan(&users); err != nil {
		return 0, 0, fmt.Errorf("count mock users: %w", err)
	}
	if _, err := tx.Exec(ctx, `DELETE FROM sessions WHERE is_mock OR user_id IN (SELECT id FROM users WHERE is_mock)`); err != nil {
		return 0, 0, fmt.Errorf("delete mock sessions: %w", err)
	}
	if _, err := tx.Exec(ctx, `DELETE FROM workspace_invitations WHERE lower(email) LIKE '%@mock.galaxia.test'`); err != nil {
		return 0, 0, fmt.Errorf("delete mock invitations: %w", err)
	}
	// Workspaces dev auth created (is_mock) and workspaces mock users created themselves (every
	// member is a mock user). A workspace with any real member is never deleted.
	ct, err := tx.Exec(ctx, `
		DELETE FROM workspaces w
		WHERE w.is_mock OR (
			EXISTS (SELECT 1 FROM workspace_members m JOIN users u ON u.id = m.user_id WHERE m.workspace_id = w.id AND u.is_mock)
			AND NOT EXISTS (SELECT 1 FROM workspace_members m JOIN users u ON u.id = m.user_id WHERE m.workspace_id = w.id AND NOT u.is_mock)
			AND NOT EXISTS (SELECT 1 FROM users u WHERE u.workspace_id = w.id AND NOT u.is_mock)
		)`)
	if err != nil {
		return 0, 0, fmt.Errorf("delete mock workspaces: %w", err)
	}
	workspaces = ct.RowsAffected()
	if _, err := tx.Exec(ctx, `DELETE FROM users WHERE is_mock`); err != nil {
		return 0, 0, fmt.Errorf("delete mock users: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return 0, 0, err
	}
	return users, workspaces, nil
}
