package drive

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"strings"
	"time"

	"github.com/SnowingFox/ton618/server/internal/blobstore"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/errkind"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// Service manages Captain Drive entries, version history, workspace quotas, content-addressed
// storage, and cloud sandbox bidirectional sync.
type Service struct {
	db           *db.DB
	blobs        blobstore.Store
	defaultQuota int64
	planQuota    func(ctx context.Context, workspaceID string) (int64, bool)
	onChanged    func(workspaceID, captainID string)
}

// Options configures a Drive Service.
type Options struct {
	DefaultWorkspaceQuotaBytes int64
	// PlanQuota is what the plan of a workspace has, in bytes (0 = no limit), or false on a server without plans.
	PlanQuota func(ctx context.Context, workspaceID string) (int64, bool)
	OnChanged func(workspaceID, captainID string)
}

// NewService creates a Drive service backed by Postgres and the configured storage provider.
func NewService(store *db.DB, blobs blobstore.Store, opts Options) *Service {
	quota := opts.DefaultWorkspaceQuotaBytes
	if quota <= 0 {
		quota = DefaultWorkspaceQuotaBytes
	}
	return &Service{
		db:           store,
		blobs:        blobs,
		defaultQuota: quota,
		planQuota:    opts.PlanQuota,
		onChanged:    opts.OnChanged,
	}
}

// Ready reports whether both DB and storage provider are available.
func (s *Service) Ready() bool {
	return s != nil && s.db != nil && s.blobs != nil
}

// StorageKind returns the active storage provider kind ("local" or "s3").
func (s *Service) StorageKind() string {
	if s == nil || s.blobs == nil {
		return ""
	}
	return s.blobs.Kind()
}

func (s *Service) notifyChanged(workspaceID, captainID string) {
	if s != nil && s.onChanged != nil && workspaceID != "" && captainID != "" {
		s.onChanged(workspaceID, captainID)
	}
}

// WorkspaceQuotaBytes returns the effective Drive storage quota for workspaceID.
func (s *Service) WorkspaceQuotaBytes(ctx context.Context, workspaceID string) int64 {
	if s == nil || s.db == nil {
		return DefaultWorkspaceQuotaBytes
	}
	if override, err := s.db.GetWorkspaceDriveQuota(ctx, workspaceID); err == nil && override != nil && *override > 0 {
		return *override
	}
	if s.planQuota != nil {
		if quota, ok := s.planQuota(ctx, workspaceID); ok {
			return quota
		}
	}
	return s.defaultQuota
}

// PutFileInput describes a streaming Drive file write.
type PutFileInput struct {
	WorkspaceID    string
	CaptainID      string
	Path           string
	DeclaredMIME   string
	Author         db.DriveAuthor
	Note           string
	ExpectedSHA256 string         // optional: abort before commit if streamed bytes don't match
	Body           io.Reader      // streamed & spooled unless Spooled is provided
	Spooled        *SpooledUpload // optional pre-spooled file from SpoolUpload (avoids double-spooling)
}

// PutFile streams Body to a temp spool (or reuses a pre-spooled upload), enforces the 100 MiB file
// limit and workspace quota, deduplicates content-addressed blobs on the storage provider, and
// appends a new version in Postgres.
func (s *Service) PutFile(ctx context.Context, in PutFileInput) (protocol.DriveEntry, bool, error) {
	if !s.Ready() {
		return protocol.DriveEntry{}, false, ErrStorageUnavailable
	}
	cleanPath, err := NormalizePath(in.Path, false)
	if err != nil {
		return protocol.DriveEntry{}, false, err
	}
	if in.Spooled == nil && in.Body == nil {
		return protocol.DriveEntry{}, false, fmt.Errorf("%w: file body is required", ErrInvalidPath)
	}

	sp := in.Spooled
	if sp == nil {
		sp, err = SpoolUpload(in.Body, MaxFileBytes)
		if err != nil {
			return protocol.DriveEntry{}, false, err
		}
		defer sp.Cleanup()
	} else {
		if sp.tmpPath == "" || sp.sha256 == "" {
			return protocol.DriveEntry{}, false, fmt.Errorf("%w: invalid spooled upload", ErrInvalidPath)
		}
		if sp.size > MaxFileBytes {
			return protocol.DriveEntry{}, false, ErrTooLarge
		}
	}

	if want := strings.ToLower(strings.TrimSpace(in.ExpectedSHA256)); want != "" && sp.sha256 != want {
		return protocol.DriveEntry{}, false, fmt.Errorf("drive upload checksum mismatch: got %s want %s", sp.sha256, want)
	}

	mimeType := DetectMIME(cleanPath, in.DeclaredMIME, sp.head)

	// Fast pre-check before touching object storage so clearly over-quota uploads fail quickly.
	// Authoritative serialized quota enforcement runs inside UpsertDriveFile under a per-workspace
	// PostgreSQL advisory lock so concurrent uploads can never exceed the workspace quota.
	quota := s.WorkspaceQuotaBytes(ctx, in.WorkspaceID)
	if quota > 0 && sp.size > 0 {
		alreadyHeld, err := s.db.WorkspaceHasDriveSHA256(ctx, in.WorkspaceID, sp.sha256)
		if err != nil {
			return protocol.DriveEntry{}, false, err
		}
		if !alreadyHeld {
			used, err := s.db.WorkspaceDriveUsedBytes(ctx, in.WorkspaceID)
			if err != nil {
				return protocol.DriveEntry{}, false, err
			}
			if used+sp.size > quota {
				return protocol.DriveEntry{}, false, fmt.Errorf("%w: %d + %d exceeds %d bytes", ErrQuotaExceeded, used, sp.size, quota)
			}
		}
	}

	// Upload content-addressed blob outside any DB transaction or advisory lock so large uploads
	// never hold pgxpool connections or stall workspace-wide DB traffic (TON-266).
	blobKey := DriveBlobKey(in.WorkspaceID, sp.sha256)
	blobTouched, err := ensureSpooledBlob(ctx, s.blobs, blobKey, mimeType, sp)
	if err != nil {
		return protocol.DriveEntry{}, false, fmt.Errorf("store drive blob: %w", err)
	}

	entry, unchanged, err := s.db.UpsertDriveFile(ctx, db.DrivePutParams{
		WorkspaceID:         in.WorkspaceID,
		Scope:               protocol.DriveScopeCaptain,
		CaptainID:           in.CaptainID,
		Path:                cleanPath,
		SHA256:              sp.sha256,
		BlobKey:             blobKey,
		SizeBytes:           sp.size,
		MimeType:            mimeType,
		Author:              in.Author,
		Note:                in.Note,
		WorkspaceQuotaBytes: quota,
		EnsureBlob: func(cbCtx context.Context, existingRefs int64) error {
			if existingRefs > 0 {
				return nil
			}
			ok, existsErr := s.blobs.Exists(cbCtx, blobKey)
			if existsErr != nil {
				return fmt.Errorf("check drive blob: %w", existsErr)
			}
			if ok {
				return nil
			}
			if putErr := putSpooled(cbCtx, s.blobs, blobKey, mimeType, sp); putErr != nil {
				return fmt.Errorf("store drive blob: %w", putErr)
			}
			blobTouched = true
			return nil
		},
	})
	if err != nil {
		// Clean up newly uploaded blob under the shared per-blob advisory lock if DB commit failed
		// (e.g. concurrent quota rejection or path conflict) and nothing references it.
		if blobTouched {
			s.cleanupOrphanBlobBounded(blobKey)
		}
		if errors.Is(err, db.ErrDriveQuotaExceeded) {
			return protocol.DriveEntry{}, false, fmt.Errorf("%w: %v", ErrQuotaExceeded, err)
		}
		if errors.Is(err, db.ErrDriveInvalidPath) {
			return protocol.DriveEntry{}, false, fmt.Errorf("%w: %v", ErrInvalidPath, err)
		}
		return protocol.DriveEntry{}, false, err
	}
	hydrateEntryURL(&entry)
	if !unchanged {
		s.notifyChanged(in.WorkspaceID, in.CaptainID)
	}
	return entry, unchanged, nil
}

// CreateFolder creates a folder (and any missing parent folders) inside a captain's Drive.
func (s *Service) CreateFolder(ctx context.Context, workspaceID, captainID, rawPath string, author db.DriveAuthor) (protocol.DriveEntry, error) {
	if !s.Ready() {
		return protocol.DriveEntry{}, ErrStorageUnavailable
	}
	cleanPath, err := NormalizePath(rawPath, false)
	if err != nil {
		return protocol.DriveEntry{}, err
	}
	entry, err := s.db.EnsureDriveFolder(ctx, db.DriveFolderParams{
		WorkspaceID: workspaceID,
		Scope:       protocol.DriveScopeCaptain,
		CaptainID:   captainID,
		Path:        cleanPath,
		Author:      author,
	})
	if err != nil {
		return protocol.DriveEntry{}, err
	}
	s.notifyChanged(workspaceID, captainID)
	return entry, nil
}

// Summary returns the Overview summary for a captain's Drive.
func (s *Service) Summary(ctx context.Context, workspaceID, captainID string) (protocol.DriveSummary, error) {
	if !s.Ready() {
		return protocol.DriveSummary{}, ErrStorageUnavailable
	}
	stats, err := s.db.CaptainDriveStats(ctx, captainID)
	if err != nil {
		return protocol.DriveSummary{}, err
	}
	wsUsed, err := s.db.WorkspaceDriveUsedBytes(ctx, workspaceID)
	if err != nil {
		return protocol.DriveSummary{}, err
	}
	recent, err := s.db.ListRecentDriveFiles(ctx, captainID, 8)
	if err != nil {
		return protocol.DriveSummary{}, err
	}
	for i := range recent {
		hydrateEntryURL(&recent[i])
	}
	return protocol.DriveSummary{
		CaptainID:          captainID,
		FileCount:          stats.FileCount,
		FolderCount:        stats.FolderCount,
		UsedBytes:          stats.UsedBytes,
		WorkspaceUsedBytes: wsUsed,
		QuotaBytes:         s.WorkspaceQuotaBytes(ctx, workspaceID),
		MaxFileBytes:       MaxFileBytes,
		Recent:             recent,
	}, nil
}

// ListEntries returns entries in folder rawPath (or recursively) along with usage stats.
func (s *Service) ListEntries(ctx context.Context, workspaceID, captainID, rawPath string, recursive bool, query string, limit int) (protocol.DriveListResponse, error) {
	if !s.Ready() {
		return protocol.DriveListResponse{}, ErrStorageUnavailable
	}
	cleanPath, err := NormalizePath(rawPath, true)
	if err != nil {
		return protocol.DriveListResponse{}, err
	}
	if cleanPath != "" {
		parent, err := s.db.GetDriveEntryByPath(ctx, captainID, cleanPath)
		if err != nil {
			return protocol.DriveListResponse{}, err
		}
		if parent.Kind != protocol.DriveEntryKindFolder {
			return protocol.DriveListResponse{}, fmt.Errorf("%w: %q is not a folder", db.ErrDrivePathConflict, cleanPath)
		}
	}
	entries, err := s.db.ListDriveEntries(ctx, captainID, cleanPath, recursive, query, limit)
	if err != nil {
		return protocol.DriveListResponse{}, err
	}
	for i := range entries {
		hydrateEntryURL(&entries[i])
	}
	stats, err := s.db.CaptainDriveStats(ctx, captainID)
	if err != nil {
		return protocol.DriveListResponse{}, err
	}
	wsUsed, err := s.db.WorkspaceDriveUsedBytes(ctx, workspaceID)
	if err != nil {
		return protocol.DriveListResponse{}, err
	}
	return protocol.DriveListResponse{
		CaptainID:          captainID,
		Path:               cleanPath,
		Entries:            entries,
		UsedBytes:          stats.UsedBytes,
		WorkspaceUsedBytes: wsUsed,
		QuotaBytes:         s.WorkspaceQuotaBytes(ctx, workspaceID),
		MaxFileBytes:       MaxFileBytes,
	}, nil
}

// Stat returns one Drive entry and (for files) its version history.
func (s *Service) Stat(ctx context.Context, captainID, rawPath string) (protocol.DriveStatResponse, error) {
	if !s.Ready() {
		return protocol.DriveStatResponse{}, ErrStorageUnavailable
	}
	cleanPath, err := NormalizePath(rawPath, false)
	if err != nil {
		return protocol.DriveStatResponse{}, err
	}
	entry, err := s.db.GetDriveEntryByPath(ctx, captainID, cleanPath)
	if err != nil {
		return protocol.DriveStatResponse{}, err
	}
	hydrateEntryURL(&entry)
	var versions []protocol.DriveEntryVersion
	if entry.Kind == protocol.DriveEntryKindFile {
		versions, err = s.db.ListDriveVersions(ctx, captainID, cleanPath)
		if err != nil {
			return protocol.DriveStatResponse{}, err
		}
		for i := range versions {
			versions[i].URL = VersionContentURLWithSHA(captainID, cleanPath, versions[i].Version, versions[i].SHA256)
		}
	} else {
		versions = []protocol.DriveEntryVersion{}
	}
	return protocol.DriveStatResponse{Entry: entry, Versions: versions}, nil
}

// ListVersions returns all versions of a Drive file, newest first.
func (s *Service) ListVersions(ctx context.Context, captainID, rawPath string) ([]protocol.DriveEntryVersion, error) {
	if !s.Ready() {
		return nil, ErrStorageUnavailable
	}
	cleanPath, err := NormalizePath(rawPath, false)
	if err != nil {
		return nil, err
	}
	versions, err := s.db.ListDriveVersions(ctx, captainID, cleanPath)
	if err != nil {
		return nil, err
	}
	for i := range versions {
		versions[i].URL = VersionContentURLWithSHA(captainID, cleanPath, versions[i].Version, versions[i].SHA256)
	}
	return versions, nil
}

// FileMeta describes a specific Drive file revision ready to be streamed or validated for 304.
type FileMeta struct {
	Path      string
	Name      string
	Version   int
	Pinned    bool // true when a specific ?v=N was requested (immutable cache policy)
	SHA256    string
	BlobKey   string
	SizeBytes int64
	MimeType  string
	ModTime   time.Time
}

// LookupFileMeta resolves the metadata of the latest or pinned version of a Drive file
// without opening its blob (so HTTP handlers can answer 304 Not Modified at zero storage cost).
func (s *Service) LookupFileMeta(ctx context.Context, captainID, rawPath string, version int) (FileMeta, error) {
	if !s.Ready() {
		return FileMeta{}, ErrStorageUnavailable
	}
	cleanPath, err := NormalizePath(rawPath, false)
	if err != nil {
		return FileMeta{}, err
	}
	if version > 0 {
		entry, ver, err := s.db.GetDriveEntryVersion(ctx, captainID, cleanPath, version)
		if err != nil {
			return FileMeta{}, err
		}
		var mod time.Time
		if t, err := time.Parse(time.RFC3339Nano, ver.CreatedAt); err == nil {
			mod = t
		}
		return FileMeta{
			Path:      entry.Path,
			Name:      entry.Name,
			Version:   ver.Version,
			Pinned:    true,
			SHA256:    ver.SHA256,
			BlobKey:   ver.BlobKey,
			SizeBytes: ver.SizeBytes,
			MimeType:  ver.MimeType,
			ModTime:   mod,
		}, nil
	}
	entry, err := s.db.GetDriveEntryByPath(ctx, captainID, cleanPath)
	if err != nil {
		return FileMeta{}, err
	}
	if entry.Kind != protocol.DriveEntryKindFile {
		return FileMeta{}, db.ErrNotFound
	}
	var mod time.Time
	if t, err := time.Parse(time.RFC3339Nano, entry.UpdatedAt); err == nil {
		mod = t
	}
	return FileMeta{
		Path:      entry.Path,
		Name:      entry.Name,
		Version:   entry.Version,
		Pinned:    false,
		SHA256:    entry.SHA256,
		BlobKey:   entry.BlobKey,
		SizeBytes: entry.SizeBytes,
		MimeType:  entry.MimeType,
		ModTime:   mod,
	}, nil
}

// OpenBlob opens the underlying content-addressed blob from the storage provider.
func (s *Service) OpenBlob(ctx context.Context, blobKey string) (io.ReadCloser, error) {
	if !s.Ready() {
		return nil, ErrStorageUnavailable
	}
	return s.blobs.Get(ctx, blobKey)
}

// HeadBlob returns object metadata from the storage provider without transferring bytes.
func (s *Service) HeadBlob(ctx context.Context, blobKey string) (blobstore.ObjectMeta, error) {
	if !s.Ready() {
		return blobstore.ObjectMeta{}, ErrStorageUnavailable
	}
	return s.blobs.Head(ctx, blobKey)
}

// OpenBlobRange reads a byte range of blobKey from the storage provider (used on S3/R2).
func (s *Service) OpenBlobRange(ctx context.Context, blobKey string, rng blobstore.ByteRange) (*blobstore.RangeObject, error) {
	if !s.Ready() {
		return nil, ErrStorageUnavailable
	}
	return s.blobs.GetRange(ctx, blobKey, rng)
}

// PresignBlob returns a short-lived presigned GET URL when supported by the storage driver.
func (s *Service) PresignBlob(ctx context.Context, blobKey string, opts blobstore.PresignOptions) (string, error) {
	if !s.Ready() {
		return "", ErrStorageUnavailable
	}
	return s.blobs.PresignGet(ctx, blobKey, opts)
}

// StorageInfo returns secret-free metadata about the active storage provider.
func (s *Service) StorageInfo() blobstore.ProviderInfo {
	if !s.Ready() {
		return blobstore.ProviderInfo{}
	}
	return s.blobs.Info()
}

// Move renames or moves a Drive file or folder (with all descendants).
func (s *Service) Move(ctx context.Context, workspaceID, captainID, rawFrom, rawTo string, overwrite bool, author db.DriveAuthor) (protocol.DriveEntry, error) {
	if !s.Ready() {
		return protocol.DriveEntry{}, ErrStorageUnavailable
	}
	fromPath, err := NormalizePath(rawFrom, false)
	if err != nil {
		return protocol.DriveEntry{}, err
	}
	toPath, err := NormalizePath(rawTo, false)
	if err != nil {
		return protocol.DriveEntry{}, err
	}
	moved, candidateBlobs, err := s.db.MoveDriveEntry(ctx, captainID, fromPath, toPath, overwrite, author)
	if err != nil {
		if errors.Is(err, db.ErrDriveInvalidPath) {
			return protocol.DriveEntry{}, fmt.Errorf("%w: %v", ErrInvalidPath, err)
		}
		return protocol.DriveEntry{}, err
	}
	s.CleanupOrphanBlobs(ctx, candidateBlobs)
	hydrateEntryURL(&moved)
	s.notifyChanged(workspaceID, captainID)
	return moved, nil
}

// RestoreVersion creates a new latest version pointing at an earlier historical revision.
func (s *Service) RestoreVersion(ctx context.Context, workspaceID, captainID, rawPath string, version int, author db.DriveAuthor) (protocol.DriveEntry, error) {
	if !s.Ready() {
		return protocol.DriveEntry{}, ErrStorageUnavailable
	}
	cleanPath, err := NormalizePath(rawPath, false)
	if err != nil {
		return protocol.DriveEntry{}, err
	}
	if version <= 0 {
		return protocol.DriveEntry{}, fmt.Errorf("%w: version must be positive", ErrInvalidPath)
	}
	restored, err := s.db.RestoreDriveVersion(ctx, captainID, cleanPath, version, author)
	if err != nil {
		return protocol.DriveEntry{}, err
	}
	hydrateEntryURL(&restored)
	s.notifyChanged(workspaceID, captainID)
	return restored, nil
}

// Delete deletes a Drive file or folder (requiring recursive=true for non-empty folders)
// and garbage-collects any blobs no longer referenced by any Drive entry or version.
func (s *Service) Delete(ctx context.Context, workspaceID, captainID, rawPath string, recursive bool) (int, error) {
	if !s.Ready() {
		return 0, ErrStorageUnavailable
	}
	cleanPath, err := NormalizePath(rawPath, false)
	if err != nil {
		return 0, err
	}
	deleted, candidateBlobs, err := s.db.DeleteDriveEntry(ctx, captainID, cleanPath, recursive)
	if err != nil {
		return 0, err
	}
	s.CleanupOrphanBlobs(ctx, candidateBlobs)
	if deleted > 0 {
		s.notifyChanged(workspaceID, captainID)
	}
	return deleted, nil
}

func (s *Service) cleanupOrphanBlobBounded(blobKey string) {
	if strings.TrimSpace(blobKey) == "" {
		return
	}
	cleanCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	s.CleanupOrphanBlobs(cleanCtx, []string{blobKey})
}

// CleanupOrphanBlobs acquires the shared per-blob-key PostgreSQL advisory lock for each candidate
// blob key, confirms no row in uploaded_attachments, drive_entry_versions, or drive_entries still
// references it, and deletes the blob from object storage while still holding the lock.
func (s *Service) CleanupOrphanBlobs(ctx context.Context, keys []string) {
	if len(keys) == 0 || !s.Ready() {
		return
	}
	for _, k := range keys {
		k = strings.TrimSpace(k)
		if k == "" {
			continue
		}
		if _, err := s.db.DeleteOrphanDriveBlobWithLock(ctx, k, func(delCtx context.Context) error {
			err := s.blobs.Delete(delCtx, k)
			if errors.Is(err, blobstore.ErrNotFound) {
				return nil
			}
			return err
		}); err != nil {
			log.Printf("drive: cleanup orphan blob %s: %s", k, errkind.Of(err))
		}
	}
}

// CanShareCaptainDrive reports whether thread's readers are a subset of captain's readers,
// so syncing captain's Drive into thread's sandbox cannot expose a private captain's Drive
// to users who cannot read the captain.
func CanShareCaptainDrive(thread, captain protocol.Thread) bool {
	if captain.ID == "" || thread.WorkspaceID != captain.WorkspaceID {
		return false
	}
	if thread.ID == captain.ID {
		return true
	}
	if captain.Visibility != "private" {
		return true
	}
	if strings.TrimSpace(captain.CreatedByUserID) == "" {
		return true
	}
	if thread.Visibility != "private" {
		return false
	}
	threadCreator := strings.TrimSpace(thread.CreatedByUserID)
	if threadCreator == "" {
		return false
	}
	allowed := make(map[string]struct{}, 1+len(captain.EditorUserIDs))
	allowed[strings.TrimSpace(captain.CreatedByUserID)] = struct{}{}
	for _, ed := range captain.EditorUserIDs {
		if id := strings.TrimSpace(ed); id != "" {
			allowed[id] = struct{}{}
		}
	}
	if _, ok := allowed[threadCreator]; !ok {
		return false
	}
	for _, ed := range thread.EditorUserIDs {
		id := strings.TrimSpace(ed)
		if id == "" {
			continue
		}
		if _, ok := allowed[id]; !ok {
			return false
		}
	}
	return true
}

func hydrateEntryURL(e *protocol.DriveEntry) {
	if e != nil && e.Kind == protocol.DriveEntryKindFile && strings.TrimSpace(e.Path) != "" {
		e.URL = ContentURL(e.CaptainID, e.Path)
	}
}
