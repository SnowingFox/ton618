package db

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/google/uuid"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// UserPreferencesPatch holds optional partial updates to UserPreferences matching PATCH /api/preferences.
type UserPreferencesPatch struct {
	ThemeMode       *string                       `json:"themeMode,omitempty"`
	ColorTheme      *string                       `json:"colorTheme,omitempty"`
	CodeFontSize    *int                          `json:"codeFontSize,omitempty"`
	DiffView        *string                       `json:"diffView,omitempty"`
	DiffColors      *string                       `json:"diffColors,omitempty"`
	BgEffect        *string                       `json:"bgEffect,omitempty"`
	EnterToSend     *bool                         `json:"enterToSend,omitempty"`
	DefaultHarness  *protocol.HarnessID           `json:"defaultHarness,omitempty"`
	DefaultModelKey *string                       `json:"defaultModelKey,omitempty"`
	DefaultRouteID  *string                       `json:"defaultRouteId,omitempty"`
	DefaultEffort   *protocol.EffortLevel         `json:"defaultEffort,omitempty"`
	DefaultFastMode *bool                         `json:"defaultFastMode,omitempty"`
	ModelGrouping   *string                       `json:"modelGrouping,omitempty"`
	Favorites       *[]protocol.FavoriteModelSlot `json:"favorites,omitempty"`
}

func (d *DB) GetUserPreferences(ctx context.Context, userID string) (protocol.UserPreferences, error) {
	if userID == "" {
		userID = DefaultUserID
	}
	var p protocol.UserPreferences
	var harness, effort string
	var rawFavs []byte
	var updatedAt time.Time

	err := d.pool.QueryRow(ctx, `
		SELECT user_id, workspace_id, theme_mode, color_theme, code_font_size,
			diff_view, diff_colors, bg_effect, enter_to_send,
			default_harness, default_model_key, default_route_id, default_effort,
			default_fast_mode, model_grouping, favorites, updated_at
		FROM user_preferences WHERE user_id = $1
	`, userID).Scan(
		&p.UserID, &p.WorkspaceID, &p.ThemeMode, &p.ColorTheme, &p.CodeFontSize,
		&p.DiffView, &p.DiffColors, &p.BgEffect, &p.EnterToSend,
		&harness, &p.DefaultModelKey, &p.DefaultRouteID, &effort,
		&p.DefaultFastMode, &p.ModelGrouping, &rawFavs, &updatedAt,
	)
	if err != nil {
		return protocol.UserPreferences{}, mapNotFound(err)
	}
	p.DefaultHarness = protocol.HarnessID(harness)
	p.DefaultEffort = protocol.EffortLevel(effort)
	p.Favorites = []protocol.FavoriteModelSlot{}
	_ = json.Unmarshal(rawFavs, &p.Favorites)
	p.UpdatedAt = formatTS(updatedAt)
	return p, nil
}

func (d *DB) PatchUserPreferences(ctx context.Context, userID string, patch UserPreferencesPatch) (protocol.UserPreferences, error) {
	cur, err := d.GetUserPreferences(ctx, userID)
	if err != nil {
		return protocol.UserPreferences{}, err
	}
	if patch.ThemeMode != nil {
		cur.ThemeMode = *patch.ThemeMode
	}
	if patch.ColorTheme != nil {
		cur.ColorTheme = *patch.ColorTheme
	}
	if patch.CodeFontSize != nil {
		cur.CodeFontSize = *patch.CodeFontSize
	}
	if patch.DiffView != nil {
		cur.DiffView = *patch.DiffView
	}
	if patch.DiffColors != nil {
		cur.DiffColors = *patch.DiffColors
	}
	if patch.BgEffect != nil {
		cur.BgEffect = *patch.BgEffect
	}
	if patch.EnterToSend != nil {
		cur.EnterToSend = *patch.EnterToSend
	}
	if patch.DefaultHarness != nil {
		cur.DefaultHarness = *patch.DefaultHarness
	}
	if patch.DefaultModelKey != nil {
		cur.DefaultModelKey = *patch.DefaultModelKey
	}
	if patch.DefaultRouteID != nil {
		cur.DefaultRouteID = *patch.DefaultRouteID
	}
	if patch.DefaultEffort != nil {
		cur.DefaultEffort = *patch.DefaultEffort
	}
	if patch.DefaultFastMode != nil {
		cur.DefaultFastMode = *patch.DefaultFastMode
	}
	if patch.ModelGrouping != nil {
		cur.ModelGrouping = *patch.ModelGrouping
	}
	if patch.Favorites != nil {
		cur.Favorites = *patch.Favorites
	}

	favsJSON, err := json.Marshal(cur.Favorites)
	if err != nil {
		return protocol.UserPreferences{}, fmt.Errorf("marshal favorites: %w", err)
	}

	now := time.Now().UTC()
	var harness, effort string
	var rawFavs []byte
	var updatedAt time.Time

	err = d.pool.QueryRow(ctx, `
		UPDATE user_preferences
		SET theme_mode = $2, color_theme = $3, code_font_size = $4,
			diff_view = $5, diff_colors = $6, bg_effect = $7, enter_to_send = $8,
			default_harness = $9, default_model_key = $10, default_route_id = $11,
			default_effort = $12, default_fast_mode = $13, model_grouping = $14,
			favorites = $15, updated_at = $16
		WHERE user_id = $1
		RETURNING user_id, workspace_id, theme_mode, color_theme, code_font_size,
			diff_view, diff_colors, bg_effect, enter_to_send,
			default_harness, default_model_key, default_route_id, default_effort,
			default_fast_mode, model_grouping, favorites, updated_at
	`, cur.UserID, cur.ThemeMode, cur.ColorTheme, cur.CodeFontSize,
		cur.DiffView, cur.DiffColors, cur.BgEffect, cur.EnterToSend,
		string(cur.DefaultHarness), cur.DefaultModelKey, cur.DefaultRouteID,
		string(cur.DefaultEffort), cur.DefaultFastMode, cur.ModelGrouping,
		favsJSON, now).Scan(
		&cur.UserID, &cur.WorkspaceID, &cur.ThemeMode, &cur.ColorTheme, &cur.CodeFontSize,
		&cur.DiffView, &cur.DiffColors, &cur.BgEffect, &cur.EnterToSend,
		&harness, &cur.DefaultModelKey, &cur.DefaultRouteID, &effort,
		&cur.DefaultFastMode, &cur.ModelGrouping, &rawFavs, &updatedAt,
	)
	if err != nil {
		return protocol.UserPreferences{}, mapNotFound(err)
	}
	cur.DefaultHarness = protocol.HarnessID(harness)
	cur.DefaultEffort = protocol.EffortLevel(effort)
	cur.Favorites = []protocol.FavoriteModelSlot{}
	_ = json.Unmarshal(rawFavs, &cur.Favorites)
	cur.UpdatedAt = formatTS(updatedAt)
	return cur, nil
}

// --- MCP Servers ---

func (d *DB) CreateMCPServer(ctx context.Context, m protocol.MCPServer) (protocol.MCPServer, error) {
	if m.ID == "" {
		m.ID = uuid.NewString()
	}
	if m.WorkspaceID == "" {
		m.WorkspaceID = DefaultWorkspaceID
	}
	if m.Transport == "" {
		m.Transport = "stdio"
	}
	if m.Scope == "" {
		if m.ProjectID != "" {
			m.Scope = "project"
		} else {
			m.Scope = "workspace"
		}
	}
	if m.Status == "" {
		m.Status = "unknown"
	}

	args := m.Args
	if args == nil {
		args = []string{}
	}
	argsJSON, err := json.Marshal(args)
	if err != nil {
		return protocol.MCPServer{}, fmt.Errorf("marshal mcp args: %w", err)
	}
	env := m.Env
	if env == nil {
		env = map[string]string{}
	}
	envJSON, err := json.Marshal(env)
	if err != nil {
		return protocol.MCPServer{}, fmt.Errorf("marshal mcp env: %w", err)
	}
	headers := m.Headers
	if headers == nil {
		headers = map[string]string{}
	}
	headersJSON, err := json.Marshal(headers)
	if err != nil {
		return protocol.MCPServer{}, fmt.Errorf("marshal mcp headers: %w", err)
	}

	now := time.Now().UTC()
	var projectID *string
	var rawArgs, rawEnv, rawHeaders []byte
	var createdAt, updatedAt time.Time

	err = d.pool.QueryRow(ctx, `
		INSERT INTO mcp_servers (
			id, workspace_id, owner_user_id, project_id, name, transport, scope, command,
			args, env, url, headers, enabled, status, last_error, created_at, updated_at
		)
		VALUES ($1, $2, $16, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $15)
		RETURNING id, workspace_id, owner_user_id, project_id, name, transport, scope, command,
			args, env, url, headers, enabled, status, last_error, created_at, updated_at
	`, m.ID, m.WorkspaceID, nullableString(m.ProjectID), m.Name, m.Transport, m.Scope, m.Command,
		argsJSON, envJSON, m.URL, headersJSON, m.Enabled, m.Status, m.LastError, now, m.OwnerUserID).Scan(
		&m.ID, &m.WorkspaceID, &m.OwnerUserID, &projectID, &m.Name, &m.Transport, &m.Scope, &m.Command,
		&rawArgs, &rawEnv, &m.URL, &rawHeaders, &m.Enabled, &m.Status, &m.LastError, &createdAt, &updatedAt,
	)
	if err != nil {
		return protocol.MCPServer{}, fmt.Errorf("create mcp server: %w", err)
	}
	return hydrateMCPServer(m, projectID, rawArgs, rawEnv, rawHeaders, createdAt, updatedAt), nil
}

func (d *DB) GetMCPServer(ctx context.Context, id string) (protocol.MCPServer, error) {
	var m protocol.MCPServer
	var projectID *string
	var rawArgs, rawEnv, rawHeaders []byte
	var createdAt, updatedAt time.Time

	err := d.pool.QueryRow(ctx, `
		SELECT id, workspace_id, owner_user_id, project_id, name, transport, scope, command,
			args, env, url, headers, enabled, status, last_error, created_at, updated_at
		FROM mcp_servers WHERE id = $1
	`, id).Scan(
		&m.ID, &m.WorkspaceID, &m.OwnerUserID, &projectID, &m.Name, &m.Transport, &m.Scope, &m.Command,
		&rawArgs, &rawEnv, &m.URL, &rawHeaders, &m.Enabled, &m.Status, &m.LastError, &createdAt, &updatedAt,
	)
	if err != nil {
		return protocol.MCPServer{}, mapNotFound(err)
	}
	return hydrateMCPServer(m, projectID, rawArgs, rawEnv, rawHeaders, createdAt, updatedAt), nil
}

func (d *DB) ListMCPServers(ctx context.Context, workspaceID, projectID string) ([]protocol.MCPServer, error) {
	return d.ListMCPServersForUser(ctx, workspaceID, "", projectID)
}

func (d *DB) ListMCPServersForUser(ctx context.Context, workspaceID, userID, projectID string) ([]protocol.MCPServer, error) {
	if workspaceID == "" {
		workspaceID = DefaultWorkspaceID
	}
	rows, err := d.pool.Query(ctx, `
		SELECT id, workspace_id, owner_user_id, project_id, name, transport, scope, command,
			args, env, url, headers, enabled, status, last_error, created_at, updated_at
		FROM mcp_servers
		WHERE workspace_id = $1
			AND ($2 = '' OR project_id = $2 OR project_id IS NULL)
			AND (scope NOT IN ('user', 'personal') OR owner_user_id = '' OR ($3 <> '' AND owner_user_id = $3))
		ORDER BY created_at ASC
	`, workspaceID, projectID, userID)
	if err != nil {
		return nil, fmt.Errorf("list mcp servers: %w", err)
	}
	defer rows.Close()

	out := make([]protocol.MCPServer, 0)
	for rows.Next() {
		var m protocol.MCPServer
		var pid *string
		var rawArgs, rawEnv, rawHeaders []byte
		var createdAt, updatedAt time.Time
		if err := rows.Scan(
			&m.ID, &m.WorkspaceID, &m.OwnerUserID, &pid, &m.Name, &m.Transport, &m.Scope, &m.Command,
			&rawArgs, &rawEnv, &m.URL, &rawHeaders, &m.Enabled, &m.Status, &m.LastError, &createdAt, &updatedAt,
		); err != nil {
			return nil, fmt.Errorf("scan mcp server: %w", err)
		}
		out = append(out, hydrateMCPServer(m, pid, rawArgs, rawEnv, rawHeaders, createdAt, updatedAt))
	}
	return out, rows.Err()
}

func (d *DB) UpdateMCPServer(ctx context.Context, m protocol.MCPServer) (protocol.MCPServer, error) {
	args := m.Args
	if args == nil {
		args = []string{}
	}
	argsJSON, err := json.Marshal(args)
	if err != nil {
		return protocol.MCPServer{}, fmt.Errorf("marshal mcp args: %w", err)
	}
	env := m.Env
	if env == nil {
		env = map[string]string{}
	}
	envJSON, err := json.Marshal(env)
	if err != nil {
		return protocol.MCPServer{}, fmt.Errorf("marshal mcp env: %w", err)
	}
	headers := m.Headers
	if headers == nil {
		headers = map[string]string{}
	}
	headersJSON, err := json.Marshal(headers)
	if err != nil {
		return protocol.MCPServer{}, fmt.Errorf("marshal mcp headers: %w", err)
	}

	now := time.Now().UTC()
	var projectID *string
	var rawArgs, rawEnv, rawHeaders []byte
	var createdAt, updatedAt time.Time

	err = d.pool.QueryRow(ctx, `
		UPDATE mcp_servers
		SET project_id = $2, name = $3, transport = $4, scope = $5, command = $6,
			args = $7, env = $8, url = $9, headers = $10, enabled = $11,
			status = $12, last_error = $13, updated_at = $14
		WHERE id = $1
		RETURNING id, workspace_id, project_id, name, transport, scope, command,
			args, env, url, headers, enabled, status, last_error, created_at, updated_at
	`, m.ID, nullableString(m.ProjectID), m.Name, m.Transport, m.Scope, m.Command,
		argsJSON, envJSON, m.URL, headersJSON, m.Enabled, m.Status, m.LastError, now).Scan(
		&m.ID, &m.WorkspaceID, &projectID, &m.Name, &m.Transport, &m.Scope, &m.Command,
		&rawArgs, &rawEnv, &m.URL, &rawHeaders, &m.Enabled, &m.Status, &m.LastError, &createdAt, &updatedAt,
	)
	if err != nil {
		return protocol.MCPServer{}, mapNotFound(err)
	}
	return hydrateMCPServer(m, projectID, rawArgs, rawEnv, rawHeaders, createdAt, updatedAt), nil
}

func (d *DB) DeleteMCPServer(ctx context.Context, id string) error {
	ct, err := d.pool.Exec(ctx, `DELETE FROM mcp_servers WHERE id = $1`, id)
	if err != nil {
		return fmt.Errorf("delete mcp server: %w", err)
	}
	if ct.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

func hydrateMCPServer(
	m protocol.MCPServer,
	projectID *string,
	rawArgs, rawEnv, rawHeaders []byte,
	createdAt, updatedAt time.Time,
) protocol.MCPServer {
	m.ProjectID = derefString(projectID)
	m.Args = []string{}
	_ = json.Unmarshal(rawArgs, &m.Args)
	if len(rawEnv) > 0 {
		envMap := map[string]string{}
		if json.Unmarshal(rawEnv, &envMap) == nil && len(envMap) > 0 {
			m.Env = envMap
		}
	}
	if len(rawHeaders) > 0 {
		hdrMap := map[string]string{}
		if json.Unmarshal(rawHeaders, &hdrMap) == nil && len(hdrMap) > 0 {
			m.Headers = hdrMap
		}
	}
	m.CreatedAt = formatTS(createdAt)
	m.UpdatedAt = formatTS(updatedAt)
	return m
}
