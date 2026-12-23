package db

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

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
	// DismissedCards replaces the list of closed sidebar cards (TON-196).
	DismissedCards *[]string `json:"dismissedCards,omitempty"`
	AnswerAds      *bool     `json:"answerAds,omitempty"`
}

func (d *DB) GetUserPreferences(ctx context.Context, userID string) (protocol.UserPreferences, error) {
	if userID == "" {
		userID = DefaultUserID
	}
	var p protocol.UserPreferences
	var harness, effort string
	var rawFavs, rawDismissed []byte
	var updatedAt time.Time

	err := d.pool.QueryRow(ctx, `
		SELECT user_id, workspace_id, theme_mode, color_theme, code_font_size,
			diff_view, diff_colors, bg_effect, enter_to_send,
			default_harness, default_model_key, default_route_id, default_effort,
			default_fast_mode, model_grouping, favorites, dismissed_cards, answer_ads, updated_at
		FROM user_preferences WHERE user_id = $1
	`, userID).Scan(
		&p.UserID, &p.WorkspaceID, &p.ThemeMode, &p.ColorTheme, &p.CodeFontSize,
		&p.DiffView, &p.DiffColors, &p.BgEffect, &p.EnterToSend,
		&harness, &p.DefaultModelKey, &p.DefaultRouteID, &effort,
		&p.DefaultFastMode, &p.ModelGrouping, &rawFavs, &rawDismissed, &p.AnswerAds, &updatedAt,
	)
	if err != nil {
		return protocol.UserPreferences{}, mapNotFound(err)
	}
	p.DefaultHarness = protocol.HarnessID(harness)
	p.DefaultEffort = protocol.EffortLevel(effort)
	p.Favorites = []protocol.FavoriteModelSlot{}
	_ = json.Unmarshal(rawFavs, &p.Favorites)
	p.DismissedCards = decodeDismissedCards(rawDismissed)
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
	if patch.DismissedCards != nil {
		cur.DismissedCards = NormalizeDismissedCards(*patch.DismissedCards)
	}

	favsJSON, err := json.Marshal(cur.Favorites)
	if err != nil {
		return protocol.UserPreferences{}, fmt.Errorf("marshal favorites: %w", err)
	}
	dismissedJSON, err := json.Marshal(NormalizeDismissedCards(cur.DismissedCards))
	if err != nil {
		return protocol.UserPreferences{}, fmt.Errorf("marshal dismissed cards: %w", err)
	}

	now := time.Now().UTC()
	var harness, effort string
	var rawFavs, rawDismissed []byte
	var updatedAt time.Time

	// answer_ads is written only when it is in the patch: saving another setting at the same moment
	// must not turn ads on again.
	err = d.pool.QueryRow(ctx, `
		UPDATE user_preferences
		SET theme_mode = $2, color_theme = $3, code_font_size = $4,
			diff_view = $5, diff_colors = $6, bg_effect = $7, enter_to_send = $8,
			default_harness = $9, default_model_key = $10, default_route_id = $11,
			default_effort = $12, default_fast_mode = $13, model_grouping = $14,
			favorites = $15, updated_at = $16, dismissed_cards = $17,
			answer_ads = COALESCE($18, answer_ads)
		WHERE user_id = $1
		RETURNING user_id, workspace_id, theme_mode, color_theme, code_font_size,
			diff_view, diff_colors, bg_effect, enter_to_send,
			default_harness, default_model_key, default_route_id, default_effort,
			default_fast_mode, model_grouping, favorites, dismissed_cards, answer_ads, updated_at
	`, cur.UserID, cur.ThemeMode, cur.ColorTheme, cur.CodeFontSize,
		cur.DiffView, cur.DiffColors, cur.BgEffect, cur.EnterToSend,
		string(cur.DefaultHarness), cur.DefaultModelKey, cur.DefaultRouteID,
		string(cur.DefaultEffort), cur.DefaultFastMode, cur.ModelGrouping,
		favsJSON, now, dismissedJSON, patch.AnswerAds).Scan(
		&cur.UserID, &cur.WorkspaceID, &cur.ThemeMode, &cur.ColorTheme, &cur.CodeFontSize,
		&cur.DiffView, &cur.DiffColors, &cur.BgEffect, &cur.EnterToSend,
		&harness, &cur.DefaultModelKey, &cur.DefaultRouteID, &effort,
		&cur.DefaultFastMode, &cur.ModelGrouping, &rawFavs, &rawDismissed, &cur.AnswerAds, &updatedAt,
	)
	if err != nil {
		return protocol.UserPreferences{}, mapNotFound(err)
	}
	cur.DefaultHarness = protocol.HarnessID(harness)
	cur.DefaultEffort = protocol.EffortLevel(effort)
	cur.Favorites = []protocol.FavoriteModelSlot{}
	_ = json.Unmarshal(rawFavs, &cur.Favorites)
	cur.DismissedCards = decodeDismissedCards(rawDismissed)
	cur.UpdatedAt = formatTS(updatedAt)
	return cur, nil
}

// DismissibleCards are the sidebar cards a person may close (TON-196). Other ids are dropped,
// so the column never grows with arbitrary client input.
var DismissibleCards = map[string]bool{"finish-setup": true, "magpie-guide": true, "connect-github": true}

// NormalizeDismissedCards keeps known card ids, once each, in a stable order.
func NormalizeDismissedCards(ids []string) []string {
	out := []string{}
	seen := map[string]bool{}
	for _, id := range ids {
		id = strings.TrimSpace(id)
		if !DismissibleCards[id] || seen[id] {
			continue
		}
		seen[id] = true
		out = append(out, id)
	}
	sort.Strings(out)
	return out
}

func decodeDismissedCards(raw []byte) []string {
	var ids []string
	_ = json.Unmarshal(raw, &ids)
	return NormalizeDismissedCards(ids)
}

// --- MCP Servers ---

const mcpServerColumns = `id, workspace_id, owner_user_id, project_id, name, transport, scope, command,
			args, env, url, headers, enabled, status, last_error, created_at, updated_at, secrets_enc`

// mcpRow is a scanned mcp_servers row before its secrets are opened.
type mcpRow struct {
	m                           protocol.MCPServer
	projectID                   *string
	rawArgs, rawEnv, rawHeaders []byte
	secretsEnc                  []byte
	createdAt, updatedAt        time.Time
}

func scanMCPRow(row pgx.Row) (mcpRow, error) {
	var r mcpRow
	err := row.Scan(
		&r.m.ID, &r.m.WorkspaceID, &r.m.OwnerUserID, &r.projectID, &r.m.Name, &r.m.Transport, &r.m.Scope, &r.m.Command,
		&r.rawArgs, &r.rawEnv, &r.m.URL, &r.rawHeaders, &r.m.Enabled, &r.m.Status, &r.m.LastError, &r.createdAt, &r.updatedAt,
		&r.secretsEnc,
	)
	return r, err
}

// sealedMCPColumns returns what to store for an MCP server's env and headers: with a sealer,
// empty plaintext columns and the sealed value; without one, the plaintext.
func (d *DB) sealedMCPColumns(id string, env, headers map[string]string) (envJSON, headersJSON, enc []byte, err error) {
	if env == nil {
		env = map[string]string{}
	}
	if headers == nil {
		headers = map[string]string{}
	}
	if d.secretSealer() == nil {
		if envJSON, err = json.Marshal(env); err != nil {
			return nil, nil, nil, fmt.Errorf("marshal mcp env: %w", err)
		}
		if headersJSON, err = json.Marshal(headers); err != nil {
			return nil, nil, nil, fmt.Errorf("marshal mcp headers: %w", err)
		}
		return envJSON, headersJSON, nil, nil
	}
	enc, err = d.sealJSON(mcpSecrets{Env: env, Headers: headers}, len(env) == 0 && len(headers) == 0, mcpSecretAAD(id))
	if err != nil {
		return nil, nil, nil, fmt.Errorf("seal mcp secrets: %w", err)
	}
	return []byte("{}"), []byte("{}"), enc, nil
}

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
	envJSON, headersJSON, enc, err := d.sealedMCPColumns(m.ID, m.Env, m.Headers)
	if err != nil {
		return protocol.MCPServer{}, err
	}

	now := time.Now().UTC()
	r, err := scanMCPRow(d.pool.QueryRow(ctx, `
		INSERT INTO mcp_servers (
			id, workspace_id, owner_user_id, project_id, name, transport, scope, command,
			args, env, url, headers, enabled, status, last_error, created_at, updated_at, secrets_enc
		)
		VALUES ($1, $2, $16, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $15, $17)
		RETURNING `+mcpServerColumns,
		m.ID, m.WorkspaceID, nullableString(m.ProjectID), m.Name, m.Transport, m.Scope, m.Command,
		argsJSON, envJSON, m.URL, headersJSON, m.Enabled, m.Status, m.LastError, now, m.OwnerUserID, enc))
	if err != nil {
		return protocol.MCPServer{}, fmt.Errorf("create mcp server: %w", err)
	}
	return d.hydrateMCPServer(r), nil
}

func (d *DB) GetMCPServer(ctx context.Context, id string) (protocol.MCPServer, error) {
	r, err := scanMCPRow(d.pool.QueryRow(ctx, `
		SELECT `+mcpServerColumns+`
		FROM mcp_servers WHERE id = $1
	`, id))
	if err != nil {
		return protocol.MCPServer{}, mapNotFound(err)
	}
	return d.hydrateMCPServer(r), nil
}

func (d *DB) ListMCPServers(ctx context.Context, workspaceID, projectID string) ([]protocol.MCPServer, error) {
	return d.ListMCPServersForUser(ctx, workspaceID, "", projectID)
}

func (d *DB) ListMCPServersForUser(ctx context.Context, workspaceID, userID, projectID string) ([]protocol.MCPServer, error) {
	if workspaceID == "" {
		workspaceID = DefaultWorkspaceID
	}
	rows, err := d.pool.Query(ctx, `
		SELECT `+mcpServerColumns+`
		FROM mcp_servers
		WHERE workspace_id = $1
			AND ($2 = '' OR project_id = $2 OR project_id IS NULL)
			AND (scope NOT IN ('user', 'personal') OR owner_user_id = '' OR ($3 <> '' AND owner_user_id = $3))
			AND NOT EXISTS (SELECT 1 FROM projects p WHERE p.id = mcp_servers.project_id AND p.only_user_id NOT IN ('', $3))
		ORDER BY created_at ASC
	`, workspaceID, projectID, userID)
	if err != nil {
		return nil, fmt.Errorf("list mcp servers: %w", err)
	}
	defer rows.Close()

	out := make([]protocol.MCPServer, 0)
	for rows.Next() {
		r, err := scanMCPRow(rows)
		if err != nil {
			return nil, fmt.Errorf("scan mcp server: %w", err)
		}
		out = append(out, d.hydrateMCPServer(r))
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
	envJSON, headersJSON, enc, err := d.sealedMCPColumns(m.ID, m.Env, m.Headers)
	if err != nil {
		return protocol.MCPServer{}, err
	}

	now := time.Now().UTC()
	r, err := scanMCPRow(d.pool.QueryRow(ctx, `
		UPDATE mcp_servers
		SET project_id = $2, name = $3, transport = $4, scope = $5, command = $6,
			args = $7, env = $8, url = $9, headers = $10, enabled = $11,
			status = $12, last_error = $13, updated_at = $14, secrets_enc = $15
		WHERE id = $1
		RETURNING `+mcpServerColumns,
		m.ID, nullableString(m.ProjectID), m.Name, m.Transport, m.Scope, m.Command,
		argsJSON, envJSON, m.URL, headersJSON, m.Enabled, m.Status, m.LastError, now, enc))
	if err != nil {
		return protocol.MCPServer{}, mapNotFound(err)
	}
	return d.hydrateMCPServer(r), nil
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

// hydrateMCPServer opens a row's sealed env and headers (each falls back to its plaintext
// column when the sealed value doesn't have it).
func (d *DB) hydrateMCPServer(r mcpRow) protocol.MCPServer {
	m := r.m
	m.ProjectID = derefString(r.projectID)
	m.Args = []string{}
	_ = json.Unmarshal(r.rawArgs, &m.Args)
	m.Env = decodeStringMap(r.rawEnv)
	m.Headers = decodeStringMap(r.rawHeaders)
	var sec mcpSecrets
	if err := d.openJSON(r.secretsEnc, mcpSecretAAD(m.ID), &sec); err != nil {
		logSecretOpenFailure("mcp server", m.ID, err)
	} else {
		if len(m.Env) == 0 && len(sec.Env) > 0 {
			m.Env = sec.Env
		}
		if len(m.Headers) == 0 && len(sec.Headers) > 0 {
			m.Headers = sec.Headers
		}
	}
	m.CreatedAt = formatTS(r.createdAt)
	m.UpdatedAt = formatTS(r.updatedAt)
	return m
}
