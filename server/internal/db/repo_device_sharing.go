package db

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
)

const DeviceSelected = "selected"
const deviceAccessSQL = "CASE WHEN selected_members THEN 'selected' ELSE access END"

func legacyDeviceAccess(access string) string {
	if access == DeviceSelected {
		return "personal"
	}
	return access
}

// Authorize the live membership, not a role cached in a token or the device's
// creator. The same predicate scopes individual uses and WS fan-out.
const deviceAudience = `
 FROM nodes n JOIN workspace_members w ON w.workspace_id=n.workspace_id
 WHERE n.id=$1 AND n.workspace_id=$2 AND (
   (n.selected_members AND (w.role IN ('admin','owner') OR EXISTS (
     SELECT FROM node_members m WHERE m.node_id=n.id AND m.workspace_id=w.workspace_id AND m.user_id=w.user_id
   ))) OR
   (NOT n.selected_members AND (n.access='shared' OR n.kind='pool' OR n.owner_user_id=w.user_id))
 )`

// DeviceAllowsChecked checks whether userID is currently authorized to access nodeID in
// workspaceID, surfacing database errors distinctly from a false authorization result.
func (d *DB) DeviceAllowsChecked(ctx context.Context, nodeID, workspaceID, userID string) (bool, error) {
	var allowed bool
	err := d.pool.QueryRow(ctx, "SELECT EXISTS (SELECT 1 "+deviceAudience+" AND w.user_id=$3 AND n.revoked_at IS NULL)", nodeID, workspaceID, userID).Scan(&allowed)
	if err != nil {
		return false, err
	}
	return allowed, nil
}

func (d *DB) DeviceAllows(ctx context.Context, nodeID, workspaceID, userID string) bool {
	allowed, err := d.DeviceAllowsChecked(ctx, nodeID, workspaceID, userID)
	return err == nil && allowed
}

func (d *DB) DeviceAudience(ctx context.Context, nodeID, workspaceID string) ([]string, error) {
	rows, err := d.pool.Query(ctx, "SELECT w.user_id "+deviceAudience, nodeID, workspaceID)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[string])
}

var ErrDeviceSharingConflict = errors.New("device sharing changed, refresh and review the current access list")

var ErrDeviceMembers = errors.New("choose current workspace members only, without duplicates")

func (d *DB) ValidateDeviceMembers(ctx context.Context, workspaceID string, ids []string) error {
	if len(ids) == 0 {
		return nil
	}
	var count int
	if err := d.pool.QueryRow(ctx, "SELECT count(*) FROM workspace_members WHERE workspace_id=$1 AND user_id=ANY($2)", workspaceID, ids).Scan(&count); err != nil {
		return err
	}
	if count != len(ids) {
		return ErrDeviceMembers
	}
	return nil
}

// A concurrent member removal either wins before INSERT or cascades after it.
// Never commit a partial invitation list, even when creation is via setup key.
func replaceDeviceMembers(ctx context.Context, tx pgx.Tx, nodeID, workspaceID, actor string, ids []string) error {
	if _, err := tx.Exec(ctx, "DELETE FROM node_members WHERE node_id=$1", nodeID); err != nil {
		return err
	}
	if len(ids) == 0 {
		return nil
	}
	ct, err := tx.Exec(ctx, `INSERT INTO node_members(node_id,workspace_id,user_id,added_by_user_id)
 SELECT $1,workspace_id,user_id,NULLIF($3,'') FROM workspace_members
 WHERE workspace_id=$2 AND user_id=ANY($4)`, nodeID, workspaceID, actor, ids)
	if err != nil {
		return err
	}
	if ct.RowsAffected() != int64(len(ids)) {
		return ErrDeviceMembers
	}
	return nil
}

// ConfigureDevice compares the scope checked by the handler under the UPDATE
// lock. An admin editing a stale workspace row cannot change a now-private one.
func (d *DB) ConfigureDevice(ctx context.Context, before PairedDeviceRow, actor, name, access string, ids []string) (PairedDeviceRow, error) {
	tx, err := d.pool.Begin(ctx)
	if err != nil {
		return PairedDeviceRow{}, err
	}
	defer tx.Rollback(ctx)
	n, err := scanPairedDevice(tx.QueryRow(ctx, `UPDATE nodes SET
 name=COALESCE(NULLIF($2,''),name), access=COALESCE(NULLIF($3,''),access),
 selected_members=CASE WHEN $3='' THEN selected_members ELSE $4 END,
 sharing_version=sharing_version + CASE WHEN $3='' THEN 0 ELSE 1 END, updated_at=NOW()
 WHERE id=$1 AND workspace_id=$5 AND owner_user_id=$6 AND `+deviceAccessSQL+`=$7 AND revoked_at IS NULL
 AND ($3='' OR sharing_version=$8)
 RETURNING `+pairedDeviceColumns, before.NodeID, name, legacyDeviceAccess(access), access == DeviceSelected, before.WorkspaceID, before.OwnerUserID, before.Access, before.SharingVersion))
	if access != "" && errors.Is(err, ErrNotFound) {
		return PairedDeviceRow{}, ErrDeviceSharingConflict
	}
	if err != nil {
		return PairedDeviceRow{}, err
	}
	if access != "" {
		if err = replaceDeviceMembers(ctx, tx, n.NodeID, n.WorkspaceID, actor, ids); err != nil {
			return PairedDeviceRow{}, err
		}
		n.MemberUserIDs = ids
	}
	return n, tx.Commit(ctx)
}
