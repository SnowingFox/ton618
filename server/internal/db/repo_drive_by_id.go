package db

import (
	"context"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// GetDriveEntryByID loads a file or folder of one captain's Drive by its id, which a move keeps.
func (d *DB) GetDriveEntryByID(ctx context.Context, captainID, id string) (protocol.DriveEntry, error) {
	return scanDriveEntry(d.pool.QueryRow(ctx, `SELECT `+driveEntryColumns+` FROM drive_entries WHERE captain_id = $1 AND id = $2`, captainID, id))
}
