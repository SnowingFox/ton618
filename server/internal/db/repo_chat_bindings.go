package db

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// ErrChatGroupAlreadyBound is returned when a (connector_id, external_chat_id) group is already
// bound to a different Workstream.
var ErrChatGroupAlreadyBound = errors.New("this chat group is already bound to another workstream")

// ErrWorkstreamsLarkBotExists is returned when a workspace already has its single Workstreams Lark bot.
var ErrWorkstreamsLarkBotExists = errors.New("this workspace already has a Lark bot for Workstreams")

func mapConnectorCreateError(err error) error {
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == "23505" && pgErr.ConstraintName == "idx_connectors_workspace_workstreams_lark" {
		return ErrWorkstreamsLarkBotExists
	}
	return fmt.Errorf("create connector: %w", err)
}

// UserOwnsWorkstream reports whether userID is the creator of at least one non-archived workstream in workspaceID.
func (d *DB) UserOwnsWorkstream(ctx context.Context, workspaceID, userID string) (bool, error) {
	var ok bool
	err := d.pool.QueryRow(ctx, `
		SELECT EXISTS (
			SELECT 1 FROM threads
			WHERE workspace_id = $1 AND is_captain = TRUE AND captain_kind = 'workstream'
				AND created_by_user_id = $2 AND NOT archived
		)`, workspaceID, strings.TrimSpace(userID)).Scan(&ok)
	if err != nil {
		return false, fmt.Errorf("check user owns workstream: %w", err)
	}
	return ok, nil
}

// GetWorkstreamsLarkConnector returns the workspace's single Lark bot for Workstreams (ErrNotFound when none).
func (d *DB) GetWorkstreamsLarkConnector(ctx context.Context, workspaceID string) (protocol.Connector, error) {
	if workspaceID == "" {
		workspaceID = DefaultWorkspaceID
	}
	row := d.pool.QueryRow(ctx, `SELECT `+connectorColumns+`
		FROM connectors c LEFT JOIN threads t ON t.id = c.bot_id
		WHERE c.workspace_id = $1 AND c.kind = 'lark' AND c.scope = 'workstreams'
		LIMIT 1`, workspaceID)
	c, err := d.scanConnector(row)
	if err != nil {
		return protocol.Connector{}, mapNotFound(err)
	}
	return c, nil
}

const chatBindingColumns = `id, workspace_id, thread_id, connector_id, provider, external_chat_id, external_chat_name, created_at, updated_at`

func scanChatBinding(row interface{ Scan(dest ...any) error }) (protocol.ChatBinding, error) {
	var b protocol.ChatBinding
	var provider string
	var createdAt, updatedAt time.Time
	if err := row.Scan(
		&b.ID, &b.WorkspaceID, &b.ThreadID, &b.ConnectorID, &provider,
		&b.ExternalChatID, &b.ExternalChatName, &createdAt, &updatedAt,
	); err != nil {
		return protocol.ChatBinding{}, err
	}
	b.Provider = protocol.ConnectorKind(provider)
	b.CreatedAt = formatTS(createdAt)
	b.UpdatedAt = formatTS(updatedAt)
	return b, nil
}

// GetChatBindingByThread returns the single chat group bound to threadID (ErrNotFound when none).
func (d *DB) GetChatBindingByThread(ctx context.Context, threadID string) (protocol.ChatBinding, error) {
	row := d.pool.QueryRow(ctx, `SELECT `+chatBindingColumns+` FROM chat_bindings WHERE thread_id = $1`, strings.TrimSpace(threadID))
	b, err := scanChatBinding(row)
	if err != nil {
		return protocol.ChatBinding{}, mapNotFound(err)
	}
	return b, nil
}

// GetChatBindingByConnector returns the chat group binding of connectorID (ErrNotFound when none).
func (d *DB) GetChatBindingByConnector(ctx context.Context, connectorID string) (protocol.ChatBinding, error) {
	row := d.pool.QueryRow(ctx, `SELECT `+chatBindingColumns+` FROM chat_bindings WHERE connector_id = $1 ORDER BY updated_at DESC LIMIT 1`, strings.TrimSpace(connectorID))
	b, err := scanChatBinding(row)
	if err != nil {
		return protocol.ChatBinding{}, mapNotFound(err)
	}
	return b, nil
}

// GetChatBindingByConnectorAndChat returns the Workstream binding for (connectorID, externalChatID) (ErrNotFound when none).
func (d *DB) GetChatBindingByConnectorAndChat(ctx context.Context, connectorID, externalChatID string) (protocol.ChatBinding, error) {
	row := d.pool.QueryRow(ctx, `SELECT `+chatBindingColumns+` FROM chat_bindings WHERE connector_id = $1 AND external_chat_id = $2`,
		strings.TrimSpace(connectorID), strings.TrimSpace(externalChatID))
	b, err := scanChatBinding(row)
	if err != nil {
		return protocol.ChatBinding{}, mapNotFound(err)
	}
	return b, nil
}

// ListChatBindingsByConnector lists every chat group binding referencing connectorID.
func (d *DB) ListChatBindingsByConnector(ctx context.Context, connectorID string) ([]protocol.ChatBinding, error) {
	rows, err := d.pool.Query(ctx, `SELECT `+chatBindingColumns+` FROM chat_bindings WHERE connector_id = $1 ORDER BY created_at ASC, id ASC`, strings.TrimSpace(connectorID))
	if err != nil {
		return nil, fmt.Errorf("list chat bindings by connector: %w", err)
	}
	defer rows.Close()
	out := make([]protocol.ChatBinding, 0)
	for rows.Next() {
		b, err := scanChatBinding(rows)
		if err != nil {
			return nil, fmt.Errorf("scan chat binding: %w", err)
		}
		out = append(out, b)
	}
	return out, rows.Err()
}

// ListChatBindings lists chat group bindings in workspaceID.
func (d *DB) ListChatBindings(ctx context.Context, workspaceID string) ([]protocol.ChatBinding, error) {
	if workspaceID == "" {
		workspaceID = DefaultWorkspaceID
	}
	rows, err := d.pool.Query(ctx, `SELECT `+chatBindingColumns+` FROM chat_bindings WHERE workspace_id = $1 ORDER BY created_at ASC, id ASC`, workspaceID)
	if err != nil {
		return nil, fmt.Errorf("list chat bindings: %w", err)
	}
	defer rows.Close()
	out := make([]protocol.ChatBinding, 0)
	for rows.Next() {
		b, err := scanChatBinding(rows)
		if err != nil {
			return nil, fmt.Errorf("scan chat binding: %w", err)
		}
		out = append(out, b)
	}
	return out, rows.Err()
}

// UpsertChatBinding binds thread_id to exactly one (connector_id, external_chat_id) group,
// replacing any previous binding on that thread. Returns ErrChatGroupAlreadyBound when another
// workstream already holds (connector_id, external_chat_id).
func (d *DB) UpsertChatBinding(ctx context.Context, b protocol.ChatBinding) (protocol.ChatBinding, error) {
	if strings.TrimSpace(b.ThreadID) == "" || strings.TrimSpace(b.ConnectorID) == "" || strings.TrimSpace(b.ExternalChatID) == "" {
		return protocol.ChatBinding{}, errors.New("thread_id, connector_id and external_chat_id are required")
	}
	if b.ID == "" {
		b.ID = uuid.NewString()
	}
	if b.WorkspaceID == "" {
		b.WorkspaceID = DefaultWorkspaceID
	}
	if b.Provider == "" {
		b.Provider = protocol.ConnectorKindLark
	}
	now := time.Now().UTC()
	row := d.pool.QueryRow(ctx, `
		INSERT INTO chat_bindings (id, workspace_id, thread_id, connector_id, provider, external_chat_id, external_chat_name, created_at, updated_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $8)
		ON CONFLICT (thread_id) DO UPDATE
		SET connector_id = EXCLUDED.connector_id,
			provider = EXCLUDED.provider,
			external_chat_id = EXCLUDED.external_chat_id,
			external_chat_name = EXCLUDED.external_chat_name,
			updated_at = EXCLUDED.updated_at
		RETURNING `+chatBindingColumns,
		b.ID, b.WorkspaceID, strings.TrimSpace(b.ThreadID), strings.TrimSpace(b.ConnectorID),
		string(b.Provider), strings.TrimSpace(b.ExternalChatID), strings.TrimSpace(b.ExternalChatName), now,
	)
	out, err := scanChatBinding(row)
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" {
			return protocol.ChatBinding{}, ErrChatGroupAlreadyBound
		}
		return protocol.ChatBinding{}, fmt.Errorf("upsert chat binding: %w", err)
	}
	return out, nil
}

// DeleteChatBindingByThread removes any chat group binding on threadID (idempotent).
func (d *DB) DeleteChatBindingByThread(ctx context.Context, threadID string) error {
	if _, err := d.pool.Exec(ctx, `DELETE FROM chat_bindings WHERE thread_id = $1`, strings.TrimSpace(threadID)); err != nil {
		return fmt.Errorf("delete chat binding: %w", err)
	}
	return nil
}

// DeleteChatBindingByConnector removes any chat group binding referencing connectorID (idempotent).
func (d *DB) DeleteChatBindingByConnector(ctx context.Context, connectorID string) error {
	if _, err := d.pool.Exec(ctx, `DELETE FROM chat_bindings WHERE connector_id = $1`, strings.TrimSpace(connectorID)); err != nil {
		return fmt.Errorf("delete chat binding by connector: %w", err)
	}
	return nil
}

// UpdateConnectorWithChatBinding atomically updates connector c and synchronizes its chat_bindings
// row inside a single database transaction so connectors.config and chat_bindings never diverge on
// conflict or transient failure.
//   - If deleteExistingConnectorBinding is true, any previous chat_bindings row for c.ID is removed.
//   - If bind is non-nil, it is upserted (enforcing UNIQUE(thread_id) and UNIQUE(connector_id, external_chat_id)).
func (d *DB) UpdateConnectorWithChatBinding(ctx context.Context, c protocol.Connector, deleteExistingConnectorBinding bool, bind *protocol.ChatBinding) (protocol.Connector, error) {
	cfg, err := d.connectorConfigJSON(c)
	if err != nil {
		return protocol.Connector{}, err
	}
	tx, err := d.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return protocol.Connector{}, fmt.Errorf("begin update connector with binding: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	now := time.Now().UTC()
	ct, err := tx.Exec(ctx, `
		UPDATE connectors SET name = $2, bot_id = $3, config = $4, enabled = $5, updated_at = $6
		WHERE id = $1
	`, c.ID, c.Name, nullableString(c.BotID), cfg, c.Enabled, now)
	if err != nil {
		return protocol.Connector{}, fmt.Errorf("update connector: %w", err)
	}
	if ct.RowsAffected() == 0 {
		return protocol.Connector{}, ErrNotFound
	}
	if deleteExistingConnectorBinding {
		if _, err := tx.Exec(ctx, `DELETE FROM chat_bindings WHERE connector_id = $1`, strings.TrimSpace(c.ID)); err != nil {
			return protocol.Connector{}, fmt.Errorf("delete old chat binding: %w", err)
		}
	}
	if bind != nil {
		b := *bind
		if b.ID == "" {
			b.ID = uuid.NewString()
		}
		if b.WorkspaceID == "" {
			b.WorkspaceID = DefaultWorkspaceID
		}
		if b.Provider == "" {
			b.Provider = c.Kind
		}
		if _, err := tx.Exec(ctx, `
			INSERT INTO chat_bindings (id, workspace_id, thread_id, connector_id, provider, external_chat_id, external_chat_name, created_at, updated_at)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $8)
			ON CONFLICT (thread_id) DO UPDATE
			SET connector_id = EXCLUDED.connector_id,
				provider = EXCLUDED.provider,
				external_chat_id = EXCLUDED.external_chat_id,
				external_chat_name = EXCLUDED.external_chat_name,
				updated_at = EXCLUDED.updated_at
		`, b.ID, b.WorkspaceID, strings.TrimSpace(b.ThreadID), strings.TrimSpace(b.ConnectorID),
			string(b.Provider), strings.TrimSpace(b.ExternalChatID), strings.TrimSpace(b.ExternalChatName), now); err != nil {
			var pgErr *pgconn.PgError
			if errors.As(err, &pgErr) && pgErr.Code == "23505" {
				return protocol.Connector{}, ErrChatGroupAlreadyBound
			}
			return protocol.Connector{}, fmt.Errorf("upsert chat binding: %w", err)
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return protocol.Connector{}, fmt.Errorf("commit update connector with binding: %w", err)
	}
	return d.GetConnector(ctx, c.ID)
}

// ClearWorkstreamChatBinding atomically deletes chat_bindings for threadID and clears boundGroupId
// / boundGroupName on every Lark connector attached to threadID in one transaction.
func (d *DB) ClearWorkstreamChatBinding(ctx context.Context, workspaceID, threadID string) error {
	tx, err := d.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return fmt.Errorf("begin clear workstream chat binding: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	if _, err := tx.Exec(ctx, `DELETE FROM chat_bindings WHERE thread_id = $1`, strings.TrimSpace(threadID)); err != nil {
		return fmt.Errorf("delete chat binding: %w", err)
	}
	if _, err := tx.Exec(ctx, `
		UPDATE connectors
		SET config = config - 'boundGroupId' - 'boundGroupName', updated_at = $3
		WHERE workspace_id = $1 AND bot_id = $2 AND kind = 'lark'
			AND (config ? 'boundGroupId' OR config ? 'boundGroupName')
	`, workspaceID, strings.TrimSpace(threadID), time.Now().UTC()); err != nil {
		return fmt.Errorf("clear connector bound group: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit clear workstream chat binding: %w", err)
	}
	return nil
}
