package db

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// ErrChatGroupAlreadyBound is returned when a (connector_id, external_chat_id) group is already
// bound to a different Workstream.
var ErrChatGroupAlreadyBound = errors.New("this chat group is already bound to another workstream")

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
