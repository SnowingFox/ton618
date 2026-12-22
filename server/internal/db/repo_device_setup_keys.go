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

// ErrSetupKeyClaimLost means finalization found the setup key no longer in its expected
// provisional claiming state for the allocated node (M9).
var ErrSetupKeyClaimLost = errors.New("setup key claim is no longer active")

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

// ClaimDeviceSetupKey locks the setup-key row in a short transaction, evaluates current wall
// time strictly AFTER acquiring the row lock (M8: clock_timestamp() in production, or clock()
// in controlled-clock tests), and atomically transitions pending → nextStatus. Returns
// ErrNotFound when the key is missing, already claimed, or expired after the lock wait.
func (d *DB) ClaimDeviceSetupKey(ctx context.Context, keyHash, nextStatus, nodeID string, clock func() time.Time) (DeviceSetupKeyRow, error) {
	tx, err := d.pool.Begin(ctx)
	if err != nil {
		return DeviceSetupKeyRow{}, err
	}
	defer tx.Rollback(ctx)

	locked, err := scanDeviceSetupKey(tx.QueryRow(ctx, `
		SELECT `+deviceSetupKeyColumns+`
		FROM device_setup_keys
		WHERE key_hash = $1
		FOR UPDATE`,
		keyHash))
	if err != nil {
		return DeviceSetupKeyRow{}, err
	}

	var now time.Time
	if clock != nil {
		now = clock().UTC()
	} else {
		if err := tx.QueryRow(ctx, `SELECT clock_timestamp()`).Scan(&now); err != nil {
			return DeviceSetupKeyRow{}, err
		}
		now = now.UTC()
	}
	if locked.Status != SetupKeyPending || !now.Before(locked.ExpiresAt) {
		return DeviceSetupKeyRow{}, ErrNotFound
	}

	out, err := scanDeviceSetupKey(tx.QueryRow(ctx, `
		UPDATE device_setup_keys
		SET status = $2, node_id = $3, used_at = $4
		WHERE id = $1 AND status = 'pending' AND expires_at > $4
		RETURNING `+deviceSetupKeyColumns,
		locked.ID, nextStatus, nodeID, now))
	if err != nil {
		return DeviceSetupKeyRow{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return DeviceSetupKeyRow{}, err
	}
	return out, nil
}

// InvalidatePendingDeviceSetupKey transitions ONLY a still-pending setup key to failed (M9),
// never overwriting a committed paired, already_paired, or claiming row.
func (d *DB) InvalidatePendingDeviceSetupKey(ctx context.Context, id string, now time.Time) error {
	if strings.TrimSpace(id) == "" {
		return nil
	}
	_, err := d.pool.Exec(ctx, `
		UPDATE device_setup_keys
		SET status = $2, node_id = '', used_at = COALESCE(used_at, $3)
		WHERE id = $1 AND status = 'pending'`,
		id, SetupKeyFailed, now.UTC())
	return err
}

// FailClaimedDeviceSetupKey transitions ONLY the matching provisional claiming row for
// expectedNodeID to failed (M9), never overwriting already_paired, paired, or another node.
func (d *DB) FailClaimedDeviceSetupKey(ctx context.Context, id, expectedNodeID string, now time.Time) error {
	if strings.TrimSpace(id) == "" || strings.TrimSpace(expectedNodeID) == "" {
		return nil
	}
	_, err := d.pool.Exec(ctx, `
		UPDATE device_setup_keys
		SET status = $3, node_id = '', used_at = COALESCE(used_at, $4)
		WHERE id = $1 AND status = 'claiming' AND node_id = $2`,
		id, expectedNodeID, SetupKeyFailed, now.UTC())
	return err
}

// ApproveDevicePairingWithSetupKey approves a pending pairing, registers the device node (and
// selected members), and atomically transitions the matching provisional setup-key claim
// (status='claiming' AND node_id=$n.NodeID) to 'paired' in the same transaction (M9). Rolls
// back the entire transaction if the setup-key CAS does not match exactly one row.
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
		if err := finalizeDeviceSetupKey(ctx, tx, setupKeyID, dev.NodeID); err != nil {
			return DevicePairing{}, PairedDeviceRow{}, err
		}
	}
	return p, dev, tx.Commit(ctx)
}

// finalizeDeviceSetupKey moves the provisional claim of setupKeyID for nodeID to paired, or
// returns ErrSetupKeyClaimLost when it is no longer that claim.
func finalizeDeviceSetupKey(ctx context.Context, tx pgx.Tx, setupKeyID, nodeID string) error {
	ct, err := tx.Exec(ctx, `
		UPDATE device_setup_keys
		SET status = $2
		WHERE id = $1 AND status = 'claiming' AND node_id = $3`,
		setupKeyID, SetupKeyPaired, nodeID)
	if err != nil {
		return fmt.Errorf("finalize device setup key: %w", err)
	}
	if ct.RowsAffected() != 1 {
		return ErrSetupKeyClaimLost
	}
	return nil
}
