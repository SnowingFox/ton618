package blobstore

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// LocalFS stores objects atomically under a root directory on the local filesystem.
type LocalFS struct {
	root string
}

var _ Store = (*LocalFS)(nil)

// NewLocalFS creates the root directory if needed and returns a LocalFS Store.
func NewLocalFS(root string) (*LocalFS, error) {
	cleanRoot := filepath.Clean(strings.TrimSpace(root))
	if cleanRoot == "" || cleanRoot == "." {
		return nil, fmt.Errorf("create blob root: empty root path")
	}
	if err := os.MkdirAll(cleanRoot, 0o700); err != nil {
		return nil, fmt.Errorf("create blob root: %w", err)
	}
	return &LocalFS{root: cleanRoot}, nil
}

// Root returns the absolute/cleaned root directory path of the local blob store.
func (l *LocalFS) Root() string {
	return l.root
}

func (l *LocalFS) pathForKey(key string) (string, string, error) {
	clean, err := ValidateKey(key)
	if err != nil {
		return "", "", err
	}
	return clean, filepath.Join(l.root, filepath.FromSlash(clean)), nil
}

func (l *LocalFS) Put(ctx context.Context, key string, r io.Reader, _ ...PutOption) (int64, error) {
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	_, p, err := l.pathForKey(key)
	if err != nil {
		return 0, err
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		return 0, err
	}
	tmp, err := os.CreateTemp(filepath.Dir(p), ".tmp-*")
	if err != nil {
		return 0, err
	}
	n, copyErr := io.Copy(tmp, r)
	closeErr := tmp.Close()
	if copyErr != nil || closeErr != nil {
		_ = os.Remove(tmp.Name())
		if copyErr != nil {
			return 0, copyErr
		}
		return 0, closeErr
	}
	if err := ctx.Err(); err != nil {
		_ = os.Remove(tmp.Name())
		return 0, err
	}
	if err := os.Rename(tmp.Name(), p); err != nil {
		_ = os.Remove(tmp.Name())
		return 0, err
	}
	return n, nil
}

func (l *LocalFS) Get(ctx context.Context, key string) (io.ReadCloser, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	_, p, err := l.pathForKey(key)
	if err != nil {
		return nil, err
	}
	f, err := os.Open(p)
	if errors.Is(err, os.ErrNotExist) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	if st, statErr := f.Stat(); statErr == nil && st.IsDir() {
		_ = f.Close()
		return nil, ErrNotFound
	}
	return f, nil
}

func (l *LocalFS) GetRange(ctx context.Context, key string, rng ByteRange) (*RangeObject, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	clean, p, err := l.pathForKey(key)
	if err != nil {
		return nil, err
	}
	f, err := os.Open(p)
	if errors.Is(err, os.ErrNotExist) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	st, err := f.Stat()
	if err != nil {
		_ = f.Close()
		return nil, err
	}
	if st.IsDir() {
		_ = f.Close()
		return nil, ErrNotFound
	}
	start, end, err := ResolveRange(rng, st.Size())
	if err != nil {
		_ = f.Close()
		return nil, err
	}
	if _, err := f.Seek(start, io.SeekStart); err != nil {
		_ = f.Close()
		return nil, err
	}
	length := end - start + 1
	return &RangeObject{
		Body:         &sectionReadCloser{r: io.LimitReader(f, length), c: f},
		Meta:         localObjectMeta(clean, st),
		ContentRange: fmt.Sprintf("bytes %d-%d/%d", start, end, st.Size()),
		Length:       length,
	}, nil
}

func (l *LocalFS) Head(ctx context.Context, key string) (ObjectMeta, error) {
	if err := ctx.Err(); err != nil {
		return ObjectMeta{}, err
	}
	clean, p, err := l.pathForKey(key)
	if err != nil {
		return ObjectMeta{}, err
	}
	st, err := os.Stat(p)
	if errors.Is(err, os.ErrNotExist) {
		return ObjectMeta{}, ErrNotFound
	}
	if err != nil {
		return ObjectMeta{}, err
	}
	if st.IsDir() {
		return ObjectMeta{}, ErrNotFound
	}
	return localObjectMeta(clean, st), nil
}

func localObjectMeta(cleanKey string, st os.FileInfo) ObjectMeta {
	meta := ObjectMeta{
		Key:          cleanKey,
		Size:         st.Size(),
		ContentType:  "application/octet-stream",
		LastModified: st.ModTime().UTC(),
	}
	if digest, ok := SHA256FromContentKey(cleanKey); ok {
		meta.ETag = `"` + digest + `"`
		meta.CacheControl = ImmutableCacheControl
	}
	return meta
}

func (l *LocalFS) Exists(ctx context.Context, key string) (bool, error) {
	if err := ctx.Err(); err != nil {
		return false, err
	}
	_, p, err := l.pathForKey(key)
	if err != nil {
		return false, err
	}
	st, err := os.Stat(p)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return !st.IsDir(), nil
}

func (l *LocalFS) Delete(ctx context.Context, key string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	_, p, err := l.pathForKey(key)
	if err != nil {
		return err
	}
	if err := os.Remove(p); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

func (l *LocalFS) List(ctx context.Context, prefix string) ([]string, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	cleanPrefix, err := ValidatePrefix(prefix)
	if err != nil {
		return nil, err
	}
	walkBase := l.root
	if cleanPrefix != "" {
		// If prefix does not end with '/', walk its parent directory so partial filename prefixes
		// (e.g. "attachments/ws-1/att-") match cleanly just like S3 ListObjectsV2.
		if strings.HasSuffix(cleanPrefix, "/") {
			walkBase = filepath.Join(l.root, filepath.FromSlash(strings.TrimSuffix(cleanPrefix, "/")))
		} else {
			dir := filepath.Dir(filepath.FromSlash(cleanPrefix))
			if dir != "." {
				walkBase = filepath.Join(l.root, dir)
			}
		}
	}

	var out []string
	err = filepath.WalkDir(walkBase, func(p string, d os.DirEntry, walkErr error) error {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return ctxErr
		}
		if walkErr != nil {
			if errors.Is(walkErr, os.ErrNotExist) {
				return nil
			}
			return walkErr
		}
		if d.IsDir() || strings.HasPrefix(d.Name(), ".tmp-") {
			return nil
		}
		rel, relErr := filepath.Rel(l.root, p)
		if relErr != nil {
			return relErr
		}
		slashed := filepath.ToSlash(rel)
		if cleanPrefix != "" && !strings.HasPrefix(slashed, cleanPrefix) {
			return nil
		}
		out = append(out, slashed)
		return nil
	})
	if err != nil {
		return nil, err
	}
	sort.Strings(out)
	return out, nil
}

func (l *LocalFS) PresignGet(_ context.Context, _ string, _ PresignOptions) (string, error) {
	return "", ErrPresignUnsupported
}

func (l *LocalFS) Health(ctx context.Context) HealthResult {
	start := time.Now()
	info := l.Info()
	res := HealthResult{
		Info:      info,
		CheckedAt: time.Now().UTC(),
	}
	if err := ctx.Err(); err != nil {
		res.Error = err.Error()
		res.LatencyMS = time.Since(start).Milliseconds()
		return res
	}
	st, err := os.Stat(l.root)
	if err != nil {
		res.Error = fmt.Sprintf("storage root unavailable: %v", err)
		res.LatencyMS = time.Since(start).Milliseconds()
		return res
	}
	if !st.IsDir() {
		res.Error = "storage root is not a directory"
		res.LatencyMS = time.Since(start).Milliseconds()
		return res
	}
	// Verify writability with a short-lived probe file (removed immediately).
	probe, err := os.CreateTemp(l.root, ".tmp-health-*")
	if err != nil {
		res.Error = fmt.Sprintf("storage root not writable: %v", err)
		res.LatencyMS = time.Since(start).Milliseconds()
		return res
	}
	probeName := probe.Name()
	_ = probe.Close()
	_ = os.Remove(probeName)

	res.OK = true
	res.LatencyMS = time.Since(start).Milliseconds()
	return res
}

func (l *LocalFS) Info() ProviderInfo {
	return ProviderInfo{
		Driver:      DriverLocal,
		Provider:    DriverLocal,
		Root:        l.root,
		Presignable: false,
	}
}

func (l *LocalFS) Kind() string { return DriverLocal }

type sectionReadCloser struct {
	r io.Reader
	c io.Closer
}

func (s *sectionReadCloser) Read(p []byte) (int, error) { return s.r.Read(p) }
func (s *sectionReadCloser) Close() error               { return s.c.Close() }
