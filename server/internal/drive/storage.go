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

// spooledUpload holds a streamed upload on disk until quota & dedupe checks complete.
type spooledUpload struct {
	tmpPath string
	sha256  string
	size    int64
	head    []byte
}

func (u *spooledUpload) cleanup() {
	if u != nil && u.tmpPath != "" {
		_ = os.Remove(u.tmpPath)
		u.tmpPath = ""
	}
}

// spoolUpload streams r to a temporary file while hashing and capturing up to 512 header bytes
// for MIME detection, keeping RAM constant even for 100 MiB files.
func spoolUpload(r io.Reader, maxBytes int64) (*spooledUpload, error) {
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

	return &spooledUpload{
		tmpPath: tmpPath,
		sha256:  hex.EncodeToString(hasher.Sum(nil)),
		size:    written,
		head:    head,
	}, nil
}

// storeSpooled writes a spooled upload into the content-addressed storage provider unless
// an object with the same key already exists (0-PUT dedupe for R2/S3 and LocalFS).
// Callers MUST invoke storeSpooled while holding the shared PostgreSQL per-blob-key advisory
// lock through DB metadata commit so concurrent orphan GC across server replicas cannot delete
// the object between Exists/Put and the metadata commit.
func storeSpooled(ctx context.Context, blobs blobstore.Store, key, mimeType string, sp *spooledUpload) (bool, error) {
	if blobs == nil {
		return false, ErrStorageUnavailable
	}
	if ok, err := blobs.Exists(ctx, key); err == nil && ok {
		return true, nil
	}
	f, err := os.Open(sp.tmpPath)
	if err != nil {
		return false, err
	}
	defer f.Close()
	if _, err := blobs.Put(
		ctx,
		key,
		f,
		blobstore.WithContentType(mimeType),
		blobstore.WithCacheControl(blobstore.ImmutableCacheControl),
		blobstore.WithContentLength(sp.size),
		blobstore.WithSHA256(sp.sha256),
	); err != nil {
		return false, err
	}
	return false, nil
}
