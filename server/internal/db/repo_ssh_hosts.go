package db

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// SSH hosts (TON-160) are devices of their own: a node row (kind 'ssh', owner and access like
// a paired device) and one execution target `ssh-target id` → node `ssh-<target id>`. The
// private key is sealed in execution_targets.ssh_key_enc and never returned.

// SSHNodePrefix starts the node id of every SSH host.
const SSHNodePrefix = "ssh-"

// SSHNodeID is the node id of the SSH host whose target is targetID.
func SSHNodeID(targetID string) string { return SSHNodePrefix + targetID }

// ErrSSHKeyUnavailable means an SSH host has no stored key, or it can't be opened with this
// server's secret key.
var ErrSSHKeyUnavailable = errors.New("ssh host has no usable key")

func sshKeyAAD(targetID string) []byte { return []byte("execution_target_ssh_key:" + targetID) }

// SSHHostInput is what adding an SSH host stores.
type SSHHostInput struct {
	WorkspaceID   string
	OwnerUserID   string
	Access        string // personal | shared | selected
	MemberUserIDs []string
	Name          string
	Host          string
	Port          int
	User          string
	DefaultCwd    string
	// PrivateKey is the normalized private key (OpenSSH format, no passphrase).
	PrivateKey     []byte
	KeyFingerprint string
	HostKey        string
	HostKeyFP      string
}

// CreateSSHHost stores a new SSH host: its node, its target and its sealed key, in one
// transaction. Sealing is required: without a sealer the key is refused rather than stored in
// the clear.
func (d *DB) CreateSSHHost(ctx context.Context, in SSHHostInput) (protocol.ExecutionTarget, PairedDeviceRow, error) {
	s := d.secretSealer()
	if s == nil {
		return protocol.ExecutionTarget{}, PairedDeviceRow{}, ErrSecretsUnavailable
	}
	if in.WorkspaceID == "" {
		in.WorkspaceID = DefaultWorkspaceID
	}
	if in.Access != "shared" && in.Access != DeviceSelected {
		in.Access = "personal"
	}
	targetID := uuid.NewString()
	nodeID := SSHNodeID(targetID)
	sealed, err := s.Seal(in.PrivateKey, sshKeyAAD(targetID))
	if err != nil {
		return protocol.ExecutionTarget{}, PairedDeviceRow{}, fmt.Errorf("seal ssh key: %w", err)
	}
	cfg := protocol.SSHTargetConfig{
		Host:               in.Host,
		Port:               in.Port,
		User:               in.User,
		DefaultCwd:         in.DefaultCwd,
		HostKey:            in.HostKey,
		HostKeyFingerprint: in.HostKeyFP,
		KeyFingerprint:     in.KeyFingerprint,
	}
	cfgJSON, err := json.Marshal(cfg)
	if err != nil {
		return protocol.ExecutionTarget{}, PairedDeviceRow{}, err
	}
	tx, err := d.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return protocol.ExecutionTarget{}, PairedDeviceRow{}, err
	}
	defer func() { _ = tx.Rollback(context.Background()) }()
	if _, err := tx.Exec(ctx, `
		INSERT INTO nodes (id, workspace_id, name, hostname, os, arch, embedded, status, version,
			capabilities, kind, owner_user_id, access, selected_members, last_seen_at, created_at, updated_at)
		VALUES ($1, $2, $3, $4, '', '', FALSE, 'online', '', '["ssh"]'::jsonb, 'ssh', $5, $6,$7, NOW(), NOW(), NOW())`,
		nodeID, in.WorkspaceID, in.Name, in.Host, in.OwnerUserID, legacyDeviceAccess(in.Access), in.Access == DeviceSelected); err != nil {
		return protocol.ExecutionTarget{}, PairedDeviceRow{}, fmt.Errorf("create ssh node: %w", err)
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO execution_targets (id, workspace_id, node_id, name, kind, status, default_cwd,
			ssh_config, harnesses, env, error, is_default, ssh_key_enc, last_probed_at, created_at, updated_at)
		VALUES ($1, $2, $3, $4, 'ssh', 'online', $5, $6, '[]'::jsonb, '{}'::jsonb, '', FALSE, $7, NOW(), NOW(), NOW())`,
		targetID, in.WorkspaceID, nodeID, in.Name, in.DefaultCwd, cfgJSON, sealed); err != nil {
		return protocol.ExecutionTarget{}, PairedDeviceRow{}, fmt.Errorf("create ssh target: %w", err)
	}
	if err := replaceDeviceMembers(ctx, tx, nodeID, in.WorkspaceID, in.OwnerUserID, in.MemberUserIDs); err != nil {
		return protocol.ExecutionTarget{}, PairedDeviceRow{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return protocol.ExecutionTarget{}, PairedDeviceRow{}, err
	}
	tgt, err := d.GetTarget(ctx, targetID)
	if err != nil {
		return protocol.ExecutionTarget{}, PairedDeviceRow{}, err
	}
	dev, err := d.GetSSHHostDevice(ctx, nodeID)
	return tgt, dev, err
}

// SetSSHHostKey stores (or replaces) an SSH host's key and pins its host key. The host must be
// an SSH host target; everything else about it stays.
func (d *DB) SetSSHHostKey(ctx context.Context, targetID string, privateKey []byte, keyFP, hostKey, hostKeyFP string) (protocol.ExecutionTarget, error) {
	s := d.secretSealer()
	if s == nil {
		return protocol.ExecutionTarget{}, ErrSecretsUnavailable
	}
	sealed, err := s.Seal(privateKey, sshKeyAAD(targetID))
	if err != nil {
		return protocol.ExecutionTarget{}, fmt.Errorf("seal ssh key: %w", err)
	}
	ct, err := d.pool.Exec(ctx, `
		UPDATE execution_targets t SET
			ssh_key_enc = $2,
			ssh_config = COALESCE(t.ssh_config, '{}'::jsonb)
				|| jsonb_build_object('hostKey', $3::text, 'hostKeyFingerprint', $4::text, 'keyFingerprint', $5::text),
			status = 'online', error = '', updated_at = NOW()
		FROM nodes n
		WHERE t.id = $1 AND t.kind = 'ssh' AND n.id = t.node_id AND n.revoked_at IS NULL`, targetID, sealed, hostKey, hostKeyFP, keyFP)
	if err != nil {
		return protocol.ExecutionTarget{}, fmt.Errorf("set ssh key: %w", err)
	}
	if ct.RowsAffected() == 0 {
		return protocol.ExecutionTarget{}, ErrNotFound
	}
	return d.GetTarget(ctx, targetID)
}

// OpenSSHHostKey returns an SSH host's private key. ErrNotFound when the target or its SSH node
// does not exist or has been revoked; ErrSSHKeyUnavailable when none is stored or it can't be opened.
func (d *DB) OpenSSHHostKey(ctx context.Context, targetID string) ([]byte, error) {
	var sealed []byte
	if err := d.pool.QueryRow(ctx, `
		SELECT t.ssh_key_enc
		FROM execution_targets t
		JOIN nodes n ON n.id = t.node_id
		WHERE t.id = $1 AND t.kind = 'ssh' AND n.revoked_at IS NULL`, targetID).Scan(&sealed); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	if len(sealed) == 0 {
		return nil, ErrSSHKeyUnavailable
	}
	s := d.secretSealer()
	if s == nil {
		return nil, ErrSSHKeyUnavailable
	}
	key, err := s.Open(sealed, sshKeyAAD(targetID))
	if err != nil {
		return nil, ErrSSHKeyUnavailable
	}
	return key, nil
}

// GetSSHHostDevice returns an SSH host's node as a device row.
func (d *DB) GetSSHHostDevice(ctx context.Context, nodeID string) (PairedDeviceRow, error) {
	return scanPairedDevice(d.pool.QueryRow(ctx, `
		SELECT `+pairedDeviceColumns+` FROM nodes WHERE id = $1 AND kind = 'ssh'`, nodeID))
}

// ListSSHHostTargets returns the SSH host targets of a workspace (one per SSH node).
func (d *DB) ListSSHHostTargets(ctx context.Context, workspaceID string) ([]protocol.ExecutionTarget, error) {
	all, err := d.ListTargets(ctx, workspaceID)
	if err != nil {
		return nil, err
	}
	out := make([]protocol.ExecutionTarget, 0)
	for _, t := range all {
		if t.Kind == protocol.TargetKindSSH && strings.HasPrefix(t.NodeID, SSHNodePrefix) {
			out = append(out, t)
		}
	}
	return out, nil
}

// SSHTargetForNode returns the target of SSH host node nodeID.
func (d *DB) SSHTargetForNode(ctx context.Context, nodeID string) (protocol.ExecutionTarget, error) {
	id, ok := strings.CutPrefix(nodeID, SSHNodePrefix)
	if !ok || id == "" {
		return protocol.ExecutionTarget{}, ErrNotFound
	}
	return d.GetTarget(ctx, id)
}

// DeleteSSHHost removes an SSH host: its target (threads and projects move to the workspace's
// fallback target, as for any removed target) and its node.
func (d *DB) DeleteSSHHost(ctx context.Context, targetID string) error {
	if err := d.DeleteTarget(ctx, targetID); err != nil {
		return err
	}
	_, err := d.pool.Exec(ctx, `DELETE FROM nodes WHERE id = $1 AND kind = 'ssh'`, SSHNodeID(targetID))
	return err
}

// TouchSSHHost records that the server reached an SSH host (online) or could not (offline).
// Revoked SSH hosts are never flipped back to online and return ErrNotFound.
func (d *DB) TouchSSHHost(ctx context.Context, nodeID string, online bool) error {
	status := protocol.NodeStatusOffline
	if online {
		status = protocol.NodeStatusOnline
	}
	if online {
		ct, err := d.pool.Exec(ctx, `UPDATE nodes SET status = $2, last_seen_at = $3, updated_at = $3 WHERE id = $1 AND kind = 'ssh' AND revoked_at IS NULL`,
			nodeID, string(status), time.Now().UTC())
		if err != nil {
			return err
		}
		if ct.RowsAffected() == 0 {
			return ErrNotFound
		}
		return nil
	}
	ct, err := d.pool.Exec(ctx, `UPDATE nodes SET status = $2, updated_at = NOW() WHERE id = $1 AND kind = 'ssh' AND revoked_at IS NULL`, nodeID, string(status))
	if err != nil {
		return err
	}
	if ct.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// CountSSHHostsNeedingKey counts active (non-revoked) SSH hosts with no stored key (migrated from ~/.ssh/config).
func (d *DB) CountSSHHostsNeedingKey(ctx context.Context) (total, needKey int, err error) {
	err = d.pool.QueryRow(ctx, `
		SELECT COUNT(*), COUNT(*) FILTER (WHERE t.ssh_key_enc IS NULL)
		FROM execution_targets t
		LEFT JOIN nodes n ON n.id = t.node_id
		WHERE t.kind = 'ssh' AND n.revoked_at IS NULL`).Scan(&total, &needKey)
	return total, needKey, err
}

// MigrateSSHHostsToDevices moves SSH targets that still run on some computer's node (hosts
// added before TON-160, or by an older binary after a rollback) onto a node of their own, as
// migration 047 does. They keep their rows, threads and projects, are shared with the
// workspace like before, and have no key, so they show "Needs a key". Idempotent; returns how
// many hosts moved.
func (d *DB) MigrateSSHHostsToDevices(ctx context.Context) (int, error) {
	tx, err := d.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return 0, err
	}
	defer func() { _ = tx.Rollback(context.Background()) }()
	if _, err := tx.Exec(ctx, `
		INSERT INTO nodes (id, workspace_id, name, hostname, os, arch, embedded, status, version,
			capabilities, kind, owner_user_id, access, last_seen_at, created_at, updated_at)
		SELECT 'ssh-' || t.id, t.workspace_id, t.name,
			COALESCE(NULLIF(t.ssh_config->>'host', ''), NULLIF(t.ssh_config->>'hostAlias', ''), ''),
			'', '', FALSE, 'offline', '', '["ssh"]'::jsonb, 'ssh', '', 'shared', NOW(), t.created_at, NOW()
		FROM execution_targets t
		WHERE t.kind = 'ssh' AND t.node_id NOT LIKE 'ssh-%'
		ON CONFLICT (id) DO NOTHING`); err != nil {
		return 0, fmt.Errorf("create ssh host nodes: %w", err)
	}
	ct, err := tx.Exec(ctx, `
		UPDATE execution_targets
		SET node_id = 'ssh-' || id, status = 'offline', error = '', updated_at = NOW()
		WHERE kind = 'ssh' AND node_id NOT LIKE 'ssh-%'`)
	if err != nil {
		return 0, fmt.Errorf("move ssh targets: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return 0, err
	}
	return int(ct.RowsAffected()), nil
}
