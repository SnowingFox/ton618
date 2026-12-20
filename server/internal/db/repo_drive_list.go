package db

import (
	"context"
	"fmt"
	"strings"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

const (
	// MaxDriveListEntries caps rows returned by ListDriveEntries (including recursive listings
	// and callers that omit limit or pass an oversized limit) so a single query cannot return
	// unbounded rows (TON-304).
	MaxDriveListEntries = 1000
	// MaxDriveRecentFiles caps rows returned by ListRecentDriveFiles.
	MaxDriveRecentFiles = 100
	// MaxDriveListVersions caps rows returned by ListDriveVersions, newest first (TON-304).
	MaxDriveListVersions = 200
)

// ListDriveEntries lists entries in a folder (or recursively under parentPath), optionally filtered by query.
// Folder entries include their direct child count in ItemCount so the UI can show compact folder rows.
func (d *DB) ListDriveEntries(ctx context.Context, captainID, parentPath string, recursive bool, query string, limit int) ([]protocol.DriveEntry, error) {
	if limit <= 0 || limit > MaxDriveListEntries {
		limit = MaxDriveListEntries
	}
	var (
		clauses = []string{"captain_id = $1"}
		args    = []any{captainID}
		argIdx  = 2
	)
	if recursive {
		if parentPath != "" {
			clauses = append(clauses, fmt.Sprintf("(parent_path = $%d OR path LIKE $%d ESCAPE '\\')", argIdx, argIdx+1))
			args = append(args, parentPath, escapeLikePrefix(parentPath)+"/%")
			argIdx += 2
		}
	} else {
		clauses = append(clauses, fmt.Sprintf("parent_path = $%d", argIdx))
		args = append(args, parentPath)
		argIdx++
	}
	if q := strings.TrimSpace(query); q != "" {
		pat := "%" + escapeLikePrefix(q) + "%"
		clauses = append(clauses, fmt.Sprintf("(name ILIKE $%d ESCAPE '\\' OR path ILIKE $%d ESCAPE '\\')", argIdx, argIdx))
		args = append(args, pat)
		argIdx++
	}
	sql := `SELECT ` + driveEntryColumns + ` FROM drive_entries WHERE ` + strings.Join(clauses, " AND ") +
		` ORDER BY CASE WHEN kind = 'folder' THEN 0 ELSE 1 END, path ASC` +
		fmt.Sprintf(" LIMIT $%d", argIdx)
	args = append(args, limit)
	rows, err := d.pool.Query(ctx, sql, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]protocol.DriveEntry, 0)
	var folderPaths []string
	for rows.Next() {
		e, err := scanDriveEntry(rows)
		if err != nil {
			return nil, err
		}
		if e.Kind == protocol.DriveEntryKindFolder {
			folderPaths = append(folderPaths, e.Path)
		}
		out = append(out, e)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if len(folderPaths) > 0 {
		counts, err := d.countDriveDirectChildren(ctx, captainID, folderPaths)
		if err != nil {
			return nil, err
		}
		for i := range out {
			if out[i].Kind == protocol.DriveEntryKindFolder {
				c := counts[out[i].Path]
				out[i].ItemCount = &c
			}
		}
	}
	return out, nil
}

func (d *DB) countDriveDirectChildren(ctx context.Context, captainID string, folderPaths []string) (map[string]int, error) {
	rows, err := d.pool.Query(ctx,
		`SELECT parent_path, COUNT(*)::int FROM drive_entries WHERE captain_id = $1 AND parent_path = ANY($2) GROUP BY parent_path`,
		captainID, folderPaths)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	counts := make(map[string]int, len(folderPaths))
	for rows.Next() {
		var p string
		var n int
		if err := rows.Scan(&p, &n); err != nil {
			return nil, err
		}
		counts[p] = n
	}
	return counts, rows.Err()
}

// ListRecentDriveFiles returns the most recently updated files in a captain's Drive.
func (d *DB) ListRecentDriveFiles(ctx context.Context, captainID string, limit int) ([]protocol.DriveEntry, error) {
	if limit <= 0 {
		limit = 8
	}
	if limit > MaxDriveRecentFiles {
		limit = MaxDriveRecentFiles
	}
	rows, err := d.pool.Query(ctx,
		`SELECT `+driveEntryColumns+` FROM drive_entries WHERE captain_id = $1 AND kind = 'file' ORDER BY updated_at DESC, path ASC LIMIT $2`,
		captainID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]protocol.DriveEntry, 0, limit)
	for rows.Next() {
		e, err := scanDriveEntry(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

// ListDriveVersions returns up to MaxDriveListVersions versions of a Drive file, newest first.
func (d *DB) ListDriveVersions(ctx context.Context, captainID, p string) ([]protocol.DriveEntryVersion, error) {
	entry, err := d.GetDriveEntryByPath(ctx, captainID, p)
	if err != nil {
		return nil, err
	}
	rows, err := d.pool.Query(ctx,
		`SELECT `+driveVersionColumns+` FROM drive_entry_versions WHERE entry_id = $1 ORDER BY version DESC LIMIT $2`,
		entry.ID, MaxDriveListVersions)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]protocol.DriveEntryVersion, 0)
	for rows.Next() {
		v, err := scanDriveVersion(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}
