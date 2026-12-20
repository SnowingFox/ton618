package db

import (
	"context"
	"errors"
	"fmt"
	"path"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

var (
	// ErrDrivePathConflict is returned when a file collides with a folder or an ancestor is a file.
	ErrDrivePathConflict = errors.New("drive path conflict")
	// ErrDriveDirNotEmpty is returned when deleting a non-empty folder without recursive=true.
	ErrDriveDirNotEmpty = errors.New("drive folder is not empty")
	// ErrDriveAlreadyExists is returned when moving onto an existing path without overwrite=true.
	ErrDriveAlreadyExists = errors.New("destination path already exists")
	// ErrDriveQuotaExceeded is returned when an upload would exceed the workspace's Drive quota.
	ErrDriveQuotaExceeded = errors.New("workspace Drive storage quota exceeded")
	// ErrDriveInvalidPath is returned when a Drive path (including a moved folder's descendant) violates path rules.
	ErrDriveInvalidPath = errors.New("invalid drive path")
)

const (
	driveMaxPathBytes    = 512
	driveMaxSegmentBytes = 255
)

// validateDrivePath enforces canonical Drive path rules (max 512 bytes, segment <= 255 bytes,
// no dot segments, NUL, backslash, or control characters). Used inside DB transactions such as
// MoveDriveEntry so rewritten descendant paths can never become unreachable.
func validateDrivePath(p string) error {
	if p == "" {
		return fmt.Errorf("%w: path is required", ErrDriveInvalidPath)
	}
	if len(p) > driveMaxPathBytes {
		return fmt.Errorf("%w: path %q exceeds %d bytes", ErrDriveInvalidPath, p, driveMaxPathBytes)
	}
	if strings.ContainsRune(p, '\x00') || strings.ContainsRune(p, '\\') {
		return fmt.Errorf("%w: path contains forbidden character", ErrDriveInvalidPath)
	}
	for _, r := range p {
		if r < 0x20 || r == 0x7f {
			return fmt.Errorf("%w: path contains control character", ErrDriveInvalidPath)
		}
	}
	if strings.HasPrefix(p, "/") || strings.HasSuffix(p, "/") {
		return fmt.Errorf("%w: path must be canonical", ErrDriveInvalidPath)
	}
	for _, seg := range strings.Split(p, "/") {
		if seg == "" || seg == "." || seg == ".." || strings.TrimSpace(seg) != seg {
			return fmt.Errorf("%w: invalid segment %q", ErrDriveInvalidPath, seg)
		}
		if len(seg) > driveMaxSegmentBytes {
			return fmt.Errorf("%w: segment %q exceeds %d bytes", ErrDriveInvalidPath, seg, driveMaxSegmentBytes)
		}
	}
	return nil
}

// DriveAuthor is server-derived provenance for a Drive write.
type DriveAuthor struct {
	Kind     string // "user" | "agent" | "system"
	ID       string
	Name     string
	ThreadID string
}

// DrivePutParams describes a file write to Postgres after bytes are stored in the storage provider.
type DrivePutParams struct {
	WorkspaceID string
	Scope       protocol.DriveScope
	CaptainID   string
	Path        string
	SHA256      string
	BlobKey     string
	SizeBytes   int64
	MimeType    string
	Author      DriveAuthor
	Note        string
	// WorkspaceQuotaBytes, when > 0, enforces the deduplicated workspace Drive quota atomically
	// inside the upsert transaction under a per-workspace advisory lock.
	WorkspaceQuotaBytes int64
	// EnsureBlob, when non-nil, runs inside the upsert transaction while holding the shared
	// per-blob-key PostgreSQL advisory lock (`lockBlobKeyTx`), serializing deduplicated blob
	// writes + metadata commit against cross-replica orphan deletion.
	EnsureBlob func(ctx context.Context) error
}

// DriveFolderParams describes a folder creation in Postgres.
type DriveFolderParams struct {
	WorkspaceID string
	Scope       protocol.DriveScope
	CaptainID   string
	Path        string
	Author      DriveAuthor
}

// DriveStats summarizes a captain's active Drive entries.
type DriveStats struct {
	FileCount   int
	FolderCount int
	UsedBytes   int64
}

func driveParentAndName(p string) (parent, name string) {
	p = strings.Trim(p, "/")
	if p == "" {
		return "", ""
	}
	idx := strings.LastIndexByte(p, '/')
	if idx < 0 {
		return "", p
	}
	return p[:idx], p[idx+1:]
}

func driveAncestors(p string) []string {
	parts := strings.Split(strings.Trim(p, "/"), "/")
	if len(parts) <= 1 {
		return nil
	}
	out := make([]string, 0, len(parts)-1)
	for i := 1; i < len(parts); i++ {
		out = append(out, strings.Join(parts[:i], "/"))
	}
	return out
}

func escapeLikePrefix(s string) string {
	r := strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)
	return r.Replace(s)
}

func scanDriveEntry(row pgx.Row) (protocol.DriveEntry, error) {
	var (
		out       protocol.DriveEntry
		scope     string
		kind      string
		createdAt time.Time
		updatedAt time.Time
	)
	err := row.Scan(
		&out.ID,
		&out.WorkspaceID,
		&scope,
		&out.CaptainID,
		&out.Path,
		&out.ParentPath,
		&out.Name,
		&kind,
		&out.SHA256,
		&out.BlobKey,
		&out.SizeBytes,
		&out.MimeType,
		&out.Version,
		&out.AuthorKind,
		&out.AuthorID,
		&out.AuthorName,
		&out.ThreadID,
		&createdAt,
		&updatedAt,
	)
	if err != nil {
		return protocol.DriveEntry{}, mapNotFound(err)
	}
	out.Scope = protocol.DriveScope(scope)
	out.Kind = protocol.DriveEntryKind(kind)
	out.CreatedAt = createdAt.UTC().Format(time.RFC3339Nano)
	out.UpdatedAt = updatedAt.UTC().Format(time.RFC3339Nano)
	return out, nil
}

func scanDriveVersion(row pgx.Row) (protocol.DriveEntryVersion, error) {
	var (
		out       protocol.DriveEntryVersion
		createdAt time.Time
	)
	err := row.Scan(
		&out.ID,
		&out.EntryID,
		&out.WorkspaceID,
		&out.CaptainID,
		&out.Version,
		&out.SHA256,
		&out.BlobKey,
		&out.SizeBytes,
		&out.MimeType,
		&out.AuthorKind,
		&out.AuthorID,
		&out.AuthorName,
		&out.ThreadID,
		&out.Note,
		&createdAt,
	)
	if err != nil {
		return protocol.DriveEntryVersion{}, mapNotFound(err)
	}
	out.CreatedAt = createdAt.UTC().Format(time.RFC3339Nano)
	return out, nil
}

const driveEntryColumns = `
	id, workspace_id, scope, captain_id, path, parent_path, name, kind,
	sha256, blob_key, size_bytes, mime_type, version,
	author_kind, author_id, author_name, thread_id, created_at, updated_at
`

const driveVersionColumns = `
	id, entry_id, workspace_id, captain_id, version,
	sha256, blob_key, size_bytes, mime_type,
	author_kind, author_id, author_name, thread_id, note, created_at
`

// GetWorkspaceDriveQuota returns the optional per-workspace Drive quota override (nil = server default).
func (d *DB) GetWorkspaceDriveQuota(ctx context.Context, workspaceID string) (*int64, error) {
	var quota *int64
	err := d.pool.QueryRow(ctx, `SELECT drive_quota_bytes FROM workspaces WHERE id = $1`, workspaceID).Scan(&quota)
	if err != nil {
		return nil, mapNotFound(err)
	}
	return quota, nil
}

// SetWorkspaceDriveQuota sets or clears (nil) a workspace's Drive quota override.
func (d *DB) SetWorkspaceDriveQuota(ctx context.Context, workspaceID string, quotaBytes *int64) error {
	tag, err := d.pool.Exec(ctx, `UPDATE workspaces SET drive_quota_bytes = $2 WHERE id = $1`, workspaceID, quotaBytes)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// WorkspaceDriveUsedBytes returns deduplicated blob bytes stored across all Drive file versions in workspaceID.
func (d *DB) WorkspaceDriveUsedBytes(ctx context.Context, workspaceID string) (int64, error) {
	var total int64
	err := d.pool.QueryRow(ctx, `
		SELECT COALESCE(SUM(size_bytes), 0)
		FROM (
			SELECT DISTINCT ON (sha256) sha256, size_bytes
			FROM drive_entry_versions
			WHERE workspace_id = $1 AND sha256 <> ''
			ORDER BY sha256, size_bytes DESC
		) dedup
	`, workspaceID).Scan(&total)
	return total, err
}

// WorkspaceHasDriveSHA256 reports whether workspaceID already holds a version with sha256 (for quota dedupe).
func (d *DB) WorkspaceHasDriveSHA256(ctx context.Context, workspaceID, sha256Hex string) (bool, error) {
	var exists bool
	err := d.pool.QueryRow(ctx, `
		SELECT EXISTS(
			SELECT 1 FROM drive_entry_versions WHERE workspace_id = $1 AND sha256 = $2
		)
	`, workspaceID, sha256Hex).Scan(&exists)
	return exists, err
}

// CaptainDriveStats returns file count, folder count, and active file size sum for a captain's Drive.
func (d *DB) CaptainDriveStats(ctx context.Context, captainID string) (DriveStats, error) {
	var st DriveStats
	err := d.pool.QueryRow(ctx, `
		SELECT
			COALESCE(COUNT(*) FILTER (WHERE kind = 'file'), 0),
			COALESCE(COUNT(*) FILTER (WHERE kind = 'folder'), 0),
			COALESCE(SUM(size_bytes) FILTER (WHERE kind = 'file'), 0)
		FROM drive_entries
		WHERE captain_id = $1
	`, captainID).Scan(&st.FileCount, &st.FolderCount, &st.UsedBytes)
	return st, err
}

func ensureDriveAncestorsTx(
	ctx context.Context,
	tx pgx.Tx,
	workspaceID string,
	scope protocol.DriveScope,
	captainID string,
	targetPath string,
	author DriveAuthor,
	now time.Time,
) error {
	if scope == "" {
		scope = protocol.DriveScopeCaptain
	}
	if author.Kind == "" {
		author.Kind = "user"
	}
	for _, anc := range driveAncestors(targetPath) {
		var existingKind string
		err := tx.QueryRow(ctx, `SELECT kind FROM drive_entries WHERE captain_id = $1 AND path = $2 FOR UPDATE`, captainID, anc).Scan(&existingKind)
		if err == nil {
			if existingKind != string(protocol.DriveEntryKindFolder) {
				return fmt.Errorf("%w: %q is a file", ErrDrivePathConflict, anc)
			}
			continue
		}
		if !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		parent, name := driveParentAndName(anc)
		tag, err := tx.Exec(ctx, `
			INSERT INTO drive_entries (
				id, workspace_id, scope, captain_id, path, parent_path, name, kind,
				version, author_kind, author_id, author_name, thread_id, created_at, updated_at
			) VALUES ($1, $2, $3, $4, $5, $6, $7, 'folder', 1, $8, $9, $10, $11, $12, $12)
			ON CONFLICT (captain_id, path) DO NOTHING
		`, "drv-"+uuid.NewString(), workspaceID, string(scope), captainID, anc, parent, name,
			author.Kind, author.ID, author.Name, author.ThreadID, now)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			// A concurrent transaction inserted an entry at anc between SELECT and INSERT:
			// lock it and verify it is actually a folder, never a file.
			if err := tx.QueryRow(ctx, `SELECT kind FROM drive_entries WHERE captain_id = $1 AND path = $2 FOR UPDATE`, captainID, anc).Scan(&existingKind); err != nil {
				return err
			}
			if existingKind != string(protocol.DriveEntryKindFolder) {
				return fmt.Errorf("%w: %q is a file", ErrDrivePathConflict, anc)
			}
		}
	}
	return nil
}

// UpsertDriveFile creates or versions a file entry and ensures all parent folders exist.
// When the file already exists with identical sha256 and mimeType (and empty note), it is a
// no-op and returns unchanged=true without bumping the version.
func (d *DB) UpsertDriveFile(ctx context.Context, in DrivePutParams) (protocol.DriveEntry, bool, error) {
	if in.Scope == "" {
		in.Scope = protocol.DriveScopeCaptain
	}
	if in.Author.Kind == "" {
		in.Author.Kind = "user"
	}
	if in.MimeType == "" {
		in.MimeType = "application/octet-stream"
	}
	now := time.Now().UTC()
	parent, name := driveParentAndName(in.Path)

	tx, err := d.pool.Begin(ctx)
	if err != nil {
		return protocol.DriveEntry{}, false, err
	}
	defer func() { _ = tx.Rollback(context.Background()) }()

	// Acquire the shared per-blob-key advisory lock before checking/storing the blob and hold it
	// through metadata commit so concurrent orphan GC across server replicas cannot delete a blob
	// out from under a deduplicated write.
	if err := lockBlobKeyTx(ctx, tx, in.BlobKey); err != nil {
		return protocol.DriveEntry{}, false, err
	}
	if in.EnsureBlob != nil {
		if err := in.EnsureBlob(ctx); err != nil {
			return protocol.DriveEntry{}, false, err
		}
	}

	// Serialize workspace quota accounting per workspace inside the same transaction so concurrent
	// uploads cannot overshoot the workspace quota. Lock order is always: blob -> quota -> rows.
	if in.WorkspaceQuotaBytes > 0 && in.SizeBytes > 0 {
		if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext('ton618:drive_quota:' || $1))`, in.WorkspaceID); err != nil {
			return protocol.DriveEntry{}, false, fmt.Errorf("lock drive quota: %w", err)
		}
		var alreadyHeld bool
		if err := tx.QueryRow(ctx, `
			SELECT EXISTS(
				SELECT 1 FROM drive_entry_versions WHERE workspace_id = $1 AND sha256 = $2
			)
		`, in.WorkspaceID, in.SHA256).Scan(&alreadyHeld); err != nil {
			return protocol.DriveEntry{}, false, err
		}
		if !alreadyHeld {
			var used int64
			if err := tx.QueryRow(ctx, `
				SELECT COALESCE(SUM(size_bytes), 0)
				FROM (
					SELECT DISTINCT ON (sha256) sha256, size_bytes
					FROM drive_entry_versions
					WHERE workspace_id = $1 AND sha256 <> ''
					ORDER BY sha256, size_bytes DESC
				) dedup
			`, in.WorkspaceID).Scan(&used); err != nil {
				return protocol.DriveEntry{}, false, err
			}
			if used+in.SizeBytes > in.WorkspaceQuotaBytes {
				return protocol.DriveEntry{}, false, fmt.Errorf("%w: %d + %d exceeds %d bytes", ErrDriveQuotaExceeded, used, in.SizeBytes, in.WorkspaceQuotaBytes)
			}
		}
	}

	if err := ensureDriveAncestorsTx(ctx, tx, in.WorkspaceID, in.Scope, in.CaptainID, in.Path, in.Author, now); err != nil {
		return protocol.DriveEntry{}, false, err
	}

	existing, err := scanDriveEntry(tx.QueryRow(ctx,
		`SELECT `+driveEntryColumns+` FROM drive_entries WHERE captain_id = $1 AND path = $2 FOR UPDATE`,
		in.CaptainID, in.Path))
	if err != nil && !errors.Is(err, ErrNotFound) {
		return protocol.DriveEntry{}, false, err
	}

	var saved protocol.DriveEntry
	if errors.Is(err, ErrNotFound) {
		entryID := "drv-" + uuid.NewString()
		saved, err = scanDriveEntry(tx.QueryRow(ctx, `
			INSERT INTO drive_entries (
				id, workspace_id, scope, captain_id, path, parent_path, name, kind,
				sha256, blob_key, size_bytes, mime_type, version,
				author_kind, author_id, author_name, thread_id, created_at, updated_at
			) VALUES (
				$1, $2, $3, $4, $5, $6, $7, 'file',
				$8, $9, $10, $11, 1,
				$12, $13, $14, $15, $16, $16
			)
			ON CONFLICT (captain_id, path) DO NOTHING
			RETURNING `+driveEntryColumns,
			entryID, in.WorkspaceID, string(in.Scope), in.CaptainID, in.Path, parent, name,
			in.SHA256, in.BlobKey, in.SizeBytes, in.MimeType,
			in.Author.Kind, in.Author.ID, in.Author.Name, in.Author.ThreadID, now))
		if errors.Is(err, ErrNotFound) {
			// A concurrent writer inserted the row first; lock and fall through to the update path.
			existing, err = scanDriveEntry(tx.QueryRow(ctx,
				`SELECT `+driveEntryColumns+` FROM drive_entries WHERE captain_id = $1 AND path = $2 FOR UPDATE`,
				in.CaptainID, in.Path))
			if err != nil {
				return protocol.DriveEntry{}, false, err
			}
		} else if err != nil {
			return protocol.DriveEntry{}, false, err
		}
	}
	if saved.ID == "" {
		if existing.Kind != protocol.DriveEntryKindFile {
			return protocol.DriveEntry{}, false, fmt.Errorf("%w: %q is a folder", ErrDrivePathConflict, in.Path)
		}
		if existing.SHA256 == in.SHA256 && existing.MimeType == in.MimeType && strings.TrimSpace(in.Note) == "" {
			if commitErr := tx.Commit(ctx); commitErr != nil {
				return protocol.DriveEntry{}, false, commitErr
			}
			return existing, true, nil
		}
		nextVersion := existing.Version + 1
		saved, err = scanDriveEntry(tx.QueryRow(ctx, `
			UPDATE drive_entries
			SET sha256 = $3,
				blob_key = $4,
				size_bytes = $5,
				mime_type = $6,
				version = $7,
				author_kind = $8,
				author_id = $9,
				author_name = $10,
				thread_id = $11,
				updated_at = $12
			WHERE id = $1 AND captain_id = $2
			RETURNING `+driveEntryColumns,
			existing.ID, in.CaptainID,
			in.SHA256, in.BlobKey, in.SizeBytes, in.MimeType, nextVersion,
			in.Author.Kind, in.Author.ID, in.Author.Name, in.Author.ThreadID, now))
		if err != nil {
			return protocol.DriveEntry{}, false, err
		}
	}

	_, err = tx.Exec(ctx, `
		INSERT INTO drive_entry_versions (
			id, entry_id, workspace_id, captain_id, version,
			sha256, blob_key, size_bytes, mime_type,
			author_kind, author_id, author_name, thread_id, note, created_at
		) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15)
	`, "drvv-"+uuid.NewString(), saved.ID, saved.WorkspaceID, saved.CaptainID, saved.Version,
		saved.SHA256, saved.BlobKey, saved.SizeBytes, saved.MimeType,
		in.Author.Kind, in.Author.ID, in.Author.Name, in.Author.ThreadID, strings.TrimSpace(in.Note), now)
	if err != nil {
		return protocol.DriveEntry{}, false, err
	}

	if err := tx.Commit(ctx); err != nil {
		return protocol.DriveEntry{}, false, err
	}
	return saved, false, nil
}

// EnsureDriveFolder creates folder p and any missing ancestor folders.
func (d *DB) EnsureDriveFolder(ctx context.Context, in DriveFolderParams) (protocol.DriveEntry, error) {
	if in.Scope == "" {
		in.Scope = protocol.DriveScopeCaptain
	}
	if in.Author.Kind == "" {
		in.Author.Kind = "user"
	}
	now := time.Now().UTC()
	parent, name := driveParentAndName(in.Path)

	tx, err := d.pool.Begin(ctx)
	if err != nil {
		return protocol.DriveEntry{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	if err := ensureDriveAncestorsTx(ctx, tx, in.WorkspaceID, in.Scope, in.CaptainID, in.Path, in.Author, now); err != nil {
		return protocol.DriveEntry{}, err
	}

	existing, err := scanDriveEntry(tx.QueryRow(ctx,
		`SELECT `+driveEntryColumns+` FROM drive_entries WHERE captain_id = $1 AND path = $2 FOR UPDATE`,
		in.CaptainID, in.Path))
	if err == nil {
		if existing.Kind != protocol.DriveEntryKindFolder {
			return protocol.DriveEntry{}, fmt.Errorf("%w: %q is a file", ErrDrivePathConflict, in.Path)
		}
		if commitErr := tx.Commit(ctx); commitErr != nil {
			return protocol.DriveEntry{}, commitErr
		}
		return existing, nil
	}
	if !errors.Is(err, ErrNotFound) {
		return protocol.DriveEntry{}, err
	}

	created, err := scanDriveEntry(tx.QueryRow(ctx, `
		INSERT INTO drive_entries (
			id, workspace_id, scope, captain_id, path, parent_path, name, kind,
			version, author_kind, author_id, author_name, thread_id, created_at, updated_at
		) VALUES ($1, $2, $3, $4, $5, $6, $7, 'folder', 1, $8, $9, $10, $11, $12, $12)
		ON CONFLICT (captain_id, path) DO NOTHING
		RETURNING `+driveEntryColumns,
		"drv-"+uuid.NewString(), in.WorkspaceID, string(in.Scope), in.CaptainID, in.Path, parent, name,
		in.Author.Kind, in.Author.ID, in.Author.Name, in.Author.ThreadID, now))
	if errors.Is(err, ErrNotFound) {
		created, err = scanDriveEntry(tx.QueryRow(ctx,
			`SELECT `+driveEntryColumns+` FROM drive_entries WHERE captain_id = $1 AND path = $2 FOR UPDATE`,
			in.CaptainID, in.Path))
		if err != nil {
			return protocol.DriveEntry{}, err
		}
		if created.Kind != protocol.DriveEntryKindFolder {
			return protocol.DriveEntry{}, fmt.Errorf("%w: %q is a file", ErrDrivePathConflict, in.Path)
		}
	} else if err != nil {
		return protocol.DriveEntry{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return protocol.DriveEntry{}, err
	}
	return created, nil
}

// GetDriveEntryByPath loads one Drive entry by captain and canonical path.
func (d *DB) GetDriveEntryByPath(ctx context.Context, captainID, p string) (protocol.DriveEntry, error) {
	return scanDriveEntry(d.pool.QueryRow(ctx,
		`SELECT `+driveEntryColumns+` FROM drive_entries WHERE captain_id = $1 AND path = $2`,
		captainID, p))
}

// GetDriveEntryVersion loads a specific historical version of a Drive file.
func (d *DB) GetDriveEntryVersion(ctx context.Context, captainID, p string, version int) (protocol.DriveEntry, protocol.DriveEntryVersion, error) {
	entry, err := d.GetDriveEntryByPath(ctx, captainID, p)
	if err != nil {
		return protocol.DriveEntry{}, protocol.DriveEntryVersion{}, err
	}
	if entry.Kind != protocol.DriveEntryKindFile {
		return protocol.DriveEntry{}, protocol.DriveEntryVersion{}, ErrNotFound
	}
	ver, err := scanDriveVersion(d.pool.QueryRow(ctx,
		`SELECT `+driveVersionColumns+` FROM drive_entry_versions WHERE entry_id = $1 AND version = $2`,
		entry.ID, version))
	if err != nil {
		return protocol.DriveEntry{}, protocol.DriveEntryVersion{}, err
	}
	return entry, ver, nil
}

// ListDriveVersions returns all versions of a Drive file, newest first.
func (d *DB) ListDriveVersions(ctx context.Context, captainID, p string) ([]protocol.DriveEntryVersion, error) {
	entry, err := d.GetDriveEntryByPath(ctx, captainID, p)
	if err != nil {
		return nil, err
	}
	rows, err := d.pool.Query(ctx,
		`SELECT `+driveVersionColumns+` FROM drive_entry_versions WHERE entry_id = $1 ORDER BY version DESC`,
		entry.ID)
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

// ListDriveEntries lists entries in a folder (or recursively under parentPath), optionally filtered by query.
func (d *DB) ListDriveEntries(ctx context.Context, captainID, parentPath string, recursive bool, query string, limit int) ([]protocol.DriveEntry, error) {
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
		` ORDER BY CASE WHEN kind = 'folder' THEN 0 ELSE 1 END, path ASC`
	if limit > 0 {
		sql += fmt.Sprintf(" LIMIT $%d", argIdx)
		args = append(args, limit)
	}
	rows, err := d.pool.Query(ctx, sql, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]protocol.DriveEntry, 0)
	for rows.Next() {
		e, err := scanDriveEntry(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

// ListRecentDriveFiles returns the most recently updated files in a captain's Drive.
func (d *DB) ListRecentDriveFiles(ctx context.Context, captainID string, limit int) ([]protocol.DriveEntry, error) {
	if limit <= 0 {
		limit = 8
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

// MoveDriveEntry moves or renames a file or folder (and all its descendants) in one transaction.
// Returns the moved entry and any blob keys that belonged to an overwritten destination file.
func (d *DB) MoveDriveEntry(ctx context.Context, captainID, fromPath, toPath string, overwrite bool, author DriveAuthor) (protocol.DriveEntry, []string, error) {
	if err := validateDrivePath(toPath); err != nil {
		return protocol.DriveEntry{}, nil, err
	}
	if fromPath == toPath {
		entry, err := d.GetDriveEntryByPath(ctx, captainID, fromPath)
		return entry, nil, err
	}
	if strings.HasPrefix(toPath, fromPath+"/") {
		return protocol.DriveEntry{}, nil, fmt.Errorf("%w: cannot move %q inside itself", ErrDrivePathConflict, fromPath)
	}
	now := time.Now().UTC()

	tx, err := d.pool.Begin(ctx)
	if err != nil {
		return protocol.DriveEntry{}, nil, err
	}
	defer func() { _ = tx.Rollback(context.Background()) }()

	src, err := scanDriveEntry(tx.QueryRow(ctx,
		`SELECT `+driveEntryColumns+` FROM drive_entries WHERE captain_id = $1 AND path = $2 FOR UPDATE`,
		captainID, fromPath))
	if err != nil {
		return protocol.DriveEntry{}, nil, err
	}

	if err := ensureDriveAncestorsTx(ctx, tx, src.WorkspaceID, src.Scope, captainID, toPath, author, now); err != nil {
		return protocol.DriveEntry{}, nil, err
	}

	var candidateBlobs []string
	dst, err := scanDriveEntry(tx.QueryRow(ctx,
		`SELECT `+driveEntryColumns+` FROM drive_entries WHERE captain_id = $1 AND path = $2 FOR UPDATE`,
		captainID, toPath))
	if err == nil {
		if !overwrite {
			return protocol.DriveEntry{}, nil, fmt.Errorf("%w: %q", ErrDriveAlreadyExists, toPath)
		}
		if src.Kind != protocol.DriveEntryKindFile || dst.Kind != protocol.DriveEntryKindFile {
			return protocol.DriveEntry{}, nil, fmt.Errorf("%w: cannot overwrite %s %q", ErrDrivePathConflict, dst.Kind, toPath)
		}
		blobs, bErr := collectEntryBlobKeysTx(ctx, tx, []string{dst.ID})
		if bErr != nil {
			return protocol.DriveEntry{}, nil, bErr
		}
		candidateBlobs = append(candidateBlobs, blobs...)
		if _, err := tx.Exec(ctx, `DELETE FROM drive_entries WHERE id = $1`, dst.ID); err != nil {
			return protocol.DriveEntry{}, nil, err
		}
	} else if !errors.Is(err, ErrNotFound) {
		return protocol.DriveEntry{}, nil, err
	}

	newParent, newName := driveParentAndName(toPath)
	moved, err := scanDriveEntry(tx.QueryRow(ctx, `
		UPDATE drive_entries
		SET path = $2, parent_path = $3, name = $4, updated_at = $5
		WHERE id = $1
		RETURNING `+driveEntryColumns,
		src.ID, toPath, newParent, newName, now))
	if err != nil {
		return protocol.DriveEntry{}, nil, err
	}

	if src.Kind == protocol.DriveEntryKindFolder {
		prefix := fromPath + "/"
		likePattern := escapeLikePrefix(fromPath) + "/%"
		rows, err := tx.Query(ctx,
			`SELECT id, path FROM drive_entries WHERE captain_id = $1 AND path LIKE $2 ESCAPE '\' FOR UPDATE`,
			captainID, likePattern)
		if err != nil {
			return protocol.DriveEntry{}, nil, err
		}
		type descRow struct {
			id   string
			path string
		}
		var descs []descRow
		for rows.Next() {
			var r descRow
			if scanErr := rows.Scan(&r.id, &r.path); scanErr != nil {
				rows.Close()
				return protocol.DriveEntry{}, nil, scanErr
			}
			descs = append(descs, r)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return protocol.DriveEntry{}, nil, err
		}
		type rewrittenDesc struct {
			id       string
			nextPath string
			parent   string
			name     string
		}
		rewritten := make([]rewrittenDesc, 0, len(descs))
		for _, r := range descs {
			rel := strings.TrimPrefix(r.path, prefix)
			nextPath := path.Join(toPath, rel)
			if err := validateDrivePath(nextPath); err != nil {
				return protocol.DriveEntry{}, nil, fmt.Errorf("%w: moving %q to %q makes child %q invalid", ErrDriveInvalidPath, fromPath, toPath, nextPath)
			}
			pParent, pName := driveParentAndName(nextPath)
			rewritten = append(rewritten, rewrittenDesc{
				id:       r.id,
				nextPath: nextPath,
				parent:   pParent,
				name:     pName,
			})
		}
		for _, r := range rewritten {
			if _, err := tx.Exec(ctx,
				`UPDATE drive_entries SET path = $2, parent_path = $3, name = $4, updated_at = $5 WHERE id = $1`,
				r.id, r.nextPath, r.parent, r.name, now); err != nil {
				return protocol.DriveEntry{}, nil, err
			}
		}
	}

	if err := tx.Commit(ctx); err != nil {
		return protocol.DriveEntry{}, nil, err
	}
	return moved, candidateBlobs, nil
}

// RestoreDriveVersion creates a new latest version copying an older version's blob reference.
func (d *DB) RestoreDriveVersion(ctx context.Context, captainID, p string, targetVersion int, author DriveAuthor) (protocol.DriveEntry, error) {
	if author.Kind == "" {
		author.Kind = "user"
	}
	now := time.Now().UTC()

	tx, err := d.pool.Begin(ctx)
	if err != nil {
		return protocol.DriveEntry{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	entry, err := scanDriveEntry(tx.QueryRow(ctx,
		`SELECT `+driveEntryColumns+` FROM drive_entries WHERE captain_id = $1 AND path = $2 FOR UPDATE`,
		captainID, p))
	if err != nil {
		return protocol.DriveEntry{}, err
	}
	if entry.Kind != protocol.DriveEntryKindFile {
		return protocol.DriveEntry{}, fmt.Errorf("%w: %q is not a file", ErrDrivePathConflict, p)
	}
	oldVer, err := scanDriveVersion(tx.QueryRow(ctx,
		`SELECT `+driveVersionColumns+` FROM drive_entry_versions WHERE entry_id = $1 AND version = $2`,
		entry.ID, targetVersion))
	if err != nil {
		return protocol.DriveEntry{}, err
	}
	nextVersion := entry.Version + 1
	updated, err := scanDriveEntry(tx.QueryRow(ctx, `
		UPDATE drive_entries
		SET sha256 = $2,
			blob_key = $3,
			size_bytes = $4,
			mime_type = $5,
			version = $6,
			author_kind = $7,
			author_id = $8,
			author_name = $9,
			thread_id = $10,
			updated_at = $11
		WHERE id = $1
		RETURNING `+driveEntryColumns,
		entry.ID, oldVer.SHA256, oldVer.BlobKey, oldVer.SizeBytes, oldVer.MimeType, nextVersion,
		author.Kind, author.ID, author.Name, author.ThreadID, now))
	if err != nil {
		return protocol.DriveEntry{}, err
	}
	note := fmt.Sprintf("Restored from v%d", targetVersion)
	_, err = tx.Exec(ctx, `
		INSERT INTO drive_entry_versions (
			id, entry_id, workspace_id, captain_id, version,
			sha256, blob_key, size_bytes, mime_type,
			author_kind, author_id, author_name, thread_id, note, created_at
		) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15)
	`, "drvv-"+uuid.NewString(), updated.ID, updated.WorkspaceID, updated.CaptainID, updated.Version,
		updated.SHA256, updated.BlobKey, updated.SizeBytes, updated.MimeType,
		author.Kind, author.ID, author.Name, author.ThreadID, note, now)
	if err != nil {
		return protocol.DriveEntry{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return protocol.DriveEntry{}, err
	}
	return updated, nil
}

// DeleteDriveEntry deletes a file or folder (with descendants when recursive=true).
// Returns the number of removed entries and the distinct blob keys whose refs should be re-checked for GC.
func (d *DB) DeleteDriveEntry(ctx context.Context, captainID, p string, recursive bool) (int, []string, error) {
	tx, err := d.pool.Begin(ctx)
	if err != nil {
		return 0, nil, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	entry, err := scanDriveEntry(tx.QueryRow(ctx,
		`SELECT `+driveEntryColumns+` FROM drive_entries WHERE captain_id = $1 AND path = $2 FOR UPDATE`,
		captainID, p))
	if err != nil {
		return 0, nil, err
	}

	ids := []string{entry.ID}
	if entry.Kind == protocol.DriveEntryKindFolder {
		likePattern := escapeLikePrefix(p) + "/%"
		rows, err := tx.Query(ctx,
			`SELECT id FROM drive_entries WHERE captain_id = $1 AND path LIKE $2 ESCAPE '\' FOR UPDATE`,
			captainID, likePattern)
		if err != nil {
			return 0, nil, err
		}
		for rows.Next() {
			var childID string
			if scanErr := rows.Scan(&childID); scanErr != nil {
				rows.Close()
				return 0, nil, scanErr
			}
			ids = append(ids, childID)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return 0, nil, err
		}
		if len(ids) > 1 && !recursive {
			return 0, nil, ErrDriveDirNotEmpty
		}
	}

	candidateBlobs, err := collectEntryBlobKeysTx(ctx, tx, ids)
	if err != nil {
		return 0, nil, err
	}

	tag, err := tx.Exec(ctx, `DELETE FROM drive_entries WHERE id = ANY($1)`, ids)
	if err != nil {
		return 0, nil, err
	}
	if err := tx.Commit(ctx); err != nil {
		return 0, nil, err
	}
	return int(tag.RowsAffected()), candidateBlobs, nil
}

func collectEntryBlobKeysTx(ctx context.Context, tx pgx.Tx, entryIDs []string) ([]string, error) {
	if len(entryIDs) == 0 {
		return nil, nil
	}
	rows, err := tx.Query(ctx, `
		SELECT DISTINCT blob_key FROM (
			SELECT blob_key FROM drive_entry_versions WHERE entry_id = ANY($1) AND blob_key <> ''
			UNION
			SELECT blob_key FROM drive_entries WHERE id = ANY($1) AND blob_key <> ''
		) keys
	`, entryIDs)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var keys []string
	for rows.Next() {
		var k string
		if err := rows.Scan(&k); err != nil {
			return nil, err
		}
		keys = append(keys, k)
	}
	return keys, rows.Err()
}

// FindUnreferencedDriveBlobKeys returns the subset of keys no longer referenced by any Drive entry,
// Drive version, or uploaded attachment.
func (d *DB) FindUnreferencedDriveBlobKeys(ctx context.Context, keys []string) ([]string, error) {
	if len(keys) == 0 {
		return nil, nil
	}
	rows, err := d.pool.Query(ctx, `
		SELECT k
		FROM UNNEST($1::text[]) AS k
		WHERE NOT EXISTS (SELECT 1 FROM drive_entry_versions v WHERE v.blob_key = k)
		  AND NOT EXISTS (SELECT 1 FROM drive_entries e WHERE e.blob_key = k)
		  AND NOT EXISTS (SELECT 1 FROM uploaded_attachments a WHERE a.blob_key = k)
	`, keys)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var unref []string
	for rows.Next() {
		var k string
		if err := rows.Scan(&k); err != nil {
			return nil, err
		}
		unref = append(unref, k)
	}
	return unref, rows.Err()
}

// DeleteOrphanDriveBlobWithLock acquires the shared PostgreSQL per-blob-key advisory lock
// (`lockBlobKeyTx`), verifies no row in uploaded_attachments, drive_entry_versions, or
// drive_entries references blobKey, and invokes deleteBlob while still holding the lock.
func (d *DB) DeleteOrphanDriveBlobWithLock(
	ctx context.Context,
	blobKey string,
	deleteBlob func(ctx context.Context) error,
) (bool, error) {
	blobKey = strings.TrimSpace(blobKey)
	if blobKey == "" || deleteBlob == nil {
		return false, nil
	}
	tx, err := d.pool.Begin(ctx)
	if err != nil {
		return false, fmt.Errorf("begin orphan drive blob gc tx: %w", err)
	}
	defer func() { _ = tx.Rollback(context.Background()) }()
	if err := lockBlobKeyTx(ctx, tx, blobKey); err != nil {
		return false, err
	}
	var attRefs, driveVerRefs, driveEntryRefs int64
	if err := tx.QueryRow(ctx, `SELECT COUNT(*) FROM uploaded_attachments WHERE blob_key = $1`, blobKey).Scan(&attRefs); err != nil {
		return false, fmt.Errorf("count attachment blob refs: %w", err)
	}
	if attRefs > 0 {
		return false, tx.Commit(ctx)
	}
	if err := tx.QueryRow(ctx, `SELECT COUNT(*) FROM drive_entry_versions WHERE blob_key = $1`, blobKey).Scan(&driveVerRefs); err != nil {
		return false, fmt.Errorf("count drive version blob refs: %w", err)
	}
	if driveVerRefs > 0 {
		return false, tx.Commit(ctx)
	}
	if err := tx.QueryRow(ctx, `SELECT COUNT(*) FROM drive_entries WHERE blob_key = $1`, blobKey).Scan(&driveEntryRefs); err != nil {
		return false, fmt.Errorf("count drive entry blob refs: %w", err)
	}
	if driveEntryRefs > 0 {
		return false, tx.Commit(ctx)
	}
	if err := deleteBlob(ctx); err != nil {
		return false, err
	}
	if err := tx.Commit(ctx); err != nil {
		return false, err
	}
	return true, nil
}
