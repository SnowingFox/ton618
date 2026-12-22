package db

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// Pairing statuses (device_pairings.status).
const (
	PairingPending  = "pending"
	PairingApproved = "approved" // approved, token not yet handed to the daemon
	PairingRejected = "rejected"
	PairingExpired  = "expired"
	PairingClaimed  = "claimed" // the daemon polled and received its token
)

// ErrPairingCodeTaken means a pairing code collided with an existing one (retry with a new code).
var ErrPairingCodeTaken = errors.New("pairing code already in use")

// ErrPairingNotPending means a pairing was already decided or has expired.
var ErrPairingNotPending = errors.New("pairing is no longer pending")

// DevicePairing is a device_pairings row.
type DevicePairing struct {
	ID             string    `json:"id"`
	WorkspaceID    string    `json:"-"`
	Code           string    `json:"code"`
	PollSecretHash string    `json:"-"`
	Hostname       string    `json:"hostname"`
	OS             string    `json:"os"`
	Arch           string    `json:"arch"`
	RequestedName  string    `json:"requestedName"`
	Kind           string    `json:"kind"`
	Status         string    `json:"status"`
	NodeID         string    `json:"nodeId,omitempty"`
	ApprovedBy     string    `json:"-"`
	ExpiresAt      time.Time `json:"expiresAt"`
	CreatedAt      time.Time `json:"createdAt"`
	UpdatedAt      time.Time `json:"-"`
	// ProofTokenIDs are the node_tokens rows the computer proved it holds when it asked to pair
	// (TON-367): the devices it may come back as.
	ProofTokenIDs []string `json:"-"`
	// DaemonVersion is what the daemon reported: "" for one too old to send any proof, nil for a
	// pairing from before it was recorded.
	DaemonVersion *string `json:"-"`
	// Reconnected: the approval gave the computer its earlier device id back.
	Reconnected bool `json:"-"`
}

const pairingColumns = `id, workspace_id, code, poll_secret_hash, hostname, os, arch, requested_name, kind,
	status, node_id, approved_by, expires_at, created_at, updated_at, proof_token_ids, daemon_version, reconnected`

func scanPairing(row pgx.Row) (DevicePairing, error) {
	var p DevicePairing
	err := row.Scan(&p.ID, &p.WorkspaceID, &p.Code, &p.PollSecretHash, &p.Hostname, &p.OS, &p.Arch,
		&p.RequestedName, &p.Kind, &p.Status, &p.NodeID, &p.ApprovedBy, &p.ExpiresAt, &p.CreatedAt, &p.UpdatedAt,
		&p.ProofTokenIDs, &p.DaemonVersion, &p.Reconnected)
	if err != nil {
		return DevicePairing{}, mapNotFound(err)
	}
	p.ExpiresAt, p.CreatedAt, p.UpdatedAt = p.ExpiresAt.UTC(), p.CreatedAt.UTC(), p.UpdatedAt.UTC()
	return p, nil
}

// CreateDevicePairing inserts a pending pairing. A duplicate code returns ErrPairingCodeTaken.
func (d *DB) CreateDevicePairing(ctx context.Context, p DevicePairing) (DevicePairing, error) {
	if p.WorkspaceID == "" {
		p.WorkspaceID = DefaultWorkspaceID
	}
	if p.Status == "" {
		p.Status = PairingPending
	}
	if p.Kind == "" {
		p.Kind = "device"
	}
	if p.ProofTokenIDs == nil {
		p.ProofTokenIDs = []string{}
	}
	row := d.pool.QueryRow(ctx, `
		INSERT INTO device_pairings (id, workspace_id, code, poll_secret_hash, hostname, os, arch,
			requested_name, kind, status, expires_at, created_at, updated_at, proof_token_ids, daemon_version)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, NOW(), NOW(), $12, $13)
		RETURNING `+pairingColumns,
		p.ID, p.WorkspaceID, p.Code, p.PollSecretHash, p.Hostname, p.OS, p.Arch, p.RequestedName, p.Kind, p.Status, p.ExpiresAt.UTC(),
		p.ProofTokenIDs, p.DaemonVersion)
	out, err := scanPairing(row)
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" {
			return DevicePairing{}, ErrPairingCodeTaken
		}
		return DevicePairing{}, fmt.Errorf("create device pairing: %w", err)
	}
	return out, nil
}

// GetDevicePairing returns a pairing by id.
func (d *DB) GetDevicePairing(ctx context.Context, id string) (DevicePairing, error) {
	return scanPairing(d.pool.QueryRow(ctx, `SELECT `+pairingColumns+` FROM device_pairings WHERE id = $1`, id))
}

// GetDevicePairingByCode returns a pairing by its code (case-insensitive, dash optional).
func (d *DB) GetDevicePairingByCode(ctx context.Context, workspaceID, code string) (DevicePairing, error) {
	if workspaceID == "" {
		workspaceID = DefaultWorkspaceID
	}
	norm := strings.ToUpper(strings.ReplaceAll(strings.TrimSpace(code), "-", ""))
	return scanPairing(d.pool.QueryRow(ctx, `
		SELECT `+pairingColumns+` FROM device_pairings
		WHERE workspace_id = $1 AND REPLACE(code, '-', '') = $2`, workspaceID, norm))
}

// FindDevicePairingByCode returns a pairing by its code in any workspace (codes are unique
// across the table). Callers decide whether the caller may act on it.
func (d *DB) FindDevicePairingByCode(ctx context.Context, code string) (DevicePairing, error) {
	norm := strings.ToUpper(strings.ReplaceAll(strings.TrimSpace(code), "-", ""))
	if norm == "" {
		return DevicePairing{}, ErrNotFound
	}
	return scanPairing(d.pool.QueryRow(ctx, `
		SELECT `+pairingColumns+` FROM device_pairings
		WHERE REPLACE(code, '-', '') = $1`, norm))
}

// ExpireDevicePairings marks pending pairings past expires_at as expired and returns them.
func (d *DB) ExpireDevicePairings(ctx context.Context, now time.Time) ([]DevicePairing, error) {
	rows, err := d.pool.Query(ctx, `
		UPDATE device_pairings SET status = 'expired', updated_at = NOW()
		WHERE status = 'pending' AND expires_at <= $1
		RETURNING `+pairingColumns, now.UTC())
	if err != nil {
		return nil, fmt.Errorf("expire device pairings: %w", err)
	}
	return collectPairings(rows)
}

// ListPendingDevicePairings returns unexpired pending pairings, newest first.
func (d *DB) ListPendingDevicePairings(ctx context.Context, workspaceID string, now time.Time) ([]DevicePairing, error) {
	if workspaceID == "" {
		workspaceID = DefaultWorkspaceID
	}
	rows, err := d.pool.Query(ctx, `
		SELECT `+pairingColumns+` FROM device_pairings
		WHERE workspace_id = $1 AND status = 'pending' AND expires_at > $2
		ORDER BY created_at DESC, id`, workspaceID, now.UTC())
	if err != nil {
		return nil, fmt.Errorf("list device pairings: %w", err)
	}
	return collectPairings(rows)
}

func collectPairings(rows pgx.Rows) ([]DevicePairing, error) {
	defer rows.Close()
	out := make([]DevicePairing, 0)
	for rows.Next() {
		p, err := scanPairing(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

const decidePairingSQL = `
		UPDATE device_pairings SET status = $2, node_id = $3, approved_by = $4, updated_at = NOW(),
			workspace_id = COALESCE(NULLIF($6, ''), workspace_id)
		WHERE id = $1 AND status = 'pending' AND expires_at > $5
		RETURNING ` + pairingColumns

// DecideDevicePairing moves a pending, unexpired pairing to approved (with nodeID) or
// rejected. Anything else returns ErrPairingNotPending (or ErrNotFound). workspaceID, when
// set, moves the pairing into the workspace the device was approved into (a keyless pairing
// starts in the server's own workspace), so a token re-minted at claim time is for it.
func (d *DB) DecideDevicePairing(ctx context.Context, id, status, nodeID, decidedBy, workspaceID string, now time.Time) (DevicePairing, error) {
	if status != PairingApproved && status != PairingRejected {
		return DevicePairing{}, fmt.Errorf("invalid pairing decision %q", status)
	}
	row := d.pool.QueryRow(ctx, decidePairingSQL, id, status, nodeID, decidedBy, now.UTC(), strings.TrimSpace(workspaceID))
	p, err := scanPairing(row)
	if errors.Is(err, ErrNotFound) {
		if _, getErr := d.GetDevicePairing(ctx, id); getErr != nil {
			return DevicePairing{}, getErr
		}
		return DevicePairing{}, ErrPairingNotPending
	}
	return p, err
}

// ClaimDevicePairing moves an approved pairing to claimed exactly once. ok is false when it
// was not in the approved state (already claimed, or another poll won).
func (d *DB) ClaimDevicePairing(ctx context.Context, id string) (DevicePairing, bool, error) {
	row := d.pool.QueryRow(ctx, `
		UPDATE device_pairings SET status = 'claimed', updated_at = NOW()
		WHERE id = $1 AND status = 'approved'
		RETURNING `+pairingColumns, id)
	p, err := scanPairing(row)
	if errors.Is(err, ErrNotFound) {
		return DevicePairing{}, false, nil
	}
	if err != nil {
		return DevicePairing{}, false, err
	}
	return p, true, nil
}

// PairedDeviceRow is a node registered through pairing (nodes.kind device|pool).
type PairedDeviceRow struct {
	NodeID         string
	WorkspaceID    string
	Name           string
	Hostname       string
	OS             string
	Arch           string
	Kind           string
	Access         string
	SharingVersion int64
	MemberUserIDs  []string
	OwnerUserID    string
	Status         string
	LastSeenAt     time.Time
	CreatedAt      time.Time
	RevokedAt      *time.Time
	// Desktop: added by the desktop app's sign-in (has an enrollment fingerprint), so the
	// desktop app is what keeps it online (TON-143).
	Desktop bool
	// Version is the daemon version it last connected with (TON-198).
	Version string
	// PairedDaemonVersion is the daemon version the device was added with (TON-367): "" for one
	// too old to prove it is a computer that was here before, nil when it wasn't recorded.
	PairedDaemonVersion *string
}

const pairedDeviceColumns = `id, workspace_id, name, hostname, os, arch, kind, ` + deviceAccessSQL + `, owner_user_id, status,
	last_seen_at, created_at, revoked_at, (fingerprint <> ''), version, sharing_version,
 CASE WHEN selected_members THEN ARRAY(SELECT m.user_id FROM node_members m
 WHERE m.node_id=nodes.id AND m.workspace_id=nodes.workspace_id ORDER BY m.user_id) END, paired_daemon_version`

func scanPairedDevice(row pgx.Row) (PairedDeviceRow, error) {
	var n PairedDeviceRow
	err := row.Scan(&n.NodeID, &n.WorkspaceID, &n.Name, &n.Hostname, &n.OS, &n.Arch, &n.Kind, &n.Access,
		&n.OwnerUserID, &n.Status, &n.LastSeenAt, &n.CreatedAt, &n.RevokedAt, &n.Desktop, &n.Version, &n.SharingVersion, &n.MemberUserIDs, &n.PairedDaemonVersion)
	if err != nil {
		return PairedDeviceRow{}, mapNotFound(err)
	}
	n.LastSeenAt, n.CreatedAt = n.LastSeenAt.UTC(), n.CreatedAt.UTC()
	if n.RevokedAt != nil {
		utc := n.RevokedAt.UTC()
		n.RevokedAt = &utc
	}
	return n, nil
}

// CreatePairedDevice registers the node row for an approved pairing (offline until the
// daemon connects). An existing row with that id is re-pointed at the pairing and un-revoked.
func (d *DB) CreatePairedDevice(ctx context.Context, n PairedDeviceRow) (PairedDeviceRow, error) {
	if n.WorkspaceID == "" {
		n.WorkspaceID = DefaultWorkspaceID
	}
	if n.Access == "" {
		n.Access = "personal"
	}
	tx, err := d.pool.Begin(ctx)
	if err != nil {
		return PairedDeviceRow{}, err
	}
	defer tx.Rollback(ctx)
	dev, err := insertPairedDevice(ctx, tx, n)
	if err != nil {
		return PairedDeviceRow{}, err
	}
	return dev, tx.Commit(ctx)
}

// ApproveDevicePairing makes approval, the node and its invitations visible in
// one commit. A concurrent daemon poll cannot claim a half-created device.
func (d *DB) ApproveDevicePairing(ctx context.Context, id string, now time.Time, n PairedDeviceRow) (DevicePairing, PairedDeviceRow, error) {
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
	return p, dev, tx.Commit(ctx)
}

func insertPairedDevice(ctx context.Context, tx pgx.Tx, n PairedDeviceRow) (PairedDeviceRow, error) {
	caps := `["local","ssh","docker","magpie","worktrees"]`
	row := tx.QueryRow(ctx, `
		INSERT INTO nodes (id, workspace_id, name, hostname, os, arch, embedded, status, version,
			capabilities, kind, owner_user_id, access, selected_members, paired_daemon_version, revoked_at, last_seen_at, created_at, updated_at)
		VALUES ($1, $2, $3, $4, $5, $6, FALSE, 'offline', '', $7::jsonb, $8, $9, $10, $11, $12, NULL, NOW(), NOW(), NOW())
		ON CONFLICT (id) DO UPDATE SET
			name = EXCLUDED.name, hostname = EXCLUDED.hostname, os = EXCLUDED.os, arch = EXCLUDED.arch,
			kind = EXCLUDED.kind, owner_user_id = EXCLUDED.owner_user_id, access = EXCLUDED.access, selected_members = EXCLUDED.selected_members, sharing_version = nodes.sharing_version + 1,
			revoked_at = NULL, updated_at = NOW()
		RETURNING `+pairedDeviceColumns,
		n.NodeID, n.WorkspaceID, n.Name, n.Hostname, n.OS, n.Arch, caps, n.Kind, n.OwnerUserID, legacyDeviceAccess(n.Access), n.Access == DeviceSelected, n.PairedDaemonVersion)
	out, err := scanPairedDevice(row)
	if err != nil {
		return PairedDeviceRow{}, fmt.Errorf("create paired device: %w", err)
	}
	if err = replaceDeviceMembers(ctx, tx, n.NodeID, n.WorkspaceID, n.OwnerUserID, n.MemberUserIDs); err != nil {
		return PairedDeviceRow{}, err
	}
	out.MemberUserIDs = n.MemberUserIDs
	return out, nil
}

// ListPairedDevices returns device and pool nodes (revoked ones last), oldest first.
func (d *DB) ListPairedDevices(ctx context.Context, workspaceID string, includeRevoked bool) ([]PairedDeviceRow, error) {
	if workspaceID == "" {
		workspaceID = DefaultWorkspaceID
	}
	rows, err := d.pool.Query(ctx, `
		SELECT `+pairedDeviceColumns+` FROM nodes
		WHERE workspace_id = $1 AND kind IN ('device', 'pool', 'ssh') AND ($2 OR revoked_at IS NULL)
		ORDER BY (revoked_at IS NOT NULL), created_at ASC, id`, workspaceID, includeRevoked)
	if err != nil {
		return nil, fmt.Errorf("list paired devices: %w", err)
	}
	defer rows.Close()
	out := make([]PairedDeviceRow, 0)
	for rows.Next() {
		n, err := scanPairedDevice(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, n)
	}
	return out, rows.Err()
}

// GetPairedDevice returns one device/pool node.
func (d *DB) GetPairedDevice(ctx context.Context, nodeID string) (PairedDeviceRow, error) {
	return scanPairedDevice(d.pool.QueryRow(ctx, `
		SELECT `+pairedDeviceColumns+` FROM nodes WHERE id = $1 AND kind IN ('device', 'pool', 'ssh')`, nodeID))
}

// UpdatePairedDevice changes a device's name and/or access ("" keeps the current value).
func (d *DB) UpdatePairedDevice(ctx context.Context, nodeID, name, access string) (PairedDeviceRow, error) {
	before, err := d.GetPairedDevice(ctx, nodeID)
	if err != nil {
		return PairedDeviceRow{}, err
	}
	return d.ConfigureDevice(ctx, before, "", name, access, nil)
}

// RevokePairedDevice marks a device revoked and offline (idempotent; keeps the first revoked_at).
func (d *DB) RevokePairedDevice(ctx context.Context, nodeID string) (PairedDeviceRow, error) {
	return scanPairedDevice(d.pool.QueryRow(ctx, `
		UPDATE nodes SET revoked_at = COALESCE(revoked_at, NOW()), status = 'offline', updated_at = NOW()
		WHERE id = $1 AND kind IN ('device', 'pool')
		RETURNING `+pairedDeviceColumns, nodeID))
}

// EnrollDesktopDevice idempotently registers or reuses a signed-in user's Desktop device node
// keyed by (workspace_id, owner_user_id, fingerprint). Returns the node row (always kind='device',
// access='personal' on fresh enrollment; keeps existing node id on re-enroll).
func (d *DB) EnrollDesktopDevice(ctx context.Context, workspaceID, ownerUserID, fingerprint, nodeID, name, hostname, osName, arch string) (PairedDeviceRow, error) {
	if workspaceID == "" || ownerUserID == "" || strings.TrimSpace(fingerprint) == "" {
		return PairedDeviceRow{}, fmt.Errorf("enroll desktop device requires workspace, owner, and fingerprint")
	}
	// Check if an unrevoked node with this fingerprint already exists for this user + workspace.
	existing, err := scanPairedDevice(d.pool.QueryRow(ctx, `
		SELECT `+pairedDeviceColumns+`
		FROM nodes
		WHERE workspace_id = $1 AND owner_user_id = $2 AND fingerprint = $3 AND revoked_at IS NULL
		LIMIT 1
	`, workspaceID, ownerUserID, fingerprint))
	if err == nil {
		// Re-enrollment must not rename or otherwise reconfigure a device
		// promoted to workspace scope. Authorization is checked before token rotation.
		if existing.Access != "personal" {
			return existing, nil
		}
		updated, upErr := scanPairedDevice(d.pool.QueryRow(ctx, `
			UPDATE nodes SET
				name = COALESCE(NULLIF(name, ''), $2),
				hostname = COALESCE(NULLIF($3, ''), hostname),
				os = COALESCE(NULLIF($4, ''), os),
				arch = COALESCE(NULLIF($5, ''), arch),
				updated_at = NOW()
			WHERE id = $1
			RETURNING `+pairedDeviceColumns, existing.NodeID, name, hostname, osName, arch))
		if upErr != nil {
			return existing, nil
		}
		return updated, nil
	}
	if !errors.Is(err, ErrNotFound) {
		return PairedDeviceRow{}, err
	}

	caps := `["local","ssh","docker","magpie","worktrees"]`
	row := d.pool.QueryRow(ctx, `
		INSERT INTO nodes (id, workspace_id, name, hostname, os, arch, embedded, status, version,
			capabilities, kind, owner_user_id, access, fingerprint, revoked_at, last_seen_at, created_at, updated_at)
		VALUES ($1, $2, $3, $4, $5, $6, FALSE, 'offline', '', $7::jsonb, 'device', $8, 'personal', $9, NULL, NOW(), NOW(), NOW())
		RETURNING `+pairedDeviceColumns,
		nodeID, workspaceID, name, hostname, osName, arch, caps, ownerUserID, fingerprint)
	out, err := scanPairedDevice(row)
	if err != nil {
		return PairedDeviceRow{}, fmt.Errorf("enroll desktop device: %w", err)
	}
	return out, nil
}

// NodeKinds returns nodes.kind for the given ids (missing ids are absent from the map).
func (d *DB) NodeKinds(ctx context.Context, ids []string) (map[string]string, error) {
	out := map[string]string{}
	if len(ids) == 0 {
		return out, nil
	}
	rows, err := d.pool.Query(ctx, `SELECT id, kind FROM nodes WHERE id = ANY($1)`, ids)
	if err != nil {
		return nil, fmt.Errorf("node kinds: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var id, kind string
		if err := rows.Scan(&id, &kind); err != nil {
			return nil, err
		}
		out[id] = kind
	}
	return out, rows.Err()
}

// DeviceTargetID is the execution target of a paired or enrolled device (kind device).
func DeviceTargetID(nodeID string) string { return "tgt-" + nodeID }

// EnsureDeviceTarget creates (or re-points and renames) the local execution target of a
// device node so threads and projects can run on it. Pool nodes get none.
func (d *DB) EnsureDeviceTarget(ctx context.Context, n PairedDeviceRow) (protocol.ExecutionTarget, error) {
	if n.Kind != "device" {
		return protocol.ExecutionTarget{}, fmt.Errorf("ensure device target: %s is a %s node", n.NodeID, n.Kind)
	}
	if _, err := d.pool.Exec(ctx, `
		INSERT INTO execution_targets (id, workspace_id, node_id, name, kind, status, default_cwd,
			harnesses, env, error, is_default, created_at, updated_at)
		VALUES ($1, $2, $3, $4, 'local', 'unknown', '', '[]'::jsonb, '{}'::jsonb, '', FALSE, NOW(), NOW())
		ON CONFLICT (id) DO UPDATE SET
			workspace_id = EXCLUDED.workspace_id, node_id = EXCLUDED.node_id, name = EXCLUDED.name,
			updated_at = NOW()`,
		DeviceTargetID(n.NodeID), n.WorkspaceID, n.NodeID, n.Name); err != nil {
		return protocol.ExecutionTarget{}, fmt.Errorf("ensure device target: %w", err)
	}
	return d.GetTarget(ctx, DeviceTargetID(n.NodeID))
}

// RenameDeviceTarget keeps a device target's name in step with its device (no-op when absent).
func (d *DB) RenameDeviceTarget(ctx context.Context, nodeID, name string) error {
	if strings.TrimSpace(name) == "" {
		return nil
	}
	_, err := d.pool.Exec(ctx, `UPDATE execution_targets SET name = $2, updated_at = NOW() WHERE id = $1`,
		DeviceTargetID(nodeID), name)
	return err
}
