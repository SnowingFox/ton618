package db

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
)

// ErrReconnectRefused means a pairing may not take over the device it named: the device was
// removed, changed owner or workspace, or the computer's token stopped being valid (TON-367).
var ErrReconnectRefused = errors.New("this computer can't take its earlier device entry back")

// ListReconnectCandidates returns the devices pairing p proved it was, newest proof first as the
// computer sent them. Only live proof counts: a token that is neither revoked nor expired, of a
// device that wasn't removed.
func (d *DB) ListReconnectCandidates(ctx context.Context, p DevicePairing, now time.Time) ([]PairedDeviceRow, error) {
	var out []PairedDeviceRow
	for _, tokenID := range p.ProofTokenIDs {
		dev, err := scanPairedDevice(d.pool.QueryRow(ctx, `
			SELECT `+pairedDeviceColumns+` FROM nodes
			WHERE kind = 'device' AND revoked_at IS NULL AND (id, workspace_id) IN (
				SELECT node_id, workspace_id FROM node_tokens
				WHERE id = $1 AND kind = 'device' AND revoked_at IS NULL AND (expires_at IS NULL OR expires_at > $2))`, tokenID, now.UTC()))
		if errors.Is(err, ErrNotFound) {
			continue
		}
		if err != nil {
			return nil, fmt.Errorf("list reconnect candidates: %w", err)
		}
		out = append(out, dev)
	}
	return out, nil
}

// ReconnectDevicePairing approves pending pairing id as the existing device n: the computer keeps
// its device id, and with it its target, projects, folders and threads. n carries the owner,
// workspace and sharing version the caller checked, and the name and sharing to store.
//
// The proof and those checks are repeated here under the device's row lock, so a removal, an
// ownership or a sharing change that happened meanwhile wins (ErrReconnectRefused, nothing
// changed). setupKeyID, when set, is finalized in the same transaction.
func (d *DB) ReconnectDevicePairing(ctx context.Context, id string, now time.Time, n PairedDeviceRow, setupKeyID string) (DevicePairing, PairedDeviceRow, error) {
	fail := func(err error) (DevicePairing, PairedDeviceRow, error) {
		return DevicePairing{}, PairedDeviceRow{}, err
	}
	tx, err := d.pool.Begin(ctx)
	if err != nil {
		return fail(err)
	}
	defer tx.Rollback(ctx)
	before, err := scanPairedDevice(tx.QueryRow(ctx, `
		SELECT `+pairedDeviceColumns+` FROM nodes
		WHERE id = $1 AND workspace_id = $2 AND owner_user_id = $3 AND kind = 'device'
			AND revoked_at IS NULL AND sharing_version = $4
		FOR UPDATE`, n.NodeID, n.WorkspaceID, n.OwnerUserID, n.SharingVersion))
	if errors.Is(err, ErrNotFound) {
		return fail(ErrReconnectRefused)
	}
	if err != nil {
		return fail(err)
	}
	var proven bool
	if err := tx.QueryRow(ctx, `
		SELECT EXISTS (SELECT 1 FROM device_pairings p JOIN node_tokens t ON t.id = ANY(p.proof_token_ids)
			WHERE p.id = $1 AND t.node_id = $2 AND t.workspace_id = $3 AND t.kind = 'device'
				AND t.revoked_at IS NULL AND (t.expires_at IS NULL OR t.expires_at > $4))`,
		id, n.NodeID, n.WorkspaceID, now.UTC()).Scan(&proven); err != nil {
		return fail(err)
	}
	if !proven {
		return fail(ErrReconnectRefused)
	}
	p, err := scanPairing(tx.QueryRow(ctx, `
		UPDATE device_pairings SET status = 'approved', node_id = $2, approved_by = $3, workspace_id = $4,
			reconnected = TRUE, updated_at = NOW()
		WHERE id = $1 AND status = 'pending' AND expires_at > $5
		RETURNING `+pairingColumns, id, n.NodeID, n.OwnerUserID, n.WorkspaceID, now.UTC()))
	if errors.Is(err, ErrNotFound) {
		return fail(ErrPairingNotPending)
	}
	if err != nil {
		return fail(err)
	}
	resharing := n.Access != before.Access || n.Access == DeviceSelected
	dev, err := scanPairedDevice(tx.QueryRow(ctx, `
		UPDATE nodes SET name = $2, hostname = $3, os = $4, arch = $5, access = $6, selected_members = $7,
			sharing_version = sharing_version + CASE WHEN $8 THEN 1 ELSE 0 END, updated_at = NOW()
		WHERE id = $1
		RETURNING `+pairedDeviceColumns,
		n.NodeID, n.Name, n.Hostname, n.OS, n.Arch, legacyDeviceAccess(n.Access), n.Access == DeviceSelected, resharing))
	if err != nil {
		return fail(fmt.Errorf("reconnect device: %w", err))
	}
	if resharing {
		if err := replaceDeviceMembers(ctx, tx, n.NodeID, n.WorkspaceID, n.OwnerUserID, n.MemberUserIDs); err != nil {
			return fail(err)
		}
		dev.MemberUserIDs = n.MemberUserIDs
	}
	if strings.TrimSpace(setupKeyID) != "" {
		if err := finalizeDeviceSetupKey(ctx, tx, setupKeyID, dev.NodeID); err != nil {
			return fail(err)
		}
	}
	return p, dev, tx.Commit(ctx)
}

// RevokeNodeTokenBySecretHash revokes one node token and leaves the node's other tokens alone.
func (d *DB) RevokeNodeTokenBySecretHash(ctx context.Context, secretHash string, at time.Time) error {
	_, err := d.pool.Exec(ctx, `UPDATE node_tokens SET revoked_at = $2 WHERE secret_hash = $1 AND revoked_at IS NULL`, secretHash, at.UTC())
	return err
}
