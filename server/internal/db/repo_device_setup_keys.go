package db

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

// Setup key lifecycle statuses (device_setup_keys.status).
const (
	SetupKeyPending       = "pending"
	SetupKeyClaiming      = "claiming"
	SetupKeyPaired        = "paired"
	SetupKeyAlreadyPaired = "already_paired"
	SetupKeyFailed        = "failed"
)

// DeviceSetupKeyRow is a durable single-use setup key stored in device_setup_keys.
// Only the SHA-256 hex digest of the plaintext secret is stored in key_hash.
type DeviceSetupKeyRow struct {
	ID            string
	KeyHash       string
	WorkspaceID   string
	UserID        string
	Access        string
	MemberUserIDs []string
	Admin         bool
	Status        string
	NodeID        string
	ExpiresAt     time.Time
	UsedAt        *time.Time
	CreatedAt     time.Time
}

const deviceSetupKeyColumns = `id, key_hash, workspace_id, user_id, access, member_user_ids, admin,
	status, node_id, expires_at, used_at, created_at`

func scanDeviceSetupKey(row pgx.Row) (DeviceSetupKeyRow, error) {
	var r DeviceSetupKeyRow
	var membersRaw []byte
	err := row.Scan(
		&r.ID, &r.KeyHash, &r.WorkspaceID, &r.UserID, &r.Access, &membersRaw, &r.Admin,
		&r.Status, &r.NodeID, &r.ExpiresAt, &r.UsedAt, &r.CreatedAt,
	)
	if err != nil {
		return DeviceSetupKeyRow{}, mapNotFound(err)
	}
	if len(membersRaw) > 0 {
		_ = json.Unmarshal(membersRaw, &r.MemberUserIDs)
	}
	r.ExpiresAt = r.ExpiresAt.UTC()
	r.CreatedAt = r.CreatedAt.UTC()
	if r.UsedAt != nil {
		utc := r.UsedAt.UTC()
		r.UsedAt = &utc
	}
	return r, nil
}

// CreateDeviceSetupKey inserts a fresh pending setup key and best-effort prunes stale rows
// expired more than 24 hours ago.
func (d *DB) CreateDeviceSetupKey(ctx context.Context, r DeviceSetupKeyRow) (DeviceSetupKeyRow, error) {
	if r.Status == "" {
		r.Status = SetupKeyPending
	}
	if r.Access == "" {
		r.Access = "personal"
	}
	members := r.MemberUserIDs
	if members == nil {
		members = []string{}
	}
	membersJSON, err := json.Marshal(members)
	if err != nil {
		return DeviceSetupKeyRow{}, fmt.Errorf("marshal setup key members: %w", err)
	}
	out, err := scanDeviceSetupKey(d.pool.QueryRow(ctx, `
		INSERT INTO device_setup_keys (id, key_hash, workspace_id, user_id, access, member_user_ids,
			admin, status, node_id, expires_at, used_at, created_at)
		VALUES ($1, $2, $3, $4, $5, $6::jsonb, $7, $8, $9, $10, NULL, NOW())
		RETURNING `+deviceSetupKeyColumns,
		r.ID, r.KeyHash, r.WorkspaceID, r.UserID, r.Access, string(membersJSON),
		r.Admin, r.Status, r.NodeID, r.ExpiresAt.UTC()))
	if err != nil {
		return DeviceSetupKeyRow{}, fmt.Errorf("create device setup key: %w", err)
	}
	_, _ = d.pool.Exec(ctx, `DELETE FROM device_setup_keys WHERE expires_at < $1`, time.Now().UTC().Add(-24*time.Hour))
	return out, nil
}

// GetDeviceSetupKeyByHash returns a setup key row by its sha256 hex key_hash without claiming it.
func (d *DB) GetDeviceSetupKeyByHash(ctx context.Context, keyHash string) (DeviceSetupKeyRow, error) {
	return scanDeviceSetupKey(d.pool.QueryRow(ctx,
		`SELECT `+deviceSetupKeyColumns+` FROM device_setup_keys WHERE key_hash = $1`, keyHash))
}

// GetDeviceSetupKeyByID returns a setup key row by its non-secret public id.
func (d *DB) GetDeviceSetupKeyByID(ctx context.Context, id string) (DeviceSetupKeyRow, error) {
	return scanDeviceSetupKey(d.pool.QueryRow(ctx,
		`SELECT `+deviceSetupKeyColumns+` FROM device_setup_keys WHERE id = $1`, id))
}

// ClaimDeviceSetupKey atomically transitions a pending, unexpired setup key to nextStatus
// (e.g. SetupKeyAlreadyPaired or SetupKeyClaiming) in one conditional UPDATE ... RETURNING.
// Returns ErrNotFound when the key does not exist, was already claimed, or has expired at now.
func (d *DB) ClaimDeviceSetupKey(ctx context.Context, keyHash, nextStatus, nodeID string, now time.Time) (DeviceSetupKeyRow, error) {
	return scanDeviceSetupKey(d.pool.QueryRow(ctx, `
		UPDATE device_setup_keys
		SET status = $2, node_id = $3, used_at = $4
		WHERE key_hash = $1 AND status = 'pending' AND expires_at > $4
		RETURNING `+deviceSetupKeyColumns,
		keyHash, nextStatus, nodeID, now.UTC()))
}

// MarkDeviceSetupKeyStatus updates an existing setup key's status and node_id (e.g. moving a
// claimed key to failed when pairing creation fails, or invalidating a removed member's key).
func (d *DB) MarkDeviceSetupKeyStatus(ctx context.Context, id, status, nodeID string, now time.Time) error {
	if strings.TrimSpace(id) == "" {
		return nil
	}
	_, err := d.pool.Exec(ctx, `
		UPDATE device_setup_keys
		SET status = $2, node_id = $3, used_at = COALESCE(used_at, $4)
		WHERE id = $1`,
		id, status, nodeID, now.UTC())
	return err
}

// ApproveDevicePairingWithSetupKey approves a pending pairing, registers the device node (and
// selected members), and atomically marks the setup key paired in the same database transaction.
func (d *DB) ApproveDevicePairingWithSetupKey(ctx context.Context, id string, now time.Time, n PairedDeviceRow, setupKeyID string) (DevicePairing, PairedDeviceRow, error) {
	tx, err := d.pool.Begin(ctx)
	if err != nil {
		return DevicePairing{}, PairedDeviceRow{}, err
	}
	defer tx.Rollback(ctx)
	p, err := scanPairing(tx.QueryRow(ctx, decidePairingSQL, id, PairingApproved, n.NodeID, n.OwnerUserID, now.UTC(), n.WorkspaceID))
	if errors.Is(err, ErrNotFound) {
		err = ErrPairingNotPending
	}
	if err != nil {
		return DevicePairing{}, PairedDeviceRow{}, err
	}
	dev, err := insertPairedDevice(ctx, tx, n)
	if err != nil {
		return DevicePairing{}, PairedDeviceRow{}, err
	}
	if strings.TrimSpace(setupKeyID) != "" {
		if _, err := tx.Exec(ctx, `
			UPDATE device_setup_keys
			SET status = $2, node_id = $3
			WHERE id = $1`,
			setupKeyID, SetupKeyPaired, dev.NodeID); err != nil {
			return DevicePairing{}, PairedDeviceRow{}, fmt.Errorf("finalize device setup key: %w", err)
		}
	}
	return p, dev, tx.Commit(ctx)
}
