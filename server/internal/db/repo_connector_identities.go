package db

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// ConnectorIdentity links a sender of an external chat app (a Lark open_id) to a ton618 user.
type ConnectorIdentity struct {
	ID           string
	ConnectorID  string
	ExternalID   string
	ExternalName string
	UserID       string
	UserName     string
	UserEmail    string
	CreatedAt    string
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
	// Expired is expires_at <= NOW() by the database clock (the one revocation uses).
	Expired bool
}

// ErrBindTokenUsed is returned when a bind link was already used or has expired.
var ErrBindTokenUsed = errors.New("this link was already used or has expired")

// ErrBindSenderMismatch is returned when the Lark account that signed in is not the sender the
// link was sent to (TON-131).
var ErrBindSenderMismatch = errors.New("this link was sent to a different account")

// ErrIdentityLinkedElsewhere is returned when the sender is already linked to another ton618
// user: a link is never moved to someone else; the current link has to be removed first.
var ErrIdentityLinkedElsewhere = errors.New("this account is already linked to someone else")

// GetConnectorIdentity returns the user linked to externalID on a connector (ErrNotFound when none).
func (d *DB) GetConnectorIdentity(ctx context.Context, connectorID, externalID string) (ConnectorIdentity, error) {
	var ci ConnectorIdentity
	var created time.Time
	err := d.pool.QueryRow(ctx, `
		SELECT ci.id, ci.connector_id, ci.external_id, ci.external_name, ci.user_id,
			COALESCE(u.name, ''), COALESCE(u.email, ''), ci.created_at
		FROM connector_identities ci LEFT JOIN users u ON u.id = ci.user_id
		WHERE ci.connector_id = $1 AND ci.external_id = $2`, connectorID, externalID).
		Scan(&ci.ID, &ci.ConnectorID, &ci.ExternalID, &ci.ExternalName, &ci.UserID, &ci.UserName, &ci.UserEmail, &created)
	if err != nil {
		return ConnectorIdentity{}, mapNotFound(err)
	}
	ci.CreatedAt = formatTS(created)
	return ci, nil
}

// GetConnectorIdentityByID returns one linked sender of a connector (ErrNotFound when none).
func (d *DB) GetConnectorIdentityByID(ctx context.Context, connectorID, identityID string) (ConnectorIdentity, error) {
	var ci ConnectorIdentity
	var created time.Time
	err := d.pool.QueryRow(ctx, `
		SELECT ci.id, ci.connector_id, ci.external_id, ci.external_name, ci.user_id,
			COALESCE(u.name, ''), COALESCE(u.email, ''), ci.created_at
		FROM connector_identities ci LEFT JOIN users u ON u.id = ci.user_id
		WHERE ci.connector_id = $1 AND ci.id = $2`, connectorID, identityID).
		Scan(&ci.ID, &ci.ConnectorID, &ci.ExternalID, &ci.ExternalName, &ci.UserID, &ci.UserName, &ci.UserEmail, &created)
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
			COALESCE(u.name, ''), COALESCE(u.email, ''), ci.created_at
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
		if err := rows.Scan(&ci.ID, &ci.ConnectorID, &ci.ExternalID, &ci.ExternalName, &ci.UserID, &ci.UserName, &ci.UserEmail, &created); err != nil {
			return nil, fmt.Errorf("scan connector identity: %w", err)
		}
		ci.CreatedAt = formatTS(created)
		out = append(out, ci)
	}
	return out, rows.Err()
}

// LinkConnectorIdentity links externalID on a connector to userID. It never moves an existing
// link to another user: then it returns ErrIdentityLinkedElsewhere (unlink first). Linking the
// same user again only refreshes the name.
func (d *DB) LinkConnectorIdentity(ctx context.Context, connectorID, externalID, externalName, userID string) error {
	ct, err := d.pool.Exec(ctx, `
		INSERT INTO connector_identities (id, connector_id, external_id, external_name, user_id)
		VALUES ($1, $2, $3, $4, $5)
		ON CONFLICT (connector_id, external_id) DO UPDATE
		SET external_name = CASE WHEN EXCLUDED.external_name <> '' THEN EXCLUDED.external_name ELSE connector_identities.external_name END,
			updated_at = NOW()
		WHERE connector_identities.user_id = EXCLUDED.user_id`,
		uuid.NewString(), connectorID, externalID, externalName, userID)
	if err != nil {
		return fmt.Errorf("link connector identity: %w", err)
	}
	if ct.RowsAffected() == 0 {
		return ErrIdentityLinkedElsewhere
	}
	return nil
}

// UnlinkConnectorSender removes the link of externalID on a connector (the sender's /unlink) and
// returns the user it pointed at ("" with ErrNotFound when there was none).
func (d *DB) UnlinkConnectorSender(ctx context.Context, connectorID, externalID string) (string, error) {
	var userID string
	err := d.pool.QueryRow(ctx, `DELETE FROM connector_identities WHERE connector_id = $1 AND external_id = $2
		RETURNING user_id`, connectorID, externalID).Scan(&userID)
	if err != nil {
		return "", mapNotFound(err)
	}
	return userID, nil
}

// UnlinkOwnConnectorIdentity removes one of userID's own links on a connector of workspaceID,
// and of connectorID when set (ErrNotFound when the link is someone else's, on another
// connector or in another workspace).
func (d *DB) UnlinkOwnConnectorIdentity(ctx context.Context, workspaceID, userID, identityID, connectorID string) (string, error) {
	var got string
	err := d.pool.QueryRow(ctx, `
		DELETE FROM connector_identities ci USING connectors c
		WHERE ci.id = $1 AND ci.user_id = $2 AND c.id = ci.connector_id AND c.workspace_id = $3
			AND ($4 = '' OR ci.connector_id = $4)
		RETURNING ci.connector_id`, identityID, userID, workspaceID, connectorID).Scan(&got)
	if err != nil {
		return "", mapNotFound(err)
	}
	return got, nil
}

// ListLinkedAccounts returns the chat accounts linked to userID on Lark connectors of
// workspaceID, newest first.
func (d *DB) ListLinkedAccounts(ctx context.Context, workspaceID, userID string) ([]protocol.ConnectorLinkedAccount, error) {
	rows, err := d.pool.Query(ctx, `
		SELECT ci.id, ci.connector_id, c.name, COALESCE(c.bot_id, ''),
			CASE WHEN c.scope = 'workstreams' THEN 'Workstreams' ELSE COALESCE(t.title, '') END,
			COALESCE(c.config->>'domain', ''), ci.external_name, ci.created_at
		FROM connector_identities ci
		JOIN connectors c ON c.id = ci.connector_id
		LEFT JOIN threads t ON t.id = c.bot_id
		WHERE ci.user_id = $1 AND c.workspace_id = $2 AND c.kind = 'lark'
		ORDER BY ci.created_at DESC, ci.id DESC`, userID, workspaceID)
	if err != nil {
		return nil, fmt.Errorf("list linked accounts: %w", err)
	}
	defer rows.Close()
	out := make([]protocol.ConnectorLinkedAccount, 0)
	for rows.Next() {
		var a protocol.ConnectorLinkedAccount
		var domain string
		var created time.Time
		if err := rows.Scan(&a.ID, &a.ConnectorID, &a.ConnectorName, &a.BotID, &a.BotName, &domain, &a.ExternalName, &created); err != nil {
			return nil, fmt.Errorf("scan linked account: %w", err)
		}
		a.Cloud = protocol.LarkCloudName(domain)
		a.CreatedAt = formatTS(created)
		out = append(out, a)
	}
	return out, rows.Err()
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

// ReplaceConnectorBindToken stores a new link for a sender and revokes every older link of
// theirs that is still open, so only the newest link they were sent works (TON-131).
func (d *DB) ReplaceConnectorBindToken(ctx context.Context, tokenHash string, t ConnectorBindToken) error {
	tx, err := d.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return fmt.Errorf("begin replace bind token: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if err := revokeOpenBindTokens(ctx, tx, t.ConnectorID, t.ExternalID, ""); err != nil {
		return err
	}
	pending := t.Pending
	if len(pending) == 0 {
		pending = json.RawMessage(`{}`)
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO connector_bind_tokens (token_hash, connector_id, external_id, external_name, pending, expires_at)
		VALUES ($1, $2, $3, $4, $5, $6)`,
		tokenHash, t.ConnectorID, t.ExternalID, t.ExternalName, []byte(pending), t.ExpiresAt.UTC()); err != nil {
		return fmt.Errorf("create bind token: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit replace bind token: %w", err)
	}
	return nil
}

// revokeOpenBindTokens ends a sender's open links (except keepHash) at once and drops the
// message they held. A revoked link reads as expired.
func revokeOpenBindTokens(ctx context.Context, tx pgx.Tx, connectorID, externalID, keepHash string) error {
	if _, err := tx.Exec(ctx, `
		UPDATE connector_bind_tokens SET expires_at = LEAST(expires_at, NOW()), pending = '{}'::jsonb
		WHERE connector_id = $1 AND external_id = $2 AND consumed_at IS NULL AND expires_at > NOW()
			AND token_hash <> $3`, connectorID, externalID, keepHash); err != nil {
		return fmt.Errorf("revoke open bind tokens: %w", err)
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
		SELECT connector_id, external_id, external_name, pending, expires_at, consumed_at, consumed_by,
			expires_at <= NOW()
		FROM connector_bind_tokens WHERE token_hash = $1`, tokenHash))
}

// ConsumeConnectorBindToken links the link's sender to userID once the person at the browser
// proved, through the sender's own chat app, that they are verifiedExternalID (TON-131). All in
// one transaction:
//   - the link must be open (else ErrBindTokenUsed) and sent to verifiedExternalID (else
//     ErrBindSenderMismatch; the link stays open for its real owner);
//   - a sender already linked to another user stays linked there (ErrIdentityLinkedElsewhere);
//   - the link is marked used, its held message is handed back and cleared, and the sender's
//     other open links are revoked.
//
// linked is false when the sender was already linked to userID.
func (d *DB) ConsumeConnectorBindToken(ctx context.Context, tokenHash, userID, verifiedExternalID, externalName string) (t ConnectorBindToken, linked bool, err error) {
	tx, err := d.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return ConnectorBindToken{}, false, fmt.Errorf("begin consume bind token: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	t, err = scanBindToken(tx.QueryRow(ctx, `
		SELECT connector_id, external_id, external_name, pending, expires_at, consumed_at, consumed_by,
			FALSE
		FROM connector_bind_tokens
		WHERE token_hash = $1 AND consumed_at IS NULL AND expires_at > NOW()
		FOR UPDATE`, tokenHash))
	if errors.Is(err, ErrNotFound) {
		return ConnectorBindToken{}, false, ErrBindTokenUsed
	}
	if err != nil {
		return ConnectorBindToken{}, false, err
	}
	if verifiedExternalID == "" || t.ExternalID != verifiedExternalID {
		return ConnectorBindToken{}, false, ErrBindSenderMismatch
	}
	name := firstNonEmptyString(externalName, t.ExternalName)
	// Insert the link, or read who has it. A concurrent /unlink can remove the row between the
	// two, so try twice.
	for attempt := 0; ; attempt++ {
		var current string
		err = tx.QueryRow(ctx, `
			INSERT INTO connector_identities (id, connector_id, external_id, external_name, user_id)
			VALUES ($1, $2, $3, $4, $5)
			ON CONFLICT (connector_id, external_id) DO NOTHING
			RETURNING user_id`,
			uuid.NewString(), t.ConnectorID, t.ExternalID, name, userID).Scan(&current)
		if err == nil {
			linked = true
			break
		}
		if !errors.Is(err, pgx.ErrNoRows) {
			return ConnectorBindToken{}, false, fmt.Errorf("link connector identity: %w", err)
		}
		err = tx.QueryRow(ctx, `SELECT user_id FROM connector_identities
			WHERE connector_id = $1 AND external_id = $2 FOR UPDATE`, t.ConnectorID, t.ExternalID).Scan(&current)
		if errors.Is(err, pgx.ErrNoRows) && attempt == 0 {
			continue
		}
		if err != nil {
			return ConnectorBindToken{}, false, fmt.Errorf("read connector identity: %w", err)
		}
		if current != userID {
			return ConnectorBindToken{}, false, ErrIdentityLinkedElsewhere
		}
		break
	}
	var consumedAt time.Time
	if err := tx.QueryRow(ctx, `UPDATE connector_bind_tokens
		SET consumed_at = NOW(), consumed_by = $2, pending = '{}'::jsonb
		WHERE token_hash = $1 RETURNING consumed_at`, tokenHash, userID).Scan(&consumedAt); err != nil {
		return ConnectorBindToken{}, false, fmt.Errorf("consume bind token: %w", err)
	}
	if err := revokeOpenBindTokens(ctx, tx, t.ConnectorID, t.ExternalID, tokenHash); err != nil {
		return ConnectorBindToken{}, false, err
	}
	if err := tx.Commit(ctx); err != nil {
		return ConnectorBindToken{}, false, fmt.Errorf("commit consume bind token: %w", err)
	}
	t.ConsumedAt, t.ConsumedBy = &consumedAt, userID
	return t, linked, nil
}

func firstNonEmptyString(vals ...string) string {
	for _, v := range vals {
		if v != "" {
			return v
		}
	}
	return ""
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

// PruneConnectorBindTokens clears the held message of every link that expired unused (a used
// link clears it when it is used), and drops links that expired or were used more than maxAge
// ago. The connector manager runs it on a timer (TON-131).
func (d *DB) PruneConnectorBindTokens(ctx context.Context, maxAge time.Duration) error {
	if _, err := d.pool.Exec(ctx, `UPDATE connector_bind_tokens SET pending = '{}'::jsonb
		WHERE consumed_at IS NULL AND expires_at <= NOW() AND pending <> '{}'::jsonb`); err != nil {
		return fmt.Errorf("scrub expired bind tokens: %w", err)
	}
	cutoff := time.Now().UTC().Add(-maxAge)
	if _, err := d.pool.Exec(ctx, `DELETE FROM connector_bind_tokens
		WHERE expires_at < $1 OR (consumed_at IS NOT NULL AND consumed_at < $1)`, cutoff); err != nil {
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
	if err := row.Scan(&t.ConnectorID, &t.ExternalID, &t.ExternalName, &pending, &t.ExpiresAt, &t.ConsumedAt, &t.ConsumedBy, &t.Expired); err != nil {
		return ConnectorBindToken{}, mapNotFound(err)
	}
	t.Pending = json.RawMessage(pending)
	return t, nil
}
