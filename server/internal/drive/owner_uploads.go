package drive

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"path"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/SnowingFox/ton618/server/internal/blobstore"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// OwnerUploadsFolder is the top-level Captain Drive folder where pasted/uploaded owner attachments
// land automatically (`owner/YYYY-MM-DD/<name>`, TON-239).
const OwnerUploadsFolder = "owner"

// SaveOwnerBlobRefInput describes an already-stored content-addressed attachment blob to register
// in Captain Drive without copying any bytes.
type SaveOwnerBlobRefInput struct {
	WorkspaceID string
	CaptainID   string
	Filename    string
	MimeType    string
	BlobKey     string
	SHA256      string
	SizeBytes   int64
	Author      db.DriveAuthor
	Note        string
	Now         time.Time
}

// SaveOwnerBytesInput describes an inline attachment payload (fallback when no uploaded blob exists)
// to save under `owner/YYYY-MM-DD/<name>` with sha256 deduplication.
type SaveOwnerBytesInput struct {
	WorkspaceID string
	CaptainID   string
	Filename    string
	MimeType    string
	Data        []byte
	Author      db.DriveAuthor
	Note        string
	Now         time.Time
}

// OwnerUploadCandidatePaths returns ordered canonical Drive paths under `owner/YYYY-MM-DD/`
// (`<name>`, `<stem>-2<ext>`, ..., `<stem>-<sha8><ext>`) so distinct uploads with identical names
// (such as repeated clipboard `image.png` pastes on the same day) never overwrite each other.
func OwnerUploadCandidatePaths(now time.Time, rawFilename, sha256Hex string) []string {
	if now.IsZero() {
		now = time.Now().UTC()
	}
	dateDir := OwnerUploadsFolder + "/" + now.UTC().Format("2006-01-02")
	cleanName := SanitizeFilename(rawFilename)

	ext := path.Ext(cleanName)
	stem := strings.TrimSuffix(cleanName, ext)
	// Preserve dot-files like ".env" as a whole stem with no extension.
	if stem == "" {
		stem = cleanName
		ext = ""
	}

	buildName := func(suffix string) string {
		if suffix == "" {
			return cleanName
		}
		maxStem := maxDriveSegmentBytes - len(suffix) - len(ext)
		if maxStem < 1 {
			maxStem = 1
		}
		s := stem
		if len(s) > maxStem {
			s = trimUTF8Bytes(s, maxStem)
		}
		return s + suffix + ext
	}

	cands := make([]string, 0, 52)
	cands = append(cands, dateDir+"/"+buildName(""))
	for i := 2; i <= 50; i++ {
		cands = append(cands, dateDir+"/"+buildName(fmt.Sprintf("-%d", i)))
	}
	shaShort := strings.ToLower(strings.TrimSpace(sha256Hex))
	if len(shaShort) > 8 {
		shaShort = shaShort[:8]
	}
	if shaShort != "" {
		cands = append(cands, dateDir+"/"+buildName("-"+shaShort))
	}
	return cands
}

func trimUTF8Bytes(s string, maxBytes int) string {
	if len(s) <= maxBytes {
		return s
	}
	out := s[:maxBytes]
	for len(out) > 0 && !utf8.ValidString(out) {
		out = out[:len(out)-1]
	}
	if out == "" {
		return "file"
	}
	return out
}

// SaveOwnerBlobRef registers an existing content-addressed attachment blob in a captain's Drive
// under `owner/YYYY-MM-DD/<name>`, deduplicating by sha256 with zero byte copying.
func (s *Service) SaveOwnerBlobRef(ctx context.Context, in SaveOwnerBlobRefInput) (protocol.DriveEntry, bool, error) {
	if !s.Ready() {
		return protocol.DriveEntry{}, false, ErrStorageUnavailable
	}
	sha := strings.ToLower(strings.TrimSpace(in.SHA256))
	blobKey := strings.TrimSpace(in.BlobKey)
	if sha == "" || blobKey == "" {
		return protocol.DriveEntry{}, false, fmt.Errorf("%w: blob key and sha256 are required", ErrInvalidPath)
	}
	if in.SizeBytes > MaxFileBytes {
		return protocol.DriveEntry{}, false, ErrTooLarge
	}

	cands := OwnerUploadCandidatePaths(in.Now, in.Filename, sha)
	mimeType := DetectMIME(cands[0], in.MimeType, nil)
	quota := s.WorkspaceQuotaBytes(ctx, in.WorkspaceID)

	entry, deduped, err := s.db.UpsertDriveOwnerUpload(ctx, db.DriveOwnerUploadParams{
		WorkspaceID:         in.WorkspaceID,
		CaptainID:           in.CaptainID,
		CandidatePaths:      cands,
		SHA256:              sha,
		BlobKey:             blobKey,
		SizeBytes:           in.SizeBytes,
		MimeType:            mimeType,
		Author:              in.Author,
		Note:                in.Note,
		WorkspaceQuotaBytes: quota,
		EnsureBlob: func(cbCtx context.Context) error {
			ok, existsErr := s.blobs.Exists(cbCtx, blobKey)
			if existsErr != nil {
				return existsErr
			}
			if !ok {
				return blobstore.ErrNotFound
			}
			return nil
		},
	})
	if err != nil {
		if errors.Is(err, db.ErrDriveQuotaExceeded) {
			return protocol.DriveEntry{}, false, fmt.Errorf("%w: %v", ErrQuotaExceeded, err)
		}
		if errors.Is(err, db.ErrDriveInvalidPath) {
			return protocol.DriveEntry{}, false, fmt.Errorf("%w: %v", ErrInvalidPath, err)
		}
		return protocol.DriveEntry{}, false, err
	}
	hydrateEntryURL(&entry)
	if !deduped {
		s.notifyChanged(in.WorkspaceID, in.CaptainID)
	}
	return entry, deduped, nil
}

// SaveOwnerBytes saves an inline attachment payload under `owner/YYYY-MM-DD/<name>`, deduplicating
// by sha256 before writing any bytes to storage.
func (s *Service) SaveOwnerBytes(ctx context.Context, in SaveOwnerBytesInput) (protocol.DriveEntry, bool, error) {
	if !s.Ready() {
		return protocol.DriveEntry{}, false, ErrStorageUnavailable
	}
	size := int64(len(in.Data))
	if size > MaxFileBytes {
		return protocol.DriveEntry{}, false, ErrTooLarge
	}
	sum := sha256.Sum256(in.Data)
	sha := hex.EncodeToString(sum[:])
	cands := OwnerUploadCandidatePaths(in.Now, in.Filename, sha)
	head := in.Data
	if len(head) > 512 {
		head = head[:512]
	}
	mimeType := DetectMIME(cands[0], in.MimeType, head)
	blobKey := DriveBlobKey(in.WorkspaceID, sha)
	quota := s.WorkspaceQuotaBytes(ctx, in.WorkspaceID)

	var blobTouched bool
	entry, deduped, err := s.db.UpsertDriveOwnerUpload(ctx, db.DriveOwnerUploadParams{
		WorkspaceID:         in.WorkspaceID,
		CaptainID:           in.CaptainID,
		CandidatePaths:      cands,
		SHA256:              sha,
		BlobKey:             blobKey,
		SizeBytes:           size,
		MimeType:            mimeType,
		Author:              in.Author,
		Note:                in.Note,
		WorkspaceQuotaBytes: quota,
		EnsureBlob: func(cbCtx context.Context) error {
			if ok, err := s.blobs.Exists(cbCtx, blobKey); err == nil && ok {
				return nil
			}
			blobTouched = true
			_, putErr := s.blobs.Put(
				cbCtx,
				blobKey,
				bytes.NewReader(in.Data),
				blobstore.WithContentType(mimeType),
				blobstore.WithCacheControl(blobstore.ImmutableCacheControl),
				blobstore.WithContentLength(size),
				blobstore.WithSHA256(sha),
			)
			return putErr
		},
	})
	if err != nil {
		if blobTouched {
			s.CleanupOrphanBlobs(context.Background(), []string{blobKey})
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
	if !deduped {
		s.notifyChanged(in.WorkspaceID, in.CaptainID)
	}
	return entry, deduped, nil
}
