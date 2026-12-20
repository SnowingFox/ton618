package drive

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"

	"github.com/SnowingFox/ton618/server/internal/blobstore"
)

// SpooledUpload holds a streamed upload on disk along with its verified sha256, size, and up to
// 512 header bytes for MIME sniffing so multipart handlers can spool once and hand the file
// directly to Service.PutFile without double-spooling in /tmp.
type SpooledUpload struct {
	tmpPath string
	sha256  string
	size    int64
	head    []byte
}

// Cleanup removes the backing temp file (safe to call multiple times or on a nil receiver).
func (u *SpooledUpload) Cleanup() {
	if u != nil && u.tmpPath != "" {
		_ = os.Remove(u.tmpPath)
		u.tmpPath = ""
	}
}

// Path returns the temp spool file path.
func (u *SpooledUpload) Path() string {
	if u == nil {
		return ""
	}
	return u.tmpPath
}

// Size returns the spooled payload size in bytes.
func (u *SpooledUpload) Size() int64 {
	if u == nil {
		return 0
	}
	return u.size
}

// SHA256 returns the lowercase hex-encoded SHA-256 digest of the spooled payload.
func (u *SpooledUpload) SHA256() string {
	if u == nil {
		return ""
	}
	return u.sha256
}

// SpoolUpload streams r to a temporary file while hashing sha256 and capturing up to 512 header
// bytes for MIME detection, keeping RAM constant even for 100 MiB files. Callers must call
// Cleanup() when done.
func SpoolUpload(r io.Reader, maxBytes int64) (*SpooledUpload, error) {
	if maxBytes <= 0 {
		maxBytes = MaxFileBytes
	}
	tmp, err := os.CreateTemp("", "ton618-drive-upload-*")
	if err != nil {
		return nil, err
	}
	tmpPath := tmp.Name()
	cleanup := func() {
		_ = tmp.Close()
		_ = os.Remove(tmpPath)
	}

	limited := io.LimitReader(r, maxBytes+1)
	head := make([]byte, 512)
	headN, headErr := io.ReadFull(limited, head)
	if headErr != nil && !errors.Is(headErr, io.EOF) && !errors.Is(headErr, io.ErrUnexpectedEOF) {
		cleanup()
		return nil, headErr
	}
	head = head[:headN]

	hasher := sha256.New()
	var written int64
	if len(head) > 0 {
		if _, err := tmp.Write(head); err != nil {
			cleanup()
			return nil, err
		}
		_, _ = hasher.Write(head)
		written += int64(len(head))
	}

	n, copyErr := io.Copy(io.MultiWriter(tmp, hasher), limited)
	if copyErr != nil {
		cleanup()
		return nil, copyErr
	}
	written += n
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpPath)
		return nil, err
	}
	if written > maxBytes {
		_ = os.Remove(tmpPath)
		return nil, ErrTooLarge
	}

	return &SpooledUpload{
		tmpPath: tmpPath,
		sha256:  hex.EncodeToString(hasher.Sum(nil)),
		size:    written,
		head:    head,
	}, nil
}

// putSpooled streams a spooled upload into the content-addressed storage provider with immutable
// cache headers. Callers invoke ensureSpooledBlob outside DB transactions and only fall back to
// putSpooled inside a locked transaction on the rare concurrent-GC miss (TON-266).
func putSpooled(ctx context.Context, blobs blobstore.Store, key, mimeType string, sp *SpooledUpload) error {
	if blobs == nil {
		return ErrStorageUnavailable
	}
	f, err := os.Open(sp.tmpPath)
	if err != nil {
		return err
	}
	defer f.Close()
	_, err = blobs.Put(
		ctx,
		key,
		f,
		blobstore.WithContentType(mimeType),
		blobstore.WithCacheControl(blobstore.ImmutableCacheControl),
		blobstore.WithContentLength(sp.size),
		blobstore.WithSHA256(sp.sha256),
	)
	return err
}

// ensureSpooledBlob uploads sp to the content-addressed storage provider outside any DB transaction
// when key is absent (0-PUT dedupe on R2/S3 and LocalFS). Returns uploaded=true when Put ran.
func ensureSpooledBlob(ctx context.Context, blobs blobstore.Store, key, mimeType string, sp *SpooledUpload) (bool, error) {
	if blobs == nil {
		return false, ErrStorageUnavailable
	}
	if ok, err := blobs.Exists(ctx, key); err == nil && ok {
		return false, nil
	}
	if ctx.Err() != nil {
		return false, ctx.Err()
	}
	if err := putSpooled(ctx, blobs, key, mimeType, sp); err != nil {
		return false, err
	}
	return true, nil
}
