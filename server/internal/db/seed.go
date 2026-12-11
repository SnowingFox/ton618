package db

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"runtime"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

const (
	DefaultWorkspaceID   = "default"
	DefaultWorkspaceSlug = "default"
	DefaultUserID        = "local-owner"
	DefaultUserEmail     = "local@ton618.dev"
	DefaultLocalNodeID   = "local-node"
	DefaultLocalTargetID = "local-target"
)

// SeedLocalDefaults idempotently creates the default local workspace, owner user,
// default user preferences, embedded local node, and local execution target.
func (d *DB) SeedLocalDefaults(ctx context.Context) error {
	hostname, _ := os.Hostname()
	if hostname == "" {
		hostname = "localhost"
	}

	now := time.Now().UTC()
	capsJSON, _ := json.Marshal([]string{"local", "ssh", "docker", "magpie", "worktrees"})

	tx, err := d.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return fmt.Errorf("begin seed tx: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	// 1. Default workspace
	if _, err := tx.Exec(ctx, `
		INSERT INTO workspaces (id, slug, name, created_at, updated_at)
		VALUES ($1, $2, $3, $4, $4)
		ON CONFLICT (id) DO NOTHING
	`, DefaultWorkspaceID, DefaultWorkspaceSlug, "Local Workspace", now); err != nil {
		return fmt.Errorf("seed workspace: %w", err)
	}

	// 2. Local owner user + workspace membership + billing account
	if _, err := tx.Exec(ctx, `
		INSERT INTO users (id, workspace_id, default_workspace_id, email, name, role, onboarded_at, created_at, updated_at)
		VALUES ($1, $2, $2, $3, $4, 'owner', $5, $5, $5)
		ON CONFLICT (id) DO NOTHING
	`, DefaultUserID, DefaultWorkspaceID, DefaultUserEmail, "Local Owner", now); err != nil {
		return fmt.Errorf("seed local owner user: %w", err)
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO workspace_members (workspace_id, user_id, role, joined_at)
		VALUES ($1, $2, 'owner', $3)
		ON CONFLICT (workspace_id, user_id) DO NOTHING
	`, DefaultWorkspaceID, DefaultUserID, now); err != nil {
		return fmt.Errorf("seed local owner membership: %w", err)
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO billing_accounts (workspace_id, updated_at)
		VALUES ($1, $2)
		ON CONFLICT (workspace_id) DO NOTHING
	`, DefaultWorkspaceID, now); err != nil {
		return fmt.Errorf("seed default billing account: %w", err)
	}

	// 3. Default user preferences
	if _, err := tx.Exec(ctx, `
		INSERT INTO user_preferences (
			user_id, workspace_id, theme_mode, color_theme, code_font_size,
			diff_view, diff_colors, bg_effect, enter_to_send,
			default_harness, default_model_key, default_route_id, default_effort,
			default_fast_mode, model_grouping, favorites, updated_at
		)
		VALUES ($1, $2, 'system', 'default', 13, 'unified', 'red-green', 'none', TRUE, $3, '', '', 'high', FALSE, 'route', '[]'::jsonb, $4)
		ON CONFLICT (user_id) DO NOTHING
	`, DefaultUserID, DefaultWorkspaceID, string(protocol.HarnessClaudeCode), now); err != nil {
		return fmt.Errorf("seed user preferences: %w", err)
	}

	// 4. Embedded Local Machine node
	if _, err := tx.Exec(ctx, `
		INSERT INTO nodes (
			id, workspace_id, name, hostname, os, arch, embedded,
			kind, owner_user_id, access,
			status, capabilities, last_seen_at, created_at, updated_at
		)
		VALUES ($1, $2, 'Local Machine', $3, $4, $5, TRUE, 'embedded', $8, 'personal', 'online', $6, $7, $7, $7)
		ON CONFLICT (id) DO UPDATE SET
			hostname = EXCLUDED.hostname,
			os = EXCLUDED.os,
			arch = EXCLUDED.arch,
			embedded = TRUE,
			kind = 'embedded',
			owner_user_id = CASE WHEN nodes.owner_user_id = '' THEN EXCLUDED.owner_user_id ELSE nodes.owner_user_id END,
			status = 'online',
			last_seen_at = EXCLUDED.last_seen_at,
			updated_at = EXCLUDED.updated_at
	`, DefaultLocalNodeID, DefaultWorkspaceID, hostname, runtime.GOOS, runtime.GOARCH, capsJSON, now, DefaultUserID); err != nil {
		return fmt.Errorf("seed local node: %w", err)
	}

	// 5. Local Machine execution target
	if _, err := tx.Exec(ctx, `
		INSERT INTO execution_targets (
			id, workspace_id, node_id, name, kind, status, default_cwd,
			harnesses, env, is_default, created_at, updated_at
		)
		VALUES ($1, $2, $3, 'Local Machine', 'local', 'online', '', '[]'::jsonb, '{}'::jsonb, TRUE, $4, $4)
		ON CONFLICT (id) DO NOTHING
	`, DefaultLocalTargetID, DefaultWorkspaceID, DefaultLocalNodeID, now); err != nil {
		return fmt.Errorf("seed local execution target: %w", err)
	}

	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit seed tx: %w", err)
	}
	return nil
}
