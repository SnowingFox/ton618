package checkpoint

import (
	"archive/tar"
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/klauspost/compress/zstd"

	"github.com/SnowingFox/ton618/server/internal/blobstore"
)

// Format 2 object layout (one object per checkpoint, zstd-compressed tar):
//
//	manifest.json        the Manifest (version 2), always the first entry
//	blobs/<sha256 hex>   every distinct file, bundle and patch the manifest references; a
//	                     FileEntry.Blob / RepoState.*Blob value h lives at blobs/<h>
const (
	// ObjectFormat is machines.Checkpoint.Format of single-object checkpoints.
	ObjectFormat = 2
	// ObjectPrefix is where checkpoint objects live (the R2 lifecycle rule and the orphan sweep
	// cover exactly this prefix).
	ObjectPrefix = "ckpt/"

	archiveManifest = "manifest.json"
	archiveBlobDir  = "blobs/"
	maxManifestSize = 64 << 20
)

// ObjectKey is the key of a format-2 checkpoint object:
// ckpt/<threadKey>/<unixMillis>-<first 12 hex of the content hash>.tar.zst. Keys are unique
// per write (R2 allows one write per second per key) and sort by creation time per thread.
func ObjectKey(threadKey string, at time.Time, contentHash string) string {
	sha12 := contentHash
	if len(sha12) > 12 {
		sha12 = sha12[:12]
	}
	return fmt.Sprintf("%s%s/%013d-%s.tar.zst", ObjectPrefix, safeKeySegment(threadKey), at.UnixMilli(), sha12)
}

// ObjectKeyTime returns the creation time encoded in an ObjectKey.
func ObjectKeyTime(key string) (time.Time, bool) {
	if !strings.HasPrefix(key, ObjectPrefix) {
		return time.Time{}, false
	}
	base := key[strings.LastIndex(key, "/")+1:]
	ms, _, ok := strings.Cut(base, "-")
	if !ok {
		return time.Time{}, false
	}
	n, err := strconv.ParseInt(ms, 10, 64)
	if err != nil || n <= 0 {
		return time.Time{}, false
	}
	return time.UnixMilli(n).UTC(), true
}

func safeKeySegment(s string) string {
	s = strings.Map(func(r rune) rune {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '-', r == '_', r == '.':
			return r
		}
		return '_'
	}, s)
	if s == "" || strings.Trim(s, ".") == "" {
		return "_"
	}
	return s
}

// blobHashes returns every distinct blob a manifest references (sorted) with its size.
func blobHashes(m Manifest) ([]string, map[string]int64) {
	set := map[string]int64{}
	add := func(h string, size int64) {
		if h != "" {
			set[h] = size
		}
	}
	addFiles := func(fs []FileEntry) {
		for _, f := range fs {
			if f.Link == "" {
				add(f.Blob, f.Size)
			}
		}
	}
	for _, r := range m.Repos {
		add(r.BundleBlob, r.BundleSize)
		add(r.StagedPatchBlob, r.StagedPatchSize)
		add(r.UnstagedPatchBlob, r.UnstagedPatchSize)
		addFiles(r.Untracked)
	}
	addFiles(m.Claude.Files)
	addFiles(m.Scratch.Files)
	out := make([]string, 0, len(set))
	for h := range set {
		out = append(out, h)
	}
	sort.Strings(out)
	return out, set
}

func newEncoder(w io.Writer) (*zstd.Encoder, error) {
	return zstd.NewWriter(w, zstd.WithEncoderLevel(zstd.SpeedDefault), zstd.WithEncoderConcurrency(2))
}

func newDecoder(r io.Reader) (*zstd.Decoder, error) {
	return zstd.NewReader(r, zstd.WithDecoderConcurrency(1), zstd.WithDecoderMaxMemory(1<<30))
}

// WriteArchive writes a format-2 checkpoint object: man as manifest.json, then every blob it
// references, read from spool (where ParseCaptureTar stored them).
func WriteArchive(ctx context.Context, w io.Writer, man Manifest, spool blobstore.Store) error {
	man.Version = ManifestVersion
	zw, err := newEncoder(w)
	if err != nil {
		return err
	}
	tw := tar.NewWriter(zw)
	body, err := json.Marshal(man)
	if err != nil {
		return err
	}
	ts := man.CreatedAt
	if ts.IsZero() {
		ts = time.Unix(0, 0)
	}
	if err := tw.WriteHeader(&tar.Header{Name: archiveManifest, Mode: 0o644, Size: int64(len(body)), ModTime: ts, Typeflag: tar.TypeReg}); err != nil {
		return err
	}
	if _, err := tw.Write(body); err != nil {
		return err
	}
	hashes, sizes := blobHashes(man)
	for _, h := range hashes {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := copyBlobEntry(ctx, tw, spool, h, sizes[h], ts); err != nil {
			return err
		}
	}
	if err := tw.Close(); err != nil {
		return err
	}
	return zw.Close()
}

func copyBlobEntry(ctx context.Context, tw *tar.Writer, spool blobstore.Store, h string, size int64, ts time.Time) error {
	rc, err := spool.Get(ctx, blobstore.BlobKey(h))
	if err != nil {
		return fmt.Errorf("checkpoint blob %s: %w", h, err)
	}
	defer rc.Close()
	if err := tw.WriteHeader(&tar.Header{Name: archiveBlobDir + h, Mode: 0o644, Size: size, ModTime: ts, Typeflag: tar.TypeReg}); err != nil {
		return err
	}
	// The tar writer refuses more than size bytes; fewer fail at the next header or Close.
	if _, err := io.Copy(tw, rc); err != nil {
		return fmt.Errorf("checkpoint blob %s: %w", h, err)
	}
	return nil
}

// ReadArchive reads a format-2 checkpoint object. It returns the manifest and, when spool is
// not nil, stores every blob in spool under blobstore.BlobKey (verifying each sha256). Blobs
// beyond maxBytes in total fail the read (a corrupt or hostile object).
func ReadArchive(ctx context.Context, r io.Reader, spool blobstore.Store, maxBytes int64) (Manifest, error) {
	zr, err := newDecoder(r)
	if err != nil {
		return Manifest{}, err
	}
	defer zr.Close()
	tr := tar.NewReader(zr)
	hdr, err := tr.Next()
	if err != nil {
		return Manifest{}, fmt.Errorf("checkpoint object: %w", err)
	}
	if hdr.Name != archiveManifest || hdr.Size > maxManifestSize {
		return Manifest{}, fmt.Errorf("checkpoint object: first entry is %q, not %s", hdr.Name, archiveManifest)
	}
	var man Manifest
	if err := json.NewDecoder(io.LimitReader(tr, maxManifestSize)).Decode(&man); err != nil {
		return Manifest{}, fmt.Errorf("checkpoint object manifest: %w", err)
	}
	if man.Version != ManifestVersion {
		return Manifest{}, fmt.Errorf("checkpoint object manifest version %d is not supported", man.Version)
	}
	if spool == nil {
		return man, nil
	}
	want := map[string]bool{}
	hashes, sizes := blobHashes(man)
	for _, h := range hashes {
		want[h] = false
	}
	var total int64
	for {
		if err := ctx.Err(); err != nil {
			return Manifest{}, err
		}
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return Manifest{}, fmt.Errorf("checkpoint object: %w", err)
		}
		h := strings.TrimPrefix(hdr.Name, archiveBlobDir)
		if !strings.HasPrefix(hdr.Name, archiveBlobDir) || !isSHA256(h) || hdr.Typeflag != tar.TypeReg {
			return Manifest{}, fmt.Errorf("checkpoint object: unexpected entry %q", hdr.Name)
		}
		if _, ok := want[h]; !ok {
			return Manifest{}, fmt.Errorf("checkpoint object: blob %s is not in the manifest", h)
		}
		if hdr.Size != sizes[h] {
			return Manifest{}, fmt.Errorf("checkpoint object: blob %s is %d bytes, the manifest says %d", h, hdr.Size, sizes[h])
		}
		total += hdr.Size
		if maxBytes > 0 && total > maxBytes {
			return Manifest{}, fmt.Errorf("checkpoint object exceeds %d MB", maxBytes>>20)
		}
		got, _, err := PutStream(ctx, spool, io.LimitReader(tr, hdr.Size))
		if err != nil {
			return Manifest{}, fmt.Errorf("checkpoint object blob %s: %w", h, err)
		}
		if got != h {
			return Manifest{}, fmt.Errorf("checkpoint object blob %s is corrupt (sha256 %s)", h, got)
		}
		want[h] = true
	}
	for h, seen := range want {
		if !seen {
			return Manifest{}, fmt.Errorf("checkpoint object is missing blob %s", h)
		}
	}
	return man, nil
}

func isSHA256(s string) bool {
	if len(s) != 64 {
		return false
	}
	_, err := hex.DecodeString(s)
	return err == nil && strings.ToLower(s) == s
}
