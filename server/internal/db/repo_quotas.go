package db

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// UsageSummary aggregates token and cost telemetry across a workspace or time window.
type UsageSummary struct {
	TotalTurns       int64   `json:"totalTurns"`
	InputTokens      int64   `json:"inputTokens"`
	OutputTokens     int64   `json:"outputTokens"`
	CacheReadTokens  int64   `json:"cacheReadTokens"`
	CacheWriteTokens int64   `json:"cacheWriteTokens"`
	ReasoningTokens  int64   `json:"reasoningTokens"`
	TotalTokens      int64   `json:"totalTokens"`
	TotalCostUSD     float64 `json:"totalCostUsd"`
}

// --- Subscription Quotas ---

func (d *DB) UpsertQuota(ctx context.Context, q protocol.QuotaStatus) (protocol.QuotaStatus, error) {
	if q.ID == "" {
		q.ID = uuid.NewString()
	}
	if q.WorkspaceID == "" {
		q.WorkspaceID = DefaultWorkspaceID
	}
	if q.AuthState == "" {
		q.AuthState = protocol.AuthStateUnknown
	}
	windows := q.Windows
	if windows == nil {
		windows = []protocol.QuotaWindow{}
	}
	windowsJSON, err := json.Marshal(windows)
	if err != nil {
		return protocol.QuotaStatus{}, fmt.Errorf("marshal quota windows: %w", err)
	}

	now := time.Now().UTC()
	var probedAt *time.Time
	if q.ProbedAt != "" {
		if ts, err := time.Parse(time.RFC3339Nano, q.ProbedAt); err == nil {
			utc := ts.UTC()
			probedAt = &utc
		}
	}
	if probedAt == nil {
		probedAt = &now
	}

	var src, authState string
	var rawWindows []byte
	var dbProbedAt *time.Time
	var updatedAt time.Time

	err = d.pool.QueryRow(ctx, `
		INSERT INTO subscription_quotas (
			id, workspace_id, target_id, node_id, provider, source, auth_state,
			plan_tier, account_label, balance, windows, probed_at, updated_at
		)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13)
		ON CONFLICT (workspace_id, target_id, provider, source, account_label) DO UPDATE SET
			node_id = EXCLUDED.node_id,
			auth_state = EXCLUDED.auth_state,
			plan_tier = EXCLUDED.plan_tier,
			balance = EXCLUDED.balance,
			windows = EXCLUDED.windows,
			probed_at = EXCLUDED.probed_at,
			updated_at = EXCLUDED.updated_at
		RETURNING id, workspace_id, target_id, node_id, provider, source, auth_state,
			plan_tier, account_label, balance, windows, probed_at, updated_at
	`, q.ID, q.WorkspaceID, q.TargetID, q.NodeID, q.Provider, string(q.Source), string(q.AuthState),
		q.PlanTier, q.AccountLabel, q.Balance, windowsJSON, probedAt, now).Scan(
		&q.ID, &q.WorkspaceID, &q.TargetID, &q.NodeID, &q.Provider, &src, &authState,
		&q.PlanTier, &q.AccountLabel, &q.Balance, &rawWindows, &dbProbedAt, &updatedAt,
	)
	if err != nil {
		return protocol.QuotaStatus{}, fmt.Errorf("upsert quota: %w", err)
	}
	q.Source = protocol.QuotaSource(src)
	q.AuthState = protocol.QuotaAuthState(authState)
	q.Windows = []protocol.QuotaWindow{}
	_ = json.Unmarshal(rawWindows, &q.Windows)
	q.ProbedAt = formatOptionalTS(dbProbedAt)
	q.UpdatedAt = formatTS(updatedAt)
	return q, nil
}

func (d *DB) ListQuotas(ctx context.Context, workspaceID string) ([]protocol.QuotaStatus, error) {
	if workspaceID == "" {
		workspaceID = DefaultWorkspaceID
	}
	rows, err := d.pool.Query(ctx, `
		SELECT id, workspace_id, target_id, node_id, provider, source, auth_state,
			plan_tier, account_label, balance, windows, probed_at, updated_at
		FROM subscription_quotas
		WHERE workspace_id = $1
		ORDER BY provider ASC, source ASC, account_label ASC
	`, workspaceID)
	if err != nil {
		return nil, fmt.Errorf("list quotas: %w", err)
	}
	defer rows.Close()

	out := make([]protocol.QuotaStatus, 0)
	for rows.Next() {
		var q protocol.QuotaStatus
		var src, authState string
		var rawWindows []byte
		var dbProbedAt *time.Time
		var updatedAt time.Time
		if err := rows.Scan(
			&q.ID, &q.WorkspaceID, &q.TargetID, &q.NodeID, &q.Provider, &src, &authState,
			&q.PlanTier, &q.AccountLabel, &q.Balance, &rawWindows, &dbProbedAt, &updatedAt,
		); err != nil {
			return nil, fmt.Errorf("scan quota: %w", err)
		}
		q.Source = protocol.QuotaSource(src)
		q.AuthState = protocol.QuotaAuthState(authState)
		q.Windows = []protocol.QuotaWindow{}
		_ = json.Unmarshal(rawWindows, &q.Windows)
		q.ProbedAt = formatOptionalTS(dbProbedAt)
		q.UpdatedAt = formatTS(updatedAt)
		out = append(out, q)
	}
	return out, rows.Err()
}

// --- Provider Configs ---

func computeAPIKeyHint(key string) string {
	k := strings.TrimSpace(key)
	if k == "" {
		return ""
	}
	if len(k) <= 8 {
		return "****"
	}
	return k[:4] + "..." + k[len(k)-4:]
}

func (d *DB) CreateProviderConfig(ctx context.Context, p protocol.ProviderConfig) (protocol.ProviderConfig, error) {
	if p.ID == "" {
		p.ID = uuid.NewString()
	}
	if p.WorkspaceID == "" {
		p.WorkspaceID = DefaultWorkspaceID
	}
	if p.RouteKind == "" {
		p.RouteKind = protocol.RouteKindBYOK
	}
	if p.Scope != "personal" {
		p.Scope = "workspace"
	}
	if p.APIKey != "" && p.APIKeyHint == "" {
		p.APIKeyHint = computeAPIKeyHint(p.APIKey)
	}
	models := p.Models
	if models == nil {
		models = []string{}
	}
	modelsJSON, err := json.Marshal(models)
	if err != nil {
		return protocol.ProviderConfig{}, fmt.Errorf("marshal provider models: %w", err)
	}
	headers := p.Headers
	if headers == nil {
		headers = map[string]string{}
	}
	headersJSON, err := json.Marshal(headers)
	if err != nil {
		return protocol.ProviderConfig{}, fmt.Errorf("marshal provider headers: %w", err)
	}

	now := time.Now().UTC()
	var routeKind string
	var rawModels, rawHeaders []byte
	var createdAt, updatedAt time.Time

	err = d.pool.QueryRow(ctx, `
		INSERT INTO provider_configs (
			id, workspace_id, owner_user_id, scope, name, kind, route_kind, base_url, wire_api,
			api_key, api_key_hint, headers, models, enabled, discovered,
			created_at, updated_at
		)
		VALUES ($1, $2, $15, $16, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $14)
		RETURNING id, workspace_id, owner_user_id, scope, name, kind, route_kind, base_url, wire_api,
			api_key, api_key_hint, headers, models, enabled, discovered,
			created_at, updated_at
	`, p.ID, p.WorkspaceID, p.Name, p.Kind, string(p.RouteKind), p.BaseURL, p.WireAPI,
		p.APIKey, p.APIKeyHint, headersJSON, modelsJSON, p.Enabled, p.Discovered, now, p.OwnerUserID, p.Scope).Scan(
		&p.ID, &p.WorkspaceID, &p.OwnerUserID, &p.Scope, &p.Name, &p.Kind, &routeKind, &p.BaseURL, &p.WireAPI,
		&p.APIKey, &p.APIKeyHint, &rawHeaders, &rawModels, &p.Enabled, &p.Discovered,
		&createdAt, &updatedAt,
	)
	if err != nil {
		return protocol.ProviderConfig{}, fmt.Errorf("create provider config: %w", err)
	}
	return hydrateProviderConfig(p, routeKind, rawHeaders, rawModels, createdAt, updatedAt), nil
}

func (d *DB) GetProviderConfig(ctx context.Context, id string) (protocol.ProviderConfig, error) {
	var p protocol.ProviderConfig
	var routeKind string
	var rawModels, rawHeaders []byte
	var createdAt, updatedAt time.Time

	err := d.pool.QueryRow(ctx, `
		SELECT id, workspace_id, owner_user_id, scope, name, kind, route_kind, base_url, wire_api,
			api_key, api_key_hint, headers, models, enabled, discovered,
			created_at, updated_at
		FROM provider_configs WHERE id = $1
	`, id).Scan(
		&p.ID, &p.WorkspaceID, &p.OwnerUserID, &p.Scope, &p.Name, &p.Kind, &routeKind, &p.BaseURL, &p.WireAPI,
		&p.APIKey, &p.APIKeyHint, &rawHeaders, &rawModels, &p.Enabled, &p.Discovered,
		&createdAt, &updatedAt,
	)
	if err != nil {
		return protocol.ProviderConfig{}, mapNotFound(err)
	}
	return hydrateProviderConfig(p, routeKind, rawHeaders, rawModels, createdAt, updatedAt), nil
}

func (d *DB) ListProviderConfigs(ctx context.Context, workspaceID string) ([]protocol.ProviderConfig, error) {
	return d.ListProviderConfigsForUser(ctx, workspaceID, "")
}

// ListProviderConfigsForUser returns workspace-scoped providers plus personal providers owned
// by userID. When userID is empty, only workspace-scoped providers are returned (except in
// legacy single-user callers that have no personal providers).
func (d *DB) ListProviderConfigsForUser(ctx context.Context, workspaceID, userID string) ([]protocol.ProviderConfig, error) {
	if workspaceID == "" {
		workspaceID = DefaultWorkspaceID
	}
	rows, err := d.pool.Query(ctx, `
		SELECT id, workspace_id, owner_user_id, scope, name, kind, route_kind, base_url, wire_api,
			api_key, api_key_hint, headers, models, enabled, discovered,
			created_at, updated_at
		FROM provider_configs
		WHERE workspace_id = $1
			AND (scope = 'workspace' OR ($2 <> '' AND scope = 'personal' AND owner_user_id = $2))
		ORDER BY created_at ASC
	`, workspaceID, userID)
	if err != nil {
		return nil, fmt.Errorf("list provider configs: %w", err)
	}
	defer rows.Close()

	out := make([]protocol.ProviderConfig, 0)
	for rows.Next() {
		var p protocol.ProviderConfig
		var routeKind string
		var rawModels, rawHeaders []byte
		var createdAt, updatedAt time.Time
		if err := rows.Scan(
			&p.ID, &p.WorkspaceID, &p.OwnerUserID, &p.Scope, &p.Name, &p.Kind, &routeKind, &p.BaseURL, &p.WireAPI,
			&p.APIKey, &p.APIKeyHint, &rawHeaders, &rawModels, &p.Enabled, &p.Discovered,
			&createdAt, &updatedAt,
		); err != nil {
			return nil, fmt.Errorf("scan provider config: %w", err)
		}
		out = append(out, hydrateProviderConfig(p, routeKind, rawHeaders, rawModels, createdAt, updatedAt))
	}
	return out, rows.Err()
}

// UpdateProviderConfig updates a provider config; if apiKey is empty and clearAPIKey is false,
// the existing stored API key and hint are preserved.
func (d *DB) UpdateProviderConfig(ctx context.Context, p protocol.ProviderConfig, clearAPIKey bool) (protocol.ProviderConfig, error) {
	if p.RouteKind == "" {
		p.RouteKind = protocol.RouteKindBYOK
	}
	if p.Scope != "personal" {
		p.Scope = "workspace"
	}
	hint := ""
	if p.APIKey != "" {
		hint = computeAPIKeyHint(p.APIKey)
	}
	models := p.Models
	if models == nil {
		models = []string{}
	}
	modelsJSON, err := json.Marshal(models)
	if err != nil {
		return protocol.ProviderConfig{}, fmt.Errorf("marshal provider models: %w", err)
	}
	headers := p.Headers
	if headers == nil {
		headers = map[string]string{}
	}
	headersJSON, err := json.Marshal(headers)
	if err != nil {
		return protocol.ProviderConfig{}, fmt.Errorf("marshal provider headers: %w", err)
	}

	now := time.Now().UTC()
	var routeKind string
	var rawModels, rawHeaders []byte
	var createdAt, updatedAt time.Time

	err = d.pool.QueryRow(ctx, `
		UPDATE provider_configs
		SET name = $2, kind = $3, route_kind = $4, base_url = $5, wire_api = $6,
			api_key = CASE WHEN $7 THEN '' WHEN $8 <> '' THEN $8 ELSE api_key END,
			api_key_hint = CASE WHEN $7 THEN '' WHEN $8 <> '' THEN $9 ELSE api_key_hint END,
			headers = $10, models = $11, enabled = $12, discovered = $13, scope = $15, updated_at = $14
		WHERE id = $1
		RETURNING id, workspace_id, owner_user_id, scope, name, kind, route_kind, base_url, wire_api,
			api_key, api_key_hint, headers, models, enabled, discovered,
			created_at, updated_at
	`, p.ID, p.Name, p.Kind, string(p.RouteKind), p.BaseURL, p.WireAPI,
		clearAPIKey, p.APIKey, hint, headersJSON, modelsJSON, p.Enabled, p.Discovered, now, p.Scope).Scan(
		&p.ID, &p.WorkspaceID, &p.OwnerUserID, &p.Scope, &p.Name, &p.Kind, &routeKind, &p.BaseURL, &p.WireAPI,
		&p.APIKey, &p.APIKeyHint, &rawHeaders, &rawModels, &p.Enabled, &p.Discovered,
		&createdAt, &updatedAt,
	)
	if err != nil {
		return protocol.ProviderConfig{}, mapNotFound(err)
	}
	return hydrateProviderConfig(p, routeKind, rawHeaders, rawModels, createdAt, updatedAt), nil
}

func (d *DB) DeleteProviderConfig(ctx context.Context, id string) error {
	ct, err := d.pool.Exec(ctx, `DELETE FROM provider_configs WHERE id = $1`, id)
	if err != nil {
		return fmt.Errorf("delete provider config: %w", err)
	}
	if ct.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

func hydrateProviderConfig(
	p protocol.ProviderConfig,
	routeKind string,
	rawHeaders, rawModels []byte,
	createdAt, updatedAt time.Time,
) protocol.ProviderConfig {
	p.RouteKind = protocol.ModelRouteKind(routeKind)
	p.HasAPIKey = p.APIKey != ""
	p.Models = []string{}
	_ = json.Unmarshal(rawModels, &p.Models)
	if len(rawHeaders) > 0 {
		hdrs := map[string]string{}
		if json.Unmarshal(rawHeaders, &hdrs) == nil && len(hdrs) > 0 {
			p.Headers = hdrs
		}
	}
	p.CreatedAt = formatTS(createdAt)
	p.UpdatedAt = formatTS(updatedAt)
	return p
}

// --- Turn Usage ---

// InsertTurnUsage records usage for a turn and atomically updates last_usage and total_cost_usd on the parent thread.
func (d *DB) InsertTurnUsage(ctx context.Context, u protocol.TurnUsage) (protocol.TurnUsage, error) {
	if u.ID == "" {
		u.ID = uuid.NewString()
	}
	if u.TotalTokens == 0 {
		u.TotalTokens = u.InputTokens + u.OutputTokens + u.CacheReadTokens + u.CacheWriteTokens + u.ReasoningTokens
	}
	now := time.Now().UTC()

	tx, err := d.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return protocol.TurnUsage{}, fmt.Errorf("begin turn usage tx: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	// Upsert by turn_id so mid-turn live usage updates never create duplicate rows or double-count cost.
	var existingID string
	var prevCost float64
	if strings.TrimSpace(u.TurnID) != "" {
		_ = tx.QueryRow(ctx, `
			SELECT id, cost_usd FROM turn_usage WHERE turn_id = $1 ORDER BY created_at DESC LIMIT 1
		`, u.TurnID).Scan(&existingID, &prevCost)
	}

	if existingID != "" {
		err = tx.QueryRow(ctx, `
			UPDATE turn_usage
			SET provider = $2,
				model_key = $3,
				input_tokens = $4,
				output_tokens = $5,
				cache_read_tokens = $6,
				cache_write_tokens = $7,
				reasoning_tokens = $8,
				total_tokens = $9,
				cost_usd = $10,
				context_used_percent = COALESCE($11, context_used_percent),
				context_window = COALESCE($12, context_window)
			WHERE id = $1
			RETURNING id, turn_id, thread_id, provider, model_key,
				input_tokens, output_tokens, cache_read_tokens, cache_write_tokens,
				reasoning_tokens, total_tokens, cost_usd, context_used_percent, context_window
		`, existingID, u.Provider, u.ModelKey,
			u.InputTokens, u.OutputTokens, u.CacheReadTokens, u.CacheWriteTokens,
			u.ReasoningTokens, u.TotalTokens, u.CostUSD, u.ContextUsedPercent, u.ContextWindow).Scan(
			&u.ID, &u.TurnID, &u.ThreadID, &u.Provider, &u.ModelKey,
			&u.InputTokens, &u.OutputTokens, &u.CacheReadTokens, &u.CacheWriteTokens,
			&u.ReasoningTokens, &u.TotalTokens, &u.CostUSD, &u.ContextUsedPercent, &u.ContextWindow,
		)
	} else {
		err = tx.QueryRow(ctx, `
			INSERT INTO turn_usage (
				id, turn_id, thread_id, provider, model_key,
				input_tokens, output_tokens, cache_read_tokens, cache_write_tokens,
				reasoning_tokens, total_tokens, cost_usd, context_used_percent, context_window, created_at
			)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15)
			RETURNING id, turn_id, thread_id, provider, model_key,
				input_tokens, output_tokens, cache_read_tokens, cache_write_tokens,
				reasoning_tokens, total_tokens, cost_usd, context_used_percent, context_window
		`, u.ID, u.TurnID, u.ThreadID, u.Provider, u.ModelKey,
			u.InputTokens, u.OutputTokens, u.CacheReadTokens, u.CacheWriteTokens,
			u.ReasoningTokens, u.TotalTokens, u.CostUSD, u.ContextUsedPercent, u.ContextWindow, now).Scan(
			&u.ID, &u.TurnID, &u.ThreadID, &u.Provider, &u.ModelKey,
			&u.InputTokens, &u.OutputTokens, &u.CacheReadTokens, &u.CacheWriteTokens,
			&u.ReasoningTokens, &u.TotalTokens, &u.CostUSD, &u.ContextUsedPercent, &u.ContextWindow,
		)
	}
	if err != nil {
		return protocol.TurnUsage{}, fmt.Errorf("insert turn usage: %w", err)
	}

	costDelta := u.CostUSD - prevCost
	lastUsageJSON, _ := json.Marshal(u)
	if _, err := tx.Exec(ctx, `
		UPDATE threads
		SET last_usage = $2,
			total_cost_usd = total_cost_usd + $3,
			updated_at = $4
		WHERE id = $1
	`, u.ThreadID, lastUsageJSON, costDelta, now); err != nil {
		return protocol.TurnUsage{}, fmt.Errorf("accumulate thread usage: %w", err)
	}

	if err := tx.Commit(ctx); err != nil {
		return protocol.TurnUsage{}, fmt.Errorf("commit turn usage tx: %w", err)
	}
	return u, nil
}

func (d *DB) ListTurnUsage(ctx context.Context, threadID string) ([]protocol.TurnUsage, error) {
	rows, err := d.pool.Query(ctx, `
		SELECT id, turn_id, thread_id, provider, model_key,
			input_tokens, output_tokens, cache_read_tokens, cache_write_tokens,
			reasoning_tokens, total_tokens, cost_usd, context_used_percent, context_window
		FROM turn_usage
		WHERE thread_id = $1
		ORDER BY created_at ASC
	`, threadID)
	if err != nil {
		return nil, fmt.Errorf("list turn usage: %w", err)
	}
	defer rows.Close()

	out := make([]protocol.TurnUsage, 0)
	for rows.Next() {
		var u protocol.TurnUsage
		if err := rows.Scan(
			&u.ID, &u.TurnID, &u.ThreadID, &u.Provider, &u.ModelKey,
			&u.InputTokens, &u.OutputTokens, &u.CacheReadTokens, &u.CacheWriteTokens,
			&u.ReasoningTokens, &u.TotalTokens, &u.CostUSD, &u.ContextUsedPercent, &u.ContextWindow,
		); err != nil {
			return nil, fmt.Errorf("scan turn usage: %w", err)
		}
		out = append(out, u)
	}
	return out, rows.Err()
}

func (d *DB) GetWorkspaceUsageSummary(ctx context.Context, workspaceID string, since *time.Time) (UsageSummary, error) {
	if workspaceID == "" {
		workspaceID = DefaultWorkspaceID
	}
	var s UsageSummary
	err := d.pool.QueryRow(ctx, `
		SELECT
			COUNT(u.id),
			COALESCE(SUM(u.input_tokens), 0),
			COALESCE(SUM(u.output_tokens), 0),
			COALESCE(SUM(u.cache_read_tokens), 0),
			COALESCE(SUM(u.cache_write_tokens), 0),
			COALESCE(SUM(u.reasoning_tokens), 0),
			COALESCE(SUM(u.total_tokens), 0),
			COALESCE(SUM(u.cost_usd), 0)
		FROM turn_usage u
		INNER JOIN threads t ON t.id = u.thread_id
		WHERE t.workspace_id = $1 AND ($2::timestamptz IS NULL OR u.created_at >= $2)
	`, workspaceID, since).Scan(
		&s.TotalTurns,
		&s.InputTokens,
		&s.OutputTokens,
		&s.CacheReadTokens,
		&s.CacheWriteTokens,
		&s.ReasoningTokens,
		&s.TotalTokens,
		&s.TotalCostUSD,
	)
	if err != nil {
		return UsageSummary{}, fmt.Errorf("get workspace usage summary: %w", err)
	}
	return s, nil
}

// QueryUsageAnalytics computes usage totals, harness & model breakdowns,
// daily heatmap/timeline buckets, and recent per-turn rows across turn_usage, turns, and threads.
func (d *DB) QueryUsageAnalytics(
	ctx context.Context,
	workspaceID string,
	fromTime, toTime *time.Time,
	harnessFilter string,
	limit int,
) (protocol.UsageAnalyticsResponse, error) {
	return d.QueryUsageAnalyticsForUser(ctx, workspaceID, "", fromTime, toTime, harnessFilter, limit)
}

// QueryUsageAnalyticsForUser scopes per-turn rows (and thread titles) so other users' private
// threads are never exposed to viewerUserID (even workspace admins).
func (d *DB) QueryUsageAnalyticsForUser(
	ctx context.Context,
	workspaceID, viewerUserID string,
	fromTime, toTime *time.Time,
	harnessFilter string,
	limit int,
) (protocol.UsageAnalyticsResponse, error) {
	if workspaceID == "" {
		workspaceID = DefaultWorkspaceID
	}
	harnessFilter = strings.TrimSpace(harnessFilter)
	if strings.EqualFold(harnessFilter, "all") {
		harnessFilter = ""
	}
	if limit <= 0 {
		limit = 50
	}
	if limit > 500 {
		limit = 500
	}

	res := protocol.UsageAnalyticsResponse{
		Harness:   harnessFilter,
		ByHarness: make([]protocol.UsageBreakdownRow, 0),
		ByModel:   make([]protocol.UsageBreakdownRow, 0),
		Daily:     make([]protocol.UsageDailyPoint, 0),
		Turns:     make([]protocol.UsageTurnRow, 0),
	}
	if fromTime != nil {
		res.From = formatTS(fromTime.UTC())
	}
	if toTime != nil {
		res.To = formatTS(toTime.UTC())
	}

	// 1. Totals
	if err := d.pool.QueryRow(ctx, `
		SELECT
			COALESCE(SUM(u.total_tokens), 0),
			COALESCE(SUM(u.input_tokens), 0),
			COALESCE(SUM(u.output_tokens), 0),
			COALESCE(SUM(u.cache_read_tokens), 0),
			COALESCE(SUM(u.cache_write_tokens), 0),
			COALESCE(SUM(u.reasoning_tokens), 0),
			COALESCE(SUM(u.cost_usd), 0),
			COUNT(DISTINCT u.turn_id),
			COUNT(DISTINCT u.thread_id)
		FROM turn_usage u
		INNER JOIN turns tr ON tr.id = u.turn_id
		INNER JOIN threads th ON th.id = u.thread_id
		WHERE th.workspace_id = $1
			AND ($5 = '' OR th.visibility = 'workspace' OR th.created_by_user_id = $5)
			AND ($2::timestamptz IS NULL OR u.created_at >= $2)
			AND ($3::timestamptz IS NULL OR u.created_at <= $3)
			AND ($4 = '' OR tr.harness = $4)
	`, workspaceID, fromTime, toTime, harnessFilter, viewerUserID).Scan(
		&res.Totals.TotalTokens,
		&res.Totals.InputTokens,
		&res.Totals.OutputTokens,
		&res.Totals.CacheReadTokens,
		&res.Totals.CacheWriteTokens,
		&res.Totals.ReasoningTokens,
		&res.Totals.TotalCostUSD,
		&res.Totals.TurnCount,
		&res.Totals.ThreadCount,
	); err != nil {
		return protocol.UsageAnalyticsResponse{}, fmt.Errorf("query usage totals: %w", err)
	}

	// 2. Breakdown by harness
	hRows, err := d.pool.Query(ctx, `
		SELECT
			COALESCE(NULLIF(tr.harness, ''), 'unknown') AS harness_key,
			COALESCE(SUM(u.total_tokens), 0) AS tokens,
			COALESCE(SUM(u.input_tokens), 0) AS input_tokens,
			COALESCE(SUM(u.output_tokens), 0) AS output_tokens,
			COALESCE(SUM(u.cache_read_tokens + u.cache_write_tokens), 0) AS cache_tokens,
			COUNT(DISTINCT u.turn_id) AS turns,
			COUNT(DISTINCT u.thread_id) AS sessions,
			COALESCE(SUM(u.cost_usd), 0) AS cost_usd
		FROM turn_usage u
		INNER JOIN turns tr ON tr.id = u.turn_id
		INNER JOIN threads th ON th.id = u.thread_id
		WHERE th.workspace_id = $1
			AND ($5 = '' OR th.visibility = 'workspace' OR th.created_by_user_id = $5)
			AND ($2::timestamptz IS NULL OR u.created_at >= $2)
			AND ($3::timestamptz IS NULL OR u.created_at <= $3)
			AND ($4 = '' OR tr.harness = $4)
		GROUP BY harness_key
		ORDER BY tokens DESC, cost_usd DESC, harness_key ASC
	`, workspaceID, fromTime, toTime, harnessFilter, viewerUserID)
	if err != nil {
		return protocol.UsageAnalyticsResponse{}, fmt.Errorf("query usage by harness: %w", err)
	}
	for hRows.Next() {
		var row protocol.UsageBreakdownRow
		if err := hRows.Scan(
			&row.Key, &row.Tokens, &row.InputTokens, &row.OutputTokens,
			&row.CacheTokens, &row.Turns, &row.Sessions, &row.CostUSD,
		); err != nil {
			hRows.Close()
			return protocol.UsageAnalyticsResponse{}, fmt.Errorf("scan usage by harness: %w", err)
		}
		row.Label = harnessDisplayLabel(row.Key)
		res.ByHarness = append(res.ByHarness, row)
	}
	if err := hRows.Err(); err != nil {
		hRows.Close()
		return protocol.UsageAnalyticsResponse{}, fmt.Errorf("iterate usage by harness: %w", err)
	}
	hRows.Close()

	// 3. Breakdown by model
	mRows, err := d.pool.Query(ctx, `
		SELECT
			COALESCE(NULLIF(u.model_key, ''), NULLIF(tr.model_key, ''), 'unknown') AS resolved_model_key,
			COALESCE(SUM(u.total_tokens), 0) AS tokens,
			COALESCE(SUM(u.input_tokens), 0) AS input_tokens,
			COALESCE(SUM(u.output_tokens), 0) AS output_tokens,
			COALESCE(SUM(u.cache_read_tokens + u.cache_write_tokens), 0) AS cache_tokens,
			COUNT(DISTINCT u.turn_id) AS turns,
			COUNT(DISTINCT u.thread_id) AS sessions,
			COALESCE(SUM(u.cost_usd), 0) AS cost_usd
		FROM turn_usage u
		INNER JOIN turns tr ON tr.id = u.turn_id
		INNER JOIN threads th ON th.id = u.thread_id
		WHERE th.workspace_id = $1
			AND ($5 = '' OR th.visibility = 'workspace' OR th.created_by_user_id = $5)
			AND ($2::timestamptz IS NULL OR u.created_at >= $2)
			AND ($3::timestamptz IS NULL OR u.created_at <= $3)
			AND ($4 = '' OR tr.harness = $4)
		GROUP BY resolved_model_key
		ORDER BY tokens DESC, cost_usd DESC, resolved_model_key ASC
	`, workspaceID, fromTime, toTime, harnessFilter, viewerUserID)
	if err != nil {
		return protocol.UsageAnalyticsResponse{}, fmt.Errorf("query usage by model: %w", err)
	}
	for mRows.Next() {
		var row protocol.UsageBreakdownRow
		if err := mRows.Scan(
			&row.Key, &row.Tokens, &row.InputTokens, &row.OutputTokens,
			&row.CacheTokens, &row.Turns, &row.Sessions, &row.CostUSD,
		); err != nil {
			mRows.Close()
			return protocol.UsageAnalyticsResponse{}, fmt.Errorf("scan usage by model: %w", err)
		}
		row.Label = row.Key
		res.ByModel = append(res.ByModel, row)
	}
	if err := mRows.Err(); err != nil {
		mRows.Close()
		return protocol.UsageAnalyticsResponse{}, fmt.Errorf("iterate usage by model: %w", err)
	}
	mRows.Close()

	// 4. Daily buckets (UTC YYYY-MM-DD)
	dRows, err := d.pool.Query(ctx, `
		SELECT
			TO_CHAR(u.created_at AT TIME ZONE 'UTC', 'YYYY-MM-DD') AS day,
			COALESCE(SUM(u.total_tokens), 0) AS total_tokens,
			COALESCE(SUM(u.input_tokens), 0) AS input_tokens,
			COALESCE(SUM(u.output_tokens), 0) AS output_tokens,
			COALESCE(SUM(u.cache_read_tokens + u.cache_write_tokens), 0) AS cache_tokens,
			COALESCE(SUM(u.cost_usd), 0) AS cost_usd,
			COUNT(DISTINCT u.turn_id) AS turns
		FROM turn_usage u
		INNER JOIN turns tr ON tr.id = u.turn_id
		INNER JOIN threads th ON th.id = u.thread_id
		WHERE th.workspace_id = $1
			AND ($5 = '' OR th.visibility = 'workspace' OR th.created_by_user_id = $5)
			AND ($2::timestamptz IS NULL OR u.created_at >= $2)
			AND ($3::timestamptz IS NULL OR u.created_at <= $3)
			AND ($4 = '' OR tr.harness = $4)
		GROUP BY day
		ORDER BY day ASC
	`, workspaceID, fromTime, toTime, harnessFilter, viewerUserID)
	if err != nil {
		return protocol.UsageAnalyticsResponse{}, fmt.Errorf("query daily usage: %w", err)
	}
	dayMap := make(map[string]protocol.UsageDailyPoint)
	rawDays := make([]protocol.UsageDailyPoint, 0)
	var maxDailyTokens int64
	for dRows.Next() {
		var pt protocol.UsageDailyPoint
		if err := dRows.Scan(
			&pt.Day, &pt.TotalTokens, &pt.InputTokens, &pt.OutputTokens,
			&pt.CacheTokens, &pt.CostUSD, &pt.Turns,
		); err != nil {
			dRows.Close()
			return protocol.UsageAnalyticsResponse{}, fmt.Errorf("scan daily usage: %w", err)
		}
		if pt.TotalTokens > maxDailyTokens {
			maxDailyTokens = pt.TotalTokens
		}
		dayMap[pt.Day] = pt
		rawDays = append(rawDays, pt)
	}
	if err := dRows.Err(); err != nil {
		dRows.Close()
		return protocol.UsageAnalyticsResponse{}, fmt.Errorf("iterate daily usage: %w", err)
	}
	dRows.Close()

	// Gap-fill continuous UTC calendar days when a bounded range <= 366 days is queried.
	if fromTime != nil && toTime != nil {
		startDay := time.Date(fromTime.UTC().Year(), fromTime.UTC().Month(), fromTime.UTC().Day(), 0, 0, 0, 0, time.UTC)
		endDay := time.Date(toTime.UTC().Year(), toTime.UTC().Month(), toTime.UTC().Day(), 0, 0, 0, 0, time.UTC)
		spanDays := int(endDay.Sub(startDay)/(24*time.Hour)) + 1
		if spanDays > 0 && spanDays <= 366 {
			for cur := startDay; !cur.After(endDay); cur = cur.AddDate(0, 0, 1) {
				key := cur.Format("2006-01-02")
				if pt, ok := dayMap[key]; ok {
					pt.Intensity = computeUsageIntensity(pt.TotalTokens, maxDailyTokens)
					res.Daily = append(res.Daily, pt)
				} else {
					res.Daily = append(res.Daily, protocol.UsageDailyPoint{Day: key, Intensity: 0})
				}
			}
		} else {
			for _, pt := range rawDays {
				pt.Intensity = computeUsageIntensity(pt.TotalTokens, maxDailyTokens)
				res.Daily = append(res.Daily, pt)
			}
		}
	} else {
		for _, pt := range rawDays {
			pt.Intensity = computeUsageIntensity(pt.TotalTokens, maxDailyTokens)
			res.Daily = append(res.Daily, pt)
		}
	}

	// 5. Recent per-turn rows
	tRows, err := d.pool.Query(ctx, `
		SELECT
			u.turn_id,
			u.thread_id,
			th.title,
			COALESCE(NULLIF(tr.harness, ''), 'unknown'),
			COALESCE(NULLIF(u.model_key, ''), NULLIF(tr.model_key, ''), ''),
			u.input_tokens,
			u.output_tokens,
			u.cache_read_tokens,
			u.cache_write_tokens,
			u.reasoning_tokens,
			u.total_tokens,
			u.cost_usd,
			tr.duration_ms,
			u.created_at
		FROM turn_usage u
		INNER JOIN turns tr ON tr.id = u.turn_id
		INNER JOIN threads th ON th.id = u.thread_id
		WHERE th.workspace_id = $1
			AND ($6 = '' OR th.visibility = 'workspace' OR th.created_by_user_id = $6)
			AND ($2::timestamptz IS NULL OR u.created_at >= $2)
			AND ($3::timestamptz IS NULL OR u.created_at <= $3)
			AND ($4 = '' OR tr.harness = $4)
		ORDER BY u.created_at DESC
		LIMIT $5
	`, workspaceID, fromTime, toTime, harnessFilter, limit, viewerUserID)
	if err != nil {
		return protocol.UsageAnalyticsResponse{}, fmt.Errorf("query usage turns: %w", err)
	}
	defer tRows.Close()

	for tRows.Next() {
		var row protocol.UsageTurnRow
		var createdAt time.Time
		if err := tRows.Scan(
			&row.TurnID, &row.ThreadID, &row.ThreadTitle, &row.Harness, &row.Model,
			&row.InputTokens, &row.OutputTokens, &row.CacheReadTokens, &row.CacheWriteTokens,
			&row.ReasoningTokens, &row.TotalTokens, &row.CostUSD, &row.DurationMS, &createdAt,
		); err != nil {
			return protocol.UsageAnalyticsResponse{}, fmt.Errorf("scan usage turn row: %w", err)
		}
		row.CreatedAt = formatTS(createdAt)
		res.Turns = append(res.Turns, row)
	}
	if err := tRows.Err(); err != nil {
		return protocol.UsageAnalyticsResponse{}, fmt.Errorf("iterate usage turns: %w", err)
	}

	return res, nil
}

func harnessDisplayLabel(key string) string {
	switch strings.ToLower(strings.TrimSpace(key)) {
	case "claude-code":
		return "Claude Code"
	case "codex":
		return "Codex"
	case "opencode":
		return "OpenCode"
	default:
		return key
	}
}

func computeUsageIntensity(tokens, maxTokens int64) int {
	if tokens <= 0 || maxTokens <= 0 {
		return 0
	}
	ratio := float64(tokens) / float64(maxTokens)
	switch {
	case ratio <= 0.25:
		return 1
	case ratio <= 0.50:
		return 2
	case ratio <= 0.75:
		return 3
	default:
		return 4
	}
}
