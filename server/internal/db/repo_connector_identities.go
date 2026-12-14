package db

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// ConnectorIdentity links a sender of an external chat app (a Lark open_id) to a ton618 user.
type ConnectorIdentity struct {
	ID            string
	ConnectorID   string
	ExternalID    string
	ExternalName  string
	UserID        string
	UserName      string
	UserEmail     string
	UserAvatarURL string
	CreatedAt     string
}

// ConnectorBindToken is a one-time account link sent to an unlinked sender.
type ConnectorBindToken struct {
	ConnectorID  string
	ExternalID   string
	ExternalName string
	Pending      json.RawMessage
	ExpiresAt    time.Time
	ConsumedAt   *time.Time
	ConsumedBy   string
}

// ErrBindTokenUsed is returned when a bind link was already used or has expired.
var ErrBindTokenUsed = errors.New("this link was already used or has expired")

// GetConnectorIdentity returns the user linked to externalID on a connector (ErrNotFound when none).
func (d *DB) GetConnectorIdentity(ctx context.Context, connectorID, externalID string) (ConnectorIdentity, error) {
	var ci ConnectorIdentity
	var created time.Time
	err := d.pool.QueryRow(ctx, `
		SELECT ci.id, ci.connector_id, ci.external_id, ci.external_name, ci.user_id,
			COALESCE(u.name, ''), COALESCE(u.email, ''), COALESCE(u.avatar_url, ''), ci.created_at
		FROM connector_identities ci LEFT JOIN users u ON u.id = ci.user_id
		WHERE ci.connector_id = $1 AND ci.external_id = $2`, connectorID, externalID).
		Scan(&ci.ID, &ci.ConnectorID, &ci.ExternalID, &ci.ExternalName, &ci.UserID, &ci.UserName, &ci.UserEmail, &ci.UserAvatarURL, &created)
	if err != nil {
		return ConnectorIdentity{}, mapNotFound(err)
	}
	ci.CreatedAt = formatTS(created)
	return ci, nil
}

// ListConnectorIdentities returns a connector's linked senders, oldest first.
func (d *DB) ListConnectorIdentities(ctx context.Context, connectorID string) ([]ConnectorIdentity, error) {
	rows, err := d.pool.Query(ctx, `
		SELECT ci.id, ci.connector_id, ci.external_id, ci.external_name, ci.user_id,
			COALESCE(u.name, ''), COALESCE(u.email, ''), COALESCE(u.avatar_url, ''), ci.created_at
		FROM connector_identities ci LEFT JOIN users u ON u.id = ci.user_id
		WHERE ci.connector_id = $1
		ORDER BY ci.created_at ASC, ci.id ASC`, connectorID)
	if err != nil {
		return nil, fmt.Errorf("list connector identities: %w", err)
	}
	defer rows.Close()
	out := make([]ConnectorIdentity, 0)
	for rows.Next() {
		var ci ConnectorIdentity
		var created time.Time
		if err := rows.Scan(&ci.ID, &ci.ConnectorID, &ci.ExternalID, &ci.ExternalName, &ci.UserID, &ci.UserName, &ci.UserEmail, &ci.UserAvatarURL, &created); err != nil {
			return nil, fmt.Errorf("scan connector identity: %w", err)
		}
		ci.CreatedAt = formatTS(created)
		out = append(out, ci)
	}
	return out, rows.Err()
}

// LinkConnectorIdentity links externalID on a connector to userID, replacing an earlier link.
func (d *DB) LinkConnectorIdentity(ctx context.Context, connectorID, externalID, externalName, userID string) error {
	_, err := d.pool.Exec(ctx, `
		INSERT INTO connector_identities (id, connector_id, external_id, external_name, user_id)
		VALUES ($1, $2, $3, $4, $5)
		ON CONFLICT (connector_id, external_id) DO UPDATE
		SET user_id = EXCLUDED.user_id,
			external_name = CASE WHEN EXCLUDED.external_name <> '' THEN EXCLUDED.external_name ELSE connector_identities.external_name END,
			updated_at = NOW()`,
		uuid.NewString(), connectorID, externalID, externalName, userID)
	if err != nil {
		return fmt.Errorf("link connector identity: %w", err)
	}
	return nil
}

// UnlinkConnectorIdentity removes one linked sender.
func (d *DB) UnlinkConnectorIdentity(ctx context.Context, connectorID, identityID string) error {
	ct, err := d.pool.Exec(ctx, `DELETE FROM connector_identities WHERE connector_id = $1 AND id = $2`, connectorID, identityID)
	if err != nil {
		return fmt.Errorf("unlink connector identity: %w", err)
	}
	if ct.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// CreateConnectorBindToken stores a one-time link (by hash) for an unlinked sender, along with the
// message that triggered it.
func (d *DB) CreateConnectorBindToken(ctx context.Context, tokenHash string, t ConnectorBindToken) error {
	pending := t.Pending
	if len(pending) == 0 {
		pending = json.RawMessage(`{}`)
	}
	_, err := d.pool.Exec(ctx, `
		INSERT INTO connector_bind_tokens (token_hash, connector_id, external_id, external_name, pending, expires_at)
		VALUES ($1, $2, $3, $4, $5, $6)`,
		tokenHash, t.ConnectorID, t.ExternalID, t.ExternalName, []byte(pending), t.ExpiresAt.UTC())
	if err != nil {
		return fmt.Errorf("create bind token: %w", err)
	}
	return nil
}

// RecentConnectorBindToken reports whether an unused, unexpired link was issued to externalID
// after since (so the connector does not send a new link for every message).
func (d *DB) RecentConnectorBindToken(ctx context.Context, connectorID, externalID string, since time.Time) (bool, error) {
	var exists bool
	err := d.pool.QueryRow(ctx, `
		SELECT EXISTS (SELECT 1 FROM connector_bind_tokens
			WHERE connector_id = $1 AND external_id = $2 AND consumed_at IS NULL
				AND expires_at > NOW() AND created_at > $3)`,
		connectorID, externalID, since.UTC()).Scan(&exists)
	if err != nil {
		return false, fmt.Errorf("recent bind token: %w", err)
	}
	return exists, nil
}

// UpdateConnectorBindPending replaces the pending message of a sender's newest open link, so the
// latest message is the one delivered after linking.
func (d *DB) UpdateConnectorBindPending(ctx context.Context, connectorID, externalID string, pending json.RawMessage) error {
	_, err := d.pool.Exec(ctx, `
		UPDATE connector_bind_tokens SET pending = $3
		WHERE token_hash = (
			SELECT token_hash FROM connector_bind_tokens
			WHERE connector_id = $1 AND external_id = $2 AND consumed_at IS NULL AND expires_at > NOW()
			ORDER BY created_at DESC LIMIT 1)`,
		connectorID, externalID, []byte(pending))
	if err != nil {
		return fmt.Errorf("update bind pending: %w", err)
	}
	return nil
}

// GetConnectorBindToken looks up a link by its hash (ErrNotFound when unknown).
func (d *DB) GetConnectorBindToken(ctx context.Context, tokenHash string) (ConnectorBindToken, error) {
	return scanBindToken(d.pool.QueryRow(ctx, `
		SELECT connector_id, external_id, external_name, pending, expires_at, consumed_at, consumed_by
		FROM connector_bind_tokens WHERE token_hash = $1`, tokenHash))
}

// ConsumeConnectorBindToken marks a link used by userID and links the sender, atomically. It
// returns ErrBindTokenUsed when the link was already used or has expired.
func (d *DB) ConsumeConnectorBindToken(ctx context.Context, tokenHash, userID string) (ConnectorBindToken, error) {
	tx, err := d.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return ConnectorBindToken{}, fmt.Errorf("begin consume bind token: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	t, err := scanBindToken(tx.QueryRow(ctx, `
		WITH old AS (
			SELECT token_hash, pending FROM connector_bind_tokens
			WHERE token_hash = $1 AND consumed_at IS NULL AND expires_at > NOW()
			FOR UPDATE)
		UPDATE connector_bind_tokens t SET consumed_at = NOW(), consumed_by = $2, pending = '{}'::jsonb
		FROM old WHERE t.token_hash = old.token_hash AND t.consumed_at IS NULL
		RETURNING t.connector_id, t.external_id, t.external_name, old.pending, t.expires_at, t.consumed_at, t.consumed_by`,
		tokenHash, userID))
	if errors.Is(err, ErrNotFound) {
		return ConnectorBindToken{}, ErrBindTokenUsed
	}
	if err != nil {
		return ConnectorBindToken{}, err
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO connector_identities (id, connector_id, external_id, external_name, user_id)
		VALUES ($1, $2, $3, $4, $5)
		ON CONFLICT (connector_id, external_id) DO UPDATE
		SET user_id = EXCLUDED.user_id, external_name = EXCLUDED.external_name, updated_at = NOW()`,
		uuid.NewString(), t.ConnectorID, t.ExternalID, t.ExternalName, userID); err != nil {
		return ConnectorBindToken{}, fmt.Errorf("link connector identity: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return ConnectorBindToken{}, fmt.Errorf("commit consume bind token: %w", err)
	}
	return t, nil
}

// DeleteUnusedConnectorBindToken removes a link that was never used (it could not be sent).
func (d *DB) DeleteUnusedConnectorBindToken(ctx context.Context, connectorID, tokenHash string) error {
	_, err := d.pool.Exec(ctx, `DELETE FROM connector_bind_tokens
		WHERE token_hash = $1 AND connector_id = $2 AND consumed_at IS NULL`, tokenHash, connectorID)
	if err != nil {
		return fmt.Errorf("delete bind token: %w", err)
	}
	return nil
}

// PruneConnectorBindTokens drops links that expired more than maxAge ago, and links used more than
// maxAge ago (both hold the sender's message in pending).
func (d *DB) PruneConnectorBindTokens(ctx context.Context, maxAge time.Duration) error {
	cutoff := time.Now().UTC().Add(-maxAge)
	_, err := d.pool.Exec(ctx, `DELETE FROM connector_bind_tokens
		WHERE expires_at < $1 OR (consumed_at IS NOT NULL AND consumed_at < $1)`, cutoff)
	if err != nil {
		return fmt.Errorf("prune bind tokens: %w", err)
	}
	return nil
}

// IsWorkspaceMember reports whether userID belongs to workspaceID.
func (d *DB) IsWorkspaceMember(ctx context.Context, workspaceID, userID string) (bool, error) {
	_, err := d.GetWorkspaceMemberRole(ctx, workspaceID, userID)
	if errors.Is(err, ErrNotFound) {
		return false, nil
	}
	return err == nil, err
}

func scanBindToken(row pgx.Row) (ConnectorBindToken, error) {
	var t ConnectorBindToken
	var pending []byte
	if err := row.Scan(&t.ConnectorID, &t.ExternalID, &t.ExternalName, &pending, &t.ExpiresAt, &t.ConsumedAt, &t.ConsumedBy); err != nil {
		return ConnectorBindToken{}, mapNotFound(err)
	}
	t.Pending = json.RawMessage(pending)
	return t, nil
}
