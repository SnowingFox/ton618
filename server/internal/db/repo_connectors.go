package db

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// --- Connectors ---

const connectorColumns = `c.id, c.workspace_id, c.kind, c.name, c.bot_id, COALESCE(t.title, ''),
	c.config, c.state, c.enabled, c.status, c.last_error, c.first_message_at, c.created_at, c.updated_at`

func scanConnector(row interface{ Scan(dest ...any) error }) (protocol.Connector, error) {
	var c protocol.Connector
	var kind string
	var rawConfig, rawState []byte
	var createdAt, updatedAt time.Time
	var firstMessageAt *time.Time
	if err := row.Scan(
		&c.ID, &c.WorkspaceID, &kind, &c.Name, &c.BotID, &c.BotName,
		&rawConfig, &rawState, &c.Enabled, &c.Status, &c.LastError, &firstMessageAt, &createdAt, &updatedAt,
	); err != nil {
		return protocol.Connector{}, err
	}
	if firstMessageAt != nil {
		c.FirstMessageAt = formatTS(*firstMessageAt)
	}
	c.Kind = protocol.ConnectorKind(kind)
	switch c.Kind {
	case protocol.ConnectorKindLark:
		cfg := protocol.LarkConnectorConfig{}
		_ = json.Unmarshal(rawConfig, &cfg)
		if cfg.AllowedUsers == nil {
			cfg.AllowedUsers = []string{}
		}
		c.Lark = &cfg
	case protocol.ConnectorKindGitHub:
		cfg := protocol.GitHubConnectorConfig{}
		_ = json.Unmarshal(rawConfig, &cfg)
		if cfg.Repos == nil {
			cfg.Repos = []string{}
		}
		if cfg.AllowedLogins == nil {
			cfg.AllowedLogins = []string{}
		}
		c.GitHub = &cfg
	}
	if len(rawState) > 0 {
		c.State = json.RawMessage(rawState)
	}
	// A running (or reconnecting) connector keeps informational notes in last_error.
	if c.Status == protocol.ConnectorStatusRunning || c.Status == protocol.ConnectorStatusStarting {
		c.Notice, c.LastError = c.LastError, ""
	}
	c.CreatedAt = formatTS(createdAt)
	c.UpdatedAt = formatTS(updatedAt)
	return c, nil
}

func connectorConfigJSON(c protocol.Connector) ([]byte, error) {
	switch c.Kind {
	case protocol.ConnectorKindLark:
		cfg := protocol.LarkConnectorConfig{}
		if c.Lark != nil {
			cfg = *c.Lark
		}
		cfg.AppSecretSet = false
		if cfg.AllowedUsers == nil {
			cfg.AllowedUsers = []string{}
		}
		return json.Marshal(cfg)
	case protocol.ConnectorKindGitHub:
		cfg := protocol.GitHubConnectorConfig{}
		if c.GitHub != nil {
			cfg = *c.GitHub
		}
		if cfg.Repos == nil {
			cfg.Repos = []string{}
		}
		if cfg.AllowedLogins == nil {
			cfg.AllowedLogins = []string{}
		}
		return json.Marshal(cfg)
	default:
		return nil, fmt.Errorf("unknown connector kind %q", c.Kind)
	}
}

// CreateConnector inserts a connector. Status starts as "stopped"; the connectors manager sets it.
func (d *DB) CreateConnector(ctx context.Context, c protocol.Connector) (protocol.Connector, error) {
	if c.ID == "" {
		c.ID = uuid.NewString()
	}
	if c.WorkspaceID == "" {
		c.WorkspaceID = DefaultWorkspaceID
	}
	if c.Status == "" {
		c.Status = protocol.ConnectorStatusStopped
	}
	cfg, err := connectorConfigJSON(c)
	if err != nil {
		return protocol.Connector{}, err
	}
	now := time.Now().UTC()
	if _, err := d.pool.Exec(ctx, `
		INSERT INTO connectors (id, workspace_id, kind, name, bot_id, config, state, enabled, status, last_error, created_at, updated_at)
		VALUES ($1, $2, $3, $4, $5, $6, '{}'::jsonb, $7, $8, '', $9, $9)
	`, c.ID, c.WorkspaceID, string(c.Kind), c.Name, c.BotID, cfg, c.Enabled, c.Status, now); err != nil {
		return protocol.Connector{}, fmt.Errorf("create connector: %w", err)
	}
	return d.GetConnector(ctx, c.ID)
}

// GetConnector returns one connector with its bot's title. Config includes secrets: mask before returning to clients.
func (d *DB) GetConnector(ctx context.Context, id string) (protocol.Connector, error) {
	row := d.pool.QueryRow(ctx, `SELECT `+connectorColumns+`
		FROM connectors c LEFT JOIN threads t ON t.id = c.bot_id
		WHERE c.id = $1`, id)
	c, err := scanConnector(row)
	if err != nil {
		return protocol.Connector{}, mapNotFound(err)
	}
	return c, nil
}

// ListConnectors returns the workspace's connectors in creation order.
func (d *DB) ListConnectors(ctx context.Context, workspaceID string) ([]protocol.Connector, error) {
	if workspaceID == "" {
		workspaceID = DefaultWorkspaceID
	}
	rows, err := d.pool.Query(ctx, `SELECT `+connectorColumns+`
		FROM connectors c LEFT JOIN threads t ON t.id = c.bot_id
		WHERE c.workspace_id = $1
		ORDER BY c.created_at ASC, c.id ASC`, workspaceID)
	if err != nil {
		return nil, fmt.Errorf("list connectors: %w", err)
	}
	defer rows.Close()
	out := make([]protocol.Connector, 0)
	for rows.Next() {
		c, err := scanConnector(rows)
		if err != nil {
			return nil, fmt.Errorf("scan connector: %w", err)
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// ListAllConnectors returns every workspace's connectors (the manager runs them all, whatever
// workspace they belong to), in creation order.
func (d *DB) ListAllConnectors(ctx context.Context) ([]protocol.Connector, error) {
	rows, err := d.pool.Query(ctx, `SELECT `+connectorColumns+`
		FROM connectors c LEFT JOIN threads t ON t.id = c.bot_id
		ORDER BY c.created_at ASC, c.id ASC`)
	if err != nil {
		return nil, fmt.Errorf("list all connectors: %w", err)
	}
	defer rows.Close()
	out := make([]protocol.Connector, 0)
	for rows.Next() {
		c, err := scanConnector(rows)
		if err != nil {
			return nil, fmt.Errorf("scan connector: %w", err)
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// MarkConnectorFirstMessage records when a person's message first reached the connector. It
// reports true only for that first call, so the caller can tell the UI once.
func (d *DB) MarkConnectorFirstMessage(ctx context.Context, id string) (bool, error) {
	ct, err := d.pool.Exec(ctx, `UPDATE connectors SET first_message_at = NOW() WHERE id = $1 AND first_message_at IS NULL`, id)
	if err != nil {
		return false, fmt.Errorf("mark connector first message: %w", err)
	}
	return ct.RowsAffected() == 1, nil
}

// ResetConnectorFirstMessage clears the first-message mark (a fresh QR binding starts waiting again).
func (d *DB) ResetConnectorFirstMessage(ctx context.Context, id string) error {
	if _, err := d.pool.Exec(ctx, `UPDATE connectors SET first_message_at = NULL WHERE id = $1`, id); err != nil {
		return fmt.Errorf("reset connector first message: %w", err)
	}
	return nil
}

// UpdateConnector writes name, bot, config and enabled. Status, last error and state are left alone.
func (d *DB) UpdateConnector(ctx context.Context, c protocol.Connector) (protocol.Connector, error) {
	cfg, err := connectorConfigJSON(c)
	if err != nil {
		return protocol.Connector{}, err
	}
	ct, err := d.pool.Exec(ctx, `
		UPDATE connectors SET name = $2, bot_id = $3, config = $4, enabled = $5, updated_at = $6
		WHERE id = $1
	`, c.ID, c.Name, c.BotID, cfg, c.Enabled, time.Now().UTC())
	if err != nil {
		return protocol.Connector{}, fmt.Errorf("update connector: %w", err)
	}
	if ct.RowsAffected() == 0 {
		return protocol.Connector{}, ErrNotFound
	}
	return d.GetConnector(ctx, c.ID)
}

// UpdateConnectorStatus records the runner state and last error.
func (d *DB) UpdateConnectorStatus(ctx context.Context, id, status, lastError string) error {
	ct, err := d.pool.Exec(ctx, `
		UPDATE connectors SET status = $2, last_error = $3, updated_at = $4 WHERE id = $1
	`, id, status, lastError, time.Now().UTC())
	if err != nil {
		return fmt.Errorf("update connector status: %w", err)
	}
	if ct.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// UpdateConnectorState persists runner cursors (e.g. the GitHub poll `since` per repo).
func (d *DB) UpdateConnectorState(ctx context.Context, id string, state json.RawMessage) error {
	if len(state) == 0 {
		state = json.RawMessage(`{}`)
	}
	ct, err := d.pool.Exec(ctx, `UPDATE connectors SET state = $2 WHERE id = $1`, id, []byte(state))
	if err != nil {
		return fmt.Errorf("update connector state: %w", err)
	}
	if ct.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// DeleteConnector removes a connector with its conversations and dedupe records.
func (d *DB) DeleteConnector(ctx context.Context, id string) error {
	ct, err := d.pool.Exec(ctx, `DELETE FROM connectors WHERE id = $1`, id)
	if err != nil {
		return fmt.Errorf("delete connector: %w", err)
	}
	if ct.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// --- External conversations ---

const externalConversationColumns = `e.id, e.connector_id, c.kind, c.name, c.bot_id, e.external_key,
	e.thread_id, e.meta, e.created_at, e.updated_at`

func scanExternalConversation(row interface{ Scan(dest ...any) error }) (protocol.ExternalConversation, error) {
	var e protocol.ExternalConversation
	var kind string
	var threadID *string
	var rawMeta []byte
	var createdAt, updatedAt time.Time
	if err := row.Scan(
		&e.ID, &e.ConnectorID, &kind, &e.ConnectorName, &e.BotID, &e.ExternalKey,
		&threadID, &rawMeta, &createdAt, &updatedAt,
	); err != nil {
		return protocol.ExternalConversation{}, err
	}
	e.ConnectorKind = protocol.ConnectorKind(kind)
	e.ThreadID = derefString(threadID)
	_ = json.Unmarshal(rawMeta, &e.Meta)
	e.CreatedAt = formatTS(createdAt)
	e.UpdatedAt = formatTS(updatedAt)
	return e, nil
}

// UpsertExternalConversation creates or refreshes the conversation keyed by (connector, external key).
// Meta is replaced; the id and created_at of an existing row are kept.
func (d *DB) UpsertExternalConversation(ctx context.Context, e protocol.ExternalConversation) (protocol.ExternalConversation, error) {
	if strings.TrimSpace(e.ConnectorID) == "" || strings.TrimSpace(e.ExternalKey) == "" {
		return protocol.ExternalConversation{}, fmt.Errorf("connector id and external key are required")
	}
	if e.ID == "" {
		e.ID = uuid.NewString()
	}
	meta, err := json.Marshal(e.Meta)
	if err != nil {
		return protocol.ExternalConversation{}, fmt.Errorf("marshal conversation meta: %w", err)
	}
	now := time.Now().UTC()
	var id string
	if err := d.pool.QueryRow(ctx, `
		INSERT INTO external_conversations (id, connector_id, external_key, thread_id, meta, created_at, updated_at)
		VALUES ($1, $2, $3, $4, $5, $6, $6)
		ON CONFLICT (connector_id, external_key) DO UPDATE
		SET thread_id = COALESCE(EXCLUDED.thread_id, external_conversations.thread_id),
			meta = EXCLUDED.meta, updated_at = EXCLUDED.updated_at
		RETURNING id
	`, e.ID, e.ConnectorID, e.ExternalKey, nullableString(e.ThreadID), meta, now).Scan(&id); err != nil {
		return protocol.ExternalConversation{}, fmt.Errorf("upsert external conversation: %w", err)
	}
	return d.GetExternalConversation(ctx, id)
}

// ClearConversationTyping removes typingMessageId/typingReactionId from a conversation's meta when
// they still match, leaving every other field (and a newer typing reaction) alone.
func (d *DB) ClearConversationTyping(ctx context.Context, conversationID, typingMessageID, typingReactionID string) error {
	_, err := d.pool.Exec(ctx, `
		UPDATE external_conversations
		SET meta = meta - 'typingMessageId' - 'typingReactionId'
		WHERE id = $1 AND meta->>'typingMessageId' = $2 AND meta->>'typingReactionId' = $3`,
		conversationID, typingMessageID, typingReactionID)
	if err != nil {
		return fmt.Errorf("clear conversation typing: %w", err)
	}
	return nil
}

// GetExternalConversation returns one conversation with its connector's kind, name and bot.
func (d *DB) GetExternalConversation(ctx context.Context, id string) (protocol.ExternalConversation, error) {
	row := d.pool.QueryRow(ctx, `SELECT `+externalConversationColumns+`
		FROM external_conversations e JOIN connectors c ON c.id = e.connector_id
		WHERE e.id = $1`, id)
	e, err := scanExternalConversation(row)
	if err != nil {
		return protocol.ExternalConversation{}, mapNotFound(err)
	}
	return e, nil
}

// GetExternalConversationByKey returns the conversation of a connector with an external key.
func (d *DB) GetExternalConversationByKey(ctx context.Context, connectorID, externalKey string) (protocol.ExternalConversation, error) {
	row := d.pool.QueryRow(ctx, `SELECT `+externalConversationColumns+`
		FROM external_conversations e JOIN connectors c ON c.id = e.connector_id
		WHERE e.connector_id = $1 AND e.external_key = $2`, connectorID, externalKey)
	e, err := scanExternalConversation(row)
	if err != nil {
		return protocol.ExternalConversation{}, mapNotFound(err)
	}
	return e, nil
}

// ExternalConversationFilter narrows ListExternalConversations.
type ExternalConversationFilter struct {
	WorkspaceID string
	ConnectorID string
	BotID       string
	Limit       int
}

// ListExternalConversations returns conversations, most recently active first.
func (d *DB) ListExternalConversations(ctx context.Context, f ExternalConversationFilter) ([]protocol.ExternalConversation, error) {
	if f.WorkspaceID == "" {
		f.WorkspaceID = DefaultWorkspaceID
	}
	if f.Limit <= 0 || f.Limit > 500 {
		f.Limit = 100
	}
	rows, err := d.pool.Query(ctx, `SELECT `+externalConversationColumns+`
		FROM external_conversations e JOIN connectors c ON c.id = e.connector_id
		WHERE c.workspace_id = $1 AND ($2 = '' OR e.connector_id = $2) AND ($3 = '' OR c.bot_id = $3)
		ORDER BY e.updated_at DESC, e.id ASC
		LIMIT $4`, f.WorkspaceID, f.ConnectorID, f.BotID, f.Limit)
	if err != nil {
		return nil, fmt.Errorf("list external conversations: %w", err)
	}
	defer rows.Close()
	out := make([]protocol.ExternalConversation, 0)
	for rows.Next() {
		e, err := scanExternalConversation(rows)
		if err != nil {
			return nil, fmt.Errorf("scan external conversation: %w", err)
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

// MarkConnectorMessage records an external message id for a connector. It reports false when the
// id was already recorded (a redelivery), so callers deliver each message at most once.
func (d *DB) MarkConnectorMessage(ctx context.Context, connectorID, externalID string) (bool, error) {
	ct, err := d.pool.Exec(ctx, `
		INSERT INTO connector_messages (connector_id, external_id) VALUES ($1, $2)
		ON CONFLICT (connector_id, external_id) DO NOTHING
	`, connectorID, externalID)
	if err != nil {
		return false, fmt.Errorf("mark connector message: %w", err)
	}
	return ct.RowsAffected() == 1, nil
}

// UnmarkConnectorMessage forgets an external message id so a failed delivery can be retried.
func (d *DB) UnmarkConnectorMessage(ctx context.Context, connectorID, externalID string) error {
	_, err := d.pool.Exec(ctx, `DELETE FROM connector_messages WHERE connector_id = $1 AND external_id = $2`, connectorID, externalID)
	if err != nil {
		return fmt.Errorf("unmark connector message: %w", err)
	}
	return nil
}

// PruneConnectorMessages drops dedupe records older than maxAge.
func (d *DB) PruneConnectorMessages(ctx context.Context, maxAge time.Duration) error {
	_, err := d.pool.Exec(ctx, `DELETE FROM connector_messages WHERE created_at < $1`, time.Now().UTC().Add(-maxAge))
	if err != nil {
		return fmt.Errorf("prune connector messages: %w", err)
	}
	return nil
}
