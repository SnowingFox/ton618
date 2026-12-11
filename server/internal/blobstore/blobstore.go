// Package blobstore stores thread checkpoints (one tar.zst object each, under ckpt/), legacy
// content-addressed checkpoint blobs and manifests, prebuild artifacts and large tool outputs.
// TON618_BLOB_DRIVER selects the driver: local (LocalFS under TON618_BLOB_DIR, the default) or
// r2 (Cloudflare R2 through its S3 API, TON618_R2_*). Open picks one from the config.
package blobstore

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/SnowingFox/ton618/server/internal/config"
)

// ErrNotFound is returned when a key does not exist.
var ErrNotFound = errors.New("blob not found")

// ErrExists is returned by PutIfAbsent when the key already exists.
var ErrExists = errors.New("blob already exists")

// Store is an object store keyed by slash-separated keys.
type Store interface {
	Put(ctx context.Context, key string, r io.Reader) (size int64, err error)
	Get(ctx context.Context, key string) (io.ReadCloser, error)
	Exists(ctx context.Context, key string) (bool, error)
	Delete(ctx context.Context, key string) error
	// List returns keys under prefix (for GC and admin views).
	List(ctx context.Context, prefix string) ([]string, error)
	// Kind returns "local" or "r2".
	Kind() string
}

// ConditionalPutter is implemented by stores that can create an object only while its key is
// free (R2: If-None-Match: *, LocalFS: an exclusive hard link). PutIfAbsent returns ErrExists
// when the key is taken and never overwrites it.
type ConditionalPutter interface {
	PutIfAbsent(ctx context.Context, key string, r io.Reader) (size int64, err error)
}

// ObjectInfo is one listed object with its size and last-modified time.
type ObjectInfo struct {
	Key     string
	Size    int64
	ModTime time.Time
}

// InfoLister is implemented by stores that list objects with their size and age (retention
// sweeps use it to leave young objects alone).
type InfoLister interface {
	ListInfo(ctx context.Context, prefix string) ([]ObjectInfo, error)
}

// Open returns the store cfg.BlobDriver selects: "local" (default) under cfg.BlobDir, or "r2"
// with cfg.R2.
func Open(ctx context.Context, cfg config.Config) (Store, error) {
	switch strings.ToLower(strings.TrimSpace(cfg.BlobDriver)) {
	case "", "local":
		return NewLocalFS(cfg.BlobDir)
	case "r2":
		return NewR2(ctx, cfg.R2)
	default:
		return nil, fmt.Errorf("unknown TON618_BLOB_DRIVER %q (want local or r2)", cfg.BlobDriver)
	}
}

// Describe names a store for logs ("local /path", "r2 bucket x at https://...").
func Describe(s Store) string {
	if d, ok := s.(fmt.Stringer); ok {
		return d.String()
	}
	return s.Kind()
}

// BlobKey returns the content-addressed key for sha256 hex digest h: blobs/sha256/ab/cdef...
func BlobKey(h string) string {
	if len(h) < 3 {
		return "blobs/sha256/" + h
	}
	return "blobs/sha256/" + h[:2] + "/" + h[2:]
}

// PutContent stores b under its sha256 key (skipping if present) and returns the digest.
func PutContent(ctx context.Context, s Store, b []byte) (string, error) {
	sum := sha256.Sum256(b)
	h := hex.EncodeToString(sum[:])
	key := BlobKey(h)
	if ok, err := s.Exists(ctx, key); err == nil && ok {
		return h, nil
	}
	if _, err := s.Put(ctx, key, strings.NewReader(string(b))); err != nil {
		return "", err
	}
	return h, nil
}

// LocalFS stores blobs under a root directory.
type LocalFS struct {
	root string
}

var (
	_ ConditionalPutter = (*LocalFS)(nil)
	_ InfoLister        = (*LocalFS)(nil)
)

// NewLocalFS creates the root directory if needed.
func NewLocalFS(root string) (*LocalFS, error) {
	if err := os.MkdirAll(root, 0o700); err != nil {
		return nil, fmt.Errorf("create blob root: %w", err)
	}
	return &LocalFS{root: root}, nil
}

func (l *LocalFS) String() string { return "local " + l.root }

func (l *LocalFS) path(key string) (string, error) {
	clean := filepath.Clean("/" + key)
	if strings.Contains(key, "..") {
		return "", fmt.Errorf("invalid blob key %q", key)
	}
	return filepath.Join(l.root, clean), nil
}

// writeTemp copies r into a temp file next to key's path and returns both paths.
func (l *LocalFS) writeTemp(key string, r io.Reader) (final, tmp string, n int64, err error) {
	p, err := l.path(key)
	if err != nil {
		return "", "", 0, err
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		return "", "", 0, err
	}
	f, err := os.CreateTemp(filepath.Dir(p), ".tmp-*")
	if err != nil {
		return "", "", 0, err
	}
	n, copyErr := io.Copy(f, r)
	closeErr := f.Close()
	if copyErr != nil || closeErr != nil {
		_ = os.Remove(f.Name())
		if copyErr != nil {
			return "", "", 0, copyErr
		}
		return "", "", 0, closeErr
	}
	return p, f.Name(), n, nil
}

func (l *LocalFS) Put(_ context.Context, key string, r io.Reader) (int64, error) {
	p, tmp, n, err := l.writeTemp(key, r)
	if err != nil {
		return 0, err
	}
	if err := os.Rename(tmp, p); err != nil {
		_ = os.Remove(tmp)
		return 0, err
	}
	return n, nil
}

// PutIfAbsent writes the object only when key does not exist yet. The content goes to a temp
// file first and is hard-linked into place, which fails atomically (like O_EXCL) when the key
// exists, so readers never see a partial object.
func (l *LocalFS) PutIfAbsent(_ context.Context, key string, r io.Reader) (int64, error) {
	p, tmp, n, err := l.writeTemp(key, r)
	if err != nil {
		return 0, err
	}
	defer func() { _ = os.Remove(tmp) }()
	if err := os.Link(tmp, p); err != nil {
		if errors.Is(err, fs.ErrExist) {
			return 0, ErrExists
		}
		return 0, err
	}
	return n, nil
}

func (l *LocalFS) Get(_ context.Context, key string) (io.ReadCloser, error) {
	p, err := l.path(key)
	if err != nil {
		return nil, err
	}
	f, err := os.Open(p)
	if errors.Is(err, os.ErrNotExist) {
		return nil, ErrNotFound
	}
	return f, err
}

func (l *LocalFS) Exists(_ context.Context, key string) (bool, error) {
	p, err := l.path(key)
	if err != nil {
		return false, err
	}
	_, err = os.Stat(p)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	return err == nil, err
}

func (l *LocalFS) Delete(_ context.Context, key string) error {
	p, err := l.path(key)
	if err != nil {
		return err
	}
	if err := os.Remove(p); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

func (l *LocalFS) List(ctx context.Context, prefix string) ([]string, error) {
	infos, err := l.ListInfo(ctx, prefix)
	if err != nil {
		return nil, err
	}
	out := make([]string, 0, len(infos))
	for _, o := range infos {
		out = append(out, o.Key)
	}
	return out, nil
}

// ListInfo lists the objects under prefix with their size and modification time.
func (l *LocalFS) ListInfo(_ context.Context, prefix string) ([]ObjectInfo, error) {
	base, err := l.path(prefix)
	if err != nil {
		return nil, err
	}
	out := []ObjectInfo{}
	err = filepath.WalkDir(base, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				return nil
			}
			return err
		}
		if d.IsDir() || strings.HasPrefix(d.Name(), ".tmp-") {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				return nil
			}
			return err
		}
		rel, _ := filepath.Rel(l.root, p)
		out = append(out, ObjectInfo{Key: filepath.ToSlash(rel), Size: info.Size(), ModTime: info.ModTime().UTC()})
		return nil
	})
	return out, err
}

func (l *LocalFS) Kind() string { return "local" }
