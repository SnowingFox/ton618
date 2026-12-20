package db

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// --- Connectors ---

const connectorColumns = `c.id, c.workspace_id, c.kind, c.scope, c.name, COALESCE(c.bot_id, ''), COALESCE(t.title, ''),
	c.config, c.state, c.enabled, c.status, c.last_error, c.first_message_at, c.created_at, c.updated_at`

// Lark AppSecret is sealed at rest (TON-21): stored as appSecretEnc (AAD "connector:<id>"), never
// plaintext. Legacy plaintext reads are accepted and SealConnectorSecrets upgrades them at startup.
type larkStoredConfig struct {
	protocol.LarkConnectorConfig
	AppSecretEnc string `json:"appSecretEnc,omitempty"`
}

func connectorSecretAAD(id string) []byte { return []byte("connector:" + id) }

// openLarkSecret returns the AppSecret of a stored Lark config: the sealed value when there is
// one, else the plaintext field. A sealed value this server can't open reads as no secret.
func (d *DB) openLarkSecret(id string, stored larkStoredConfig) string {
	if stored.AppSecretEnc == "" {
		return stored.AppSecret
	}
	raw, err := base64.StdEncoding.DecodeString(stored.AppSecretEnc)
	if err != nil {
		logSecretOpenFailure("connector", id, ErrSecretsUnavailable)
		return ""
	}
	s := d.secretSealer()
	if s == nil {
		logSecretOpenFailure("connector", id, ErrSecretsUnavailable)
		return ""
	}
	plain, err := s.Open(raw, connectorSecretAAD(id))
	if err != nil {
		logSecretOpenFailure("connector", id, ErrSecretsUnavailable)
		return ""
	}
	return string(plain)
}

func (d *DB) scanConnector(row interface{ Scan(dest ...any) error }) (protocol.Connector, error) {
	var c protocol.Connector
	var kind, scope string
	var rawConfig, rawState []byte
	var createdAt, updatedAt time.Time
	var firstMessageAt *time.Time
	if err := row.Scan(
		&c.ID, &c.WorkspaceID, &kind, &scope, &c.Name, &c.BotID, &c.BotName,
		&rawConfig, &rawState, &c.Enabled, &c.Status, &c.LastError, &firstMessageAt, &createdAt, &updatedAt,
	); err != nil {
		return protocol.Connector{}, err
	}
	if firstMessageAt != nil {
		c.FirstMessageAt = formatTS(*firstMessageAt)
	}
	c.Kind = protocol.ConnectorKind(kind)
	c.Scope = protocol.ConnectorScope(scope)
	switch c.Kind {
	case protocol.ConnectorKindLark:
		stored := larkStoredConfig{}
		_ = json.Unmarshal(rawConfig, &stored)
		cfg := stored.LarkConnectorConfig
		cfg.AppSecret = d.openLarkSecret(c.ID, stored)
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

func (d *DB) connectorConfigJSON(c protocol.Connector) ([]byte, error) {
	switch c.Kind {
	case protocol.ConnectorKindLark:
		cfg := larkStoredConfig{}
		if c.Lark != nil {
			cfg.LarkConnectorConfig = *c.Lark
		}
		cfg.AppSecretSet = false
		if cfg.AllowedUsers == nil {
			cfg.AllowedUsers = []string{}
		}
		if s := d.secretSealer(); s != nil && cfg.AppSecret != "" {
			sealed, err := s.Seal([]byte(cfg.AppSecret), connectorSecretAAD(c.ID))
			if err != nil {
				return nil, fmt.Errorf("seal connector secret: %w", err)
			}
			cfg.AppSecretEnc = base64.StdEncoding.EncodeToString(sealed)
			cfg.AppSecret = ""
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
	if c.Scope == "" {
		c.Scope = protocol.ConnectorScopeBot
	}
	if c.Status == "" {
		c.Status = protocol.ConnectorStatusStopped
	}
	cfg, err := d.connectorConfigJSON(c)
	if err != nil {
		return protocol.Connector{}, err
	}
	now := time.Now().UTC()
	if _, err := d.pool.Exec(ctx, `
		INSERT INTO connectors (id, workspace_id, kind, scope, name, bot_id, config, state, enabled, status, last_error, created_at, updated_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, '{}'::jsonb, $8, $9, '', $10, $10)
	`, c.ID, c.WorkspaceID, string(c.Kind), string(c.Scope), c.Name, nullableString(c.BotID), cfg, c.Enabled, c.Status, now); err != nil {
		return protocol.Connector{}, mapConnectorCreateError(err)
	}
	return d.GetConnector(ctx, c.ID)
}

// GetConnector returns one connector with its bot's title. Config includes secrets: mask before returning to clients.
func (d *DB) GetConnector(ctx context.Context, id string) (protocol.Connector, error) {
	row := d.pool.QueryRow(ctx, `SELECT `+connectorColumns+`
		FROM connectors c LEFT JOIN threads t ON t.id = c.bot_id
		WHERE c.id = $1`, id)
	c, err := d.scanConnector(row)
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
		c, err := d.scanConnector(rows)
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
		c, err := d.scanConnector(rows)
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
	cfg, err := d.connectorConfigJSON(c)
	if err != nil {
		return protocol.Connector{}, err
	}
	ct, err := d.pool.Exec(ctx, `
		UPDATE connectors SET name = $2, bot_id = $3, config = $4, enabled = $5, updated_at = $6
		WHERE id = $1
	`, c.ID, c.Name, nullableString(c.BotID), cfg, c.Enabled, time.Now().UTC())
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

const externalConversationColumns = `e.id, e.connector_id, c.kind, c.name, COALESCE(c.bot_id, ''), e.external_key,
	e.thread_id, e.meta, e.created_at, e.updated_at,
	e.display_name, e.avatar_url, e.muted, e.paused, e.read_at, e.legacy_thread_id`

func scanExternalConversation(row interface{ Scan(dest ...any) error }) (protocol.ExternalConversation, error) {
	var e protocol.ExternalConversation
	var kind string
	var threadID, legacyThreadID *string
	var rawMeta []byte
	var createdAt, updatedAt time.Time
	var readAt *time.Time
	if err := row.Scan(
		&e.ID, &e.ConnectorID, &kind, &e.ConnectorName, &e.BotID, &e.ExternalKey,
		&threadID, &rawMeta, &createdAt, &updatedAt,
		&e.DisplayName, &e.AvatarURL, &e.Muted, &e.Paused, &readAt, &legacyThreadID,
	); err != nil {
		return protocol.ExternalConversation{}, err
	}
	e.ConnectorKind = protocol.ConnectorKind(kind)
	e.ThreadID = derefString(threadID)
	e.LegacyThreadID = derefString(legacyThreadID)
	if readAt != nil {
		e.ReadAt = formatTS(*readAt)
	}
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
		INSERT INTO external_conversations (id, connector_id, external_key, thread_id, meta, created_at, updated_at, display_name, avatar_url)
		VALUES ($1, $2, $3, $4, $5, $6, $6, $7, $8)
		ON CONFLICT (connector_id, external_key) DO UPDATE
		SET thread_id = COALESCE(EXCLUDED.thread_id, external_conversations.thread_id),
			meta = EXCLUDED.meta, updated_at = EXCLUDED.updated_at,
			display_name = CASE WHEN EXCLUDED.display_name <> '' THEN EXCLUDED.display_name ELSE external_conversations.display_name END,
			avatar_url = CASE WHEN EXCLUDED.avatar_url <> '' THEN EXCLUDED.avatar_url ELSE external_conversations.avatar_url END
		RETURNING id
	`, e.ID, e.ConnectorID, e.ExternalKey, nullableString(e.ThreadID), meta, now, strings.TrimSpace(e.DisplayName), strings.TrimSpace(e.AvatarURL)).Scan(&id); err != nil {
		return protocol.ExternalConversation{}, fmt.Errorf("upsert external conversation: %w", err)
	}
	return d.GetExternalConversation(ctx, id)
}

// UpdateConversationProfile caches a resolved display name and/or avatar URL without bumping updated_at.
func (d *DB) UpdateConversationProfile(ctx context.Context, previous protocol.ExternalConversation, displayName, avatarURL string) error {
	name := strings.TrimSpace(displayName)
	avatar := strings.TrimSpace(avatarURL)
	if name == "" && avatar == "" {
		return nil
	}
	_, err := d.pool.Exec(ctx, `
		UPDATE external_conversations
		SET display_name = CASE WHEN $2 <> '' THEN $2 ELSE display_name END,
			avatar_url = CASE WHEN $3 <> '' THEN $3 ELSE avatar_url END
		WHERE id = $1 AND display_name = $4 AND avatar_url = $5`, previous.ID, name, avatar, previous.DisplayName, previous.AvatarURL)
	if err != nil {
		return fmt.Errorf("update conversation profile: %w", err)
	}
	return nil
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
		WHERE c.workspace_id = $1 AND ($2 = '' OR e.connector_id = $2) AND ($3 = '' OR COALESCE(c.bot_id, e.thread_id, '') = $3)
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

// SetConversationThread links a conversation to its integration thread, only while it has none
// (or still has expectedThreadID), so two racing first messages agree on one thread. It returns
// the thread the conversation ends up linked to.
func (d *DB) SetConversationThread(ctx context.Context, conversationID, threadID, expectedThreadID string) (string, error) {
	var out *string
	err := d.pool.QueryRow(ctx, `
		UPDATE external_conversations
		SET thread_id = CASE WHEN thread_id IS NULL OR thread_id = $3 THEN $2 ELSE thread_id END
		WHERE id = $1
		RETURNING thread_id`, conversationID, threadID, expectedThreadID).Scan(&out)
	if err != nil {
		return "", mapNotFound(err)
	}
	return derefString(out), nil
}

// UpdateConversationFlags sets mute / pause and marks the conversation read (nil leaves a flag).
func (d *DB) UpdateConversationFlags(ctx context.Context, id string, muted, paused *bool, markRead bool) (protocol.ExternalConversation, error) {
	ct, err := d.pool.Exec(ctx, `
		UPDATE external_conversations
		SET muted = COALESCE($2, muted), paused = COALESCE($3, paused),
			read_at = CASE WHEN $4 THEN NOW() ELSE read_at END
		WHERE id = $1`, id, muted, paused, markRead)
	if err != nil {
		return protocol.ExternalConversation{}, fmt.Errorf("update conversation: %w", err)
	}
	if ct.RowsAffected() == 0 {
		return protocol.ExternalConversation{}, ErrNotFound
	}
	return d.GetExternalConversation(ctx, id)
}

// GetConversationByThread returns the conversation an integration thread answers.
func (d *DB) GetConversationByThread(ctx context.Context, threadID string) (protocol.ExternalConversation, error) {
	row := d.pool.QueryRow(ctx, `SELECT `+externalConversationColumns+`
		FROM external_conversations e JOIN connectors c ON c.id = e.connector_id
		WHERE e.thread_id = $1
		ORDER BY e.updated_at DESC LIMIT 1`, threadID)
	e, err := scanExternalConversation(row)
	if err != nil {
		return protocol.ExternalConversation{}, mapNotFound(err)
	}
	return e, nil
}

// ListConversationsNeedingThread returns Lark conversations of a connector that have no
// integration thread yet (conversations that predate integration threads, migration 031).
func (d *DB) ListConversationsNeedingThread(ctx context.Context, connectorID string) ([]protocol.ExternalConversation, error) {
	rows, err := d.pool.Query(ctx, `SELECT `+externalConversationColumns+`
		FROM external_conversations e JOIN connectors c ON c.id = e.connector_id
		WHERE e.connector_id = $1 AND e.thread_id IS NULL
		ORDER BY e.created_at ASC`, connectorID)
	if err != nil {
		return nil, fmt.Errorf("list conversations needing a thread: %w", err)
	}
	defer rows.Close()
	out := make([]protocol.ExternalConversation, 0)
	for rows.Next() {
		e, err := scanExternalConversation(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

// AddConversationMessage appends one line to a conversation's log and bumps its activity time.
func (d *DB) AddConversationMessage(ctx context.Context, m protocol.ConversationMessage) (protocol.ConversationMessage, error) {
	if m.ID == "" {
		m.ID = uuid.NewString()
	}
	if m.Direction != "out" {
		m.Direction = "in"
	}
	if m.SenderKind == "" {
		m.SenderKind = "external"
	}
	now := time.Now().UTC()
	if _, err := d.pool.Exec(ctx, `
		INSERT INTO external_conversation_messages (id, conversation_id, direction, sender_kind, sender_id, sender_name, text, external_id, created_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)
		ON CONFLICT (id) DO NOTHING`,
		m.ID, m.ConversationID, m.Direction, m.SenderKind, m.SenderID, m.SenderName, m.Text, m.ExternalID, now); err != nil {
		return protocol.ConversationMessage{}, fmt.Errorf("add conversation message: %w", err)
	}
	_, _ = d.pool.Exec(ctx, `UPDATE external_conversations SET updated_at = $2 WHERE id = $1`, m.ConversationID, now)
	m.CreatedAt = formatTS(now)
	return m, nil
}

// ListConversationMessages returns the newest limit lines of a conversation, oldest first.
func (d *DB) ListConversationMessages(ctx context.Context, conversationID string, limit int) ([]protocol.ConversationMessage, error) {
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	rows, err := d.pool.Query(ctx, `
		SELECT id, conversation_id, direction, sender_kind, sender_id, sender_name, text, external_id, created_at
		FROM (
			SELECT * FROM external_conversation_messages WHERE conversation_id = $1
			ORDER BY created_at DESC, id DESC LIMIT $2
		) m ORDER BY created_at ASC, id ASC`, conversationID, limit)
	if err != nil {
		return nil, fmt.Errorf("list conversation messages: %w", err)
	}
	defer rows.Close()
	out := make([]protocol.ConversationMessage, 0)
	for rows.Next() {
		var m protocol.ConversationMessage
		var at time.Time
		if err := rows.Scan(&m.ID, &m.ConversationID, &m.Direction, &m.SenderKind, &m.SenderID, &m.SenderName, &m.Text, &m.ExternalID, &at); err != nil {
			return nil, err
		}
		m.CreatedAt = formatTS(at)
		out = append(out, m)
	}
	return out, rows.Err()
}

// LastConversationMessages returns the newest log line of each conversation.
func (d *DB) LastConversationMessages(ctx context.Context, conversationIDs []string) (map[string]protocol.ConversationMessage, error) {
	out := make(map[string]protocol.ConversationMessage, len(conversationIDs))
	if len(conversationIDs) == 0 {
		return out, nil
	}
	rows, err := d.pool.Query(ctx, `
		SELECT DISTINCT ON (conversation_id) id, conversation_id, direction, sender_kind, sender_id, sender_name, text, external_id, created_at
		FROM external_conversation_messages
		WHERE conversation_id = ANY($1)
		ORDER BY conversation_id, created_at DESC, id DESC`, conversationIDs)
	if err != nil {
		return nil, fmt.Errorf("last conversation messages: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var m protocol.ConversationMessage
		var at time.Time
		if err := rows.Scan(&m.ID, &m.ConversationID, &m.Direction, &m.SenderKind, &m.SenderID, &m.SenderName, &m.Text, &m.ExternalID, &at); err != nil {
			return nil, err
		}
		m.CreatedAt = formatTS(at)
		out[m.ConversationID] = m
	}
	return out, rows.Err()
}

// SetIssueOriginConversation records the conversation an issue was opened from (/issue).
func (d *DB) SetIssueOriginConversation(ctx context.Context, issueID, conversationID string) error {
	_, err := d.pool.Exec(ctx, `UPDATE issues SET origin_conversation_id = $2 WHERE id = $1`, issueID, nullableString(conversationID))
	if err != nil {
		return fmt.Errorf("set issue origin conversation: %w", err)
	}
	return nil
}

// ConversationIssueIDs lists, per conversation, the issues opened from it (newest first) with
// their code, status, and creation time.
func (d *DB) ConversationIssueIDs(ctx context.Context, conversationIDs []string) (map[string][]IssueRef, error) {
	out := make(map[string][]IssueRef, len(conversationIDs))
	if len(conversationIDs) == 0 {
		return out, nil
	}
	rows, err := d.pool.Query(ctx, `
		SELECT origin_conversation_id, id, code, status, created_at FROM issues
		WHERE origin_conversation_id = ANY($1)
		ORDER BY created_at DESC`, conversationIDs)
	if err != nil {
		return nil, fmt.Errorf("conversation issues: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var conv, id, code, status string
		var at time.Time
		if err := rows.Scan(&conv, &id, &code, &status, &at); err != nil {
			return nil, err
		}
		out[conv] = append(out[conv], IssueRef{ID: id, Code: code, Status: status, CreatedAt: at})
	}
	return out, rows.Err()
}

// IssueRef is an issue summary for conversation counts and PR matching.
type IssueRef struct {
	ID        string
	Code      string
	Status    string
	CreatedAt time.Time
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

// CompletedConversationTurns distinguishes successful crew runs from empty or cancelled idle threads.
func (d *DB) CompletedConversationTurns(ctx context.Context, ids []string) (map[string]bool, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	rows, err := d.pool.Query(ctx, `SELECT id FROM turns WHERE id = ANY($1) AND status = 'completed'`, ids)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	completed := make(map[string]bool)
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		completed[id] = true
	}
	return completed, rows.Err()
}

// ConversationHasMessage reports whether externalID (e.g. "lark:om_…") was logged for the
// conversation, so a file download can only name messages that belong to it (TON-133 L8).
func (d *DB) ConversationHasMessage(ctx context.Context, conversationID, externalID string) (bool, error) {
	var ok bool
	err := d.pool.QueryRow(ctx, `
		SELECT EXISTS (
			SELECT 1 FROM external_conversation_messages
			WHERE conversation_id = $1 AND external_id = $2 AND $2 <> ''
		)`, conversationID, externalID).Scan(&ok)
	if err != nil {
		return false, fmt.Errorf("check conversation message: %w", err)
	}
	return ok, nil
}

// SealConnectorSecrets seals the plaintext AppSecret of Lark connectors written before sealing
// was on (or by an older binary after a rollback), TON-21. Each row is rewritten only while it
// still holds that plaintext, so a concurrent edit is never overwritten; running it again is a
// no-op. Without a sealer it does nothing.
func (d *DB) SealConnectorSecrets(ctx context.Context) (int, error) {
	s := d.secretSealer()
	if s == nil {
		return 0, nil
	}
	rows, err := d.pool.Query(ctx, `
		SELECT id, config->>'appSecret' FROM connectors
		WHERE kind = 'lark' AND COALESCE(config->>'appSecret', '') <> ''`)
	if err != nil {
		return 0, fmt.Errorf("list plaintext connector secrets: %w", err)
	}
	type row struct{ id, secret string }
	var pending []row
	for rows.Next() {
		var r row
		if err := rows.Scan(&r.id, &r.secret); err != nil {
			rows.Close()
			return 0, fmt.Errorf("scan connector secret: %w", err)
		}
		pending = append(pending, r)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return 0, err
	}
	n := 0
	for _, r := range pending {
		sealed, err := s.Seal([]byte(r.secret), connectorSecretAAD(r.id))
		if err != nil {
			return n, fmt.Errorf("seal connector %s: %w", r.id, err)
		}
		ct, err := d.pool.Exec(ctx, `
			UPDATE connectors
			SET config = (config - 'appSecret') || jsonb_build_object('appSecretEnc', $2::text)
			WHERE id = $1 AND config->>'appSecret' = $3`,
			r.id, base64.StdEncoding.EncodeToString(sealed), r.secret)
		if err != nil {
			return n, fmt.Errorf("seal connector %s: %w", r.id, err)
		}
		n += int(ct.RowsAffected())
	}
	return n, nil
}

// UnsealConnectorSecrets writes sealed Lark AppSecrets back as plaintext, the escape hatch
// before rolling back to a binary that predates sealing (ton618-server unseal-secrets).
func (d *DB) UnsealConnectorSecrets(ctx context.Context) (int, error) {
	rows, err := d.pool.Query(ctx, `
		SELECT id, config->>'appSecretEnc' FROM connectors
		WHERE kind = 'lark' AND COALESCE(config->>'appSecretEnc', '') <> ''`)
	if err != nil {
		return 0, fmt.Errorf("list sealed connector secrets: %w", err)
	}
	type row struct{ id, enc string }
	var pending []row
	for rows.Next() {
		var r row
		if err := rows.Scan(&r.id, &r.enc); err != nil {
			rows.Close()
			return 0, err
		}
		pending = append(pending, r)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return 0, err
	}
	n := 0
	for _, r := range pending {
		plain := d.openLarkSecret(r.id, larkStoredConfig{AppSecretEnc: r.enc})
		if plain == "" {
			return n, fmt.Errorf("open connector %s: %w", r.id, ErrSecretsUnavailable)
		}
		if _, err := d.pool.Exec(ctx, `
			UPDATE connectors
			SET config = (config - 'appSecretEnc') || jsonb_build_object('appSecret', $2::text)
			WHERE id = $1 AND config->>'appSecretEnc' = $3`, r.id, plain, r.enc); err != nil {
			return n, fmt.Errorf("unseal connector %s: %w", r.id, err)
		}
		n++
	}
	return n, nil
}

// DropLegacyLarkAllowedUsers clears the legacy "allowed without linking" list of every Lark
// connector (TON-133 L6). Those people talked to the bot as the captain's owner with no account
// link and no access policy; from now on they get a one-time link like everyone else on their
// next message. It returns the connectors changed and how many entries were dropped.
func (d *DB) DropLegacyLarkAllowedUsers(ctx context.Context) (connectors, entries int, err error) {
	err = d.pool.QueryRow(ctx, `
		WITH changed AS (
			UPDATE connectors c
			SET config = jsonb_set(c.config, '{allowedUsers}', '[]'::jsonb)
			FROM (
				SELECT id, jsonb_array_length(config->'allowedUsers') AS n FROM connectors
				WHERE kind = 'lark' AND jsonb_typeof(config->'allowedUsers') = 'array'
					AND jsonb_array_length(config->'allowedUsers') > 0
				FOR UPDATE
			) old
			WHERE c.id = old.id
			RETURNING old.n
		)
		SELECT COUNT(*), COALESCE(SUM(n), 0) FROM changed`).Scan(&connectors, &entries)
	if err != nil {
		return 0, 0, fmt.Errorf("drop legacy lark allowed users: %w", err)
	}
	return connectors, entries, nil
}
