package blobstore

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
)

const (
	migrateStateHeaderPrefix = "# ton618-migrate-state-v1 "
	maxSymlinkResolveHops    = 40
)

type migrateStoreIdentity struct {
	Driver   string `json:"driver"`
	Root     string `json:"root,omitempty"`
	Endpoint string `json:"endpoint,omitempty"`
	Region   string `json:"region,omitempty"`
	Bucket   string `json:"bucket,omitempty"`
	Prefix   string `json:"prefix,omitempty"`
}

func (id migrateStoreIdentity) String() string {
	if id.Driver == DriverLocal {
		return "local:" + id.Root
	}
	target := id.Bucket
	if id.Prefix != "" {
		target += "/" + id.Prefix
	}
	if id.Endpoint != "" {
		return fmt.Sprintf("%s:%s/%s", id.Driver, id.Endpoint, target)
	}
	return fmt.Sprintf("%s:%s", id.Driver, target)
}

type migrateStateMeta struct {
	Source      migrateStoreIdentity `json:"source"`
	Destination migrateStoreIdentity `json:"destination"`
}

// ValidateLocalMigrationRoots rejects local-to-local migration when srcDir and dstDir refer
// to the same directory (including via symlinks or bind/mount aliases) or when either directory
// is nested inside the other.
func ValidateLocalMigrationRoots(srcDir, dstDir string) error {
	srcTrim := strings.TrimSpace(srcDir)
	dstTrim := strings.TrimSpace(dstDir)
	if srcTrim == "" || dstTrim == "" {
		return fmt.Errorf("source and destination local directories must be non-empty")
	}
	absSrc, err := filepath.Abs(srcTrim)
	if err != nil {
		return fmt.Errorf("resolve source directory %q: %w", srcDir, err)
	}
	absDst, err := filepath.Abs(dstTrim)
	if err != nil {
		return fmt.Errorf("resolve destination directory %q: %w", dstDir, err)
	}
	canonSrc, err := resolveLocalRoot(absSrc)
	if err != nil {
		return fmt.Errorf("canonicalize source directory %q: %w", srcDir, err)
	}
	canonDst, err := resolveLocalRoot(absDst)
	if err != nil {
		return fmt.Errorf("canonicalize destination directory %q: %w", dstDir, err)
	}

	stSrc, errSrc := os.Stat(absSrc)
	stDst, errDst := os.Stat(absDst)
	if errSrc == nil && errDst == nil {
		if os.SameFile(stSrc, stDst) {
			return fmt.Errorf("destination %q is the same local directory as source %q", dstDir, srcDir)
		}
		if hasAncestorSameFile(canonSrc, stDst) || hasAncestorSameFile(absSrc, stDst) {
			return fmt.Errorf("source local directory %q is nested inside destination directory %q", srcDir, dstDir)
		}
		if hasAncestorSameFile(canonDst, stSrc) || hasAncestorSameFile(absDst, stSrc) {
			return fmt.Errorf("destination local directory %q is nested inside source directory %q", dstDir, srcDir)
		}
	}

	if canonSrc == canonDst {
		return fmt.Errorf("destination %q is the same local directory as source %q", dstDir, srcDir)
	}
	if isPathWithin(canonSrc, canonDst) {
		return fmt.Errorf("destination local directory %q is nested inside source directory %q", dstDir, srcDir)
	}
	if isPathWithin(canonDst, canonSrc) {
		return fmt.Errorf("source local directory %q is nested inside destination directory %q", srcDir, dstDir)
	}
	return nil
}

// resolveLocalRoot resolves symlinks as deeply as possible even when trailing path components
// do not exist yet (e.g. a destination subdirectory that has not been created yet or a dangling
// symlink pointing into the source tree).
func resolveLocalRoot(absPath string) (string, error) {
	cur := filepath.Clean(absPath)
	for hop := 0; hop < maxSymlinkResolveHops; hop++ {
		if resolved, err := filepath.EvalSymlinks(cur); err == nil {
			return filepath.Clean(resolved), nil
		}
		// Walk upwards to find the deepest existing ancestor or dangling symlink.
		probe := cur
		var tail []string
		found := false
		for {
			if fi, lerr := os.Lstat(probe); lerr == nil {
				if fi.Mode()&os.ModeSymlink != 0 {
					target, rerr := os.Readlink(probe)
					if rerr != nil {
						return "", rerr
					}
					if !filepath.IsAbs(target) {
						target = filepath.Join(filepath.Dir(probe), target)
					}
					parts := make([]string, 0, 1+len(tail))
					parts = append(parts, target)
					for i := len(tail) - 1; i >= 0; i-- {
						parts = append(parts, tail[i])
					}
					cur = filepath.Clean(filepath.Join(parts...))
					found = true
					break
				}
				resolved, eerr := filepath.EvalSymlinks(probe)
				if eerr != nil {
					resolved = probe
				}
				parts := make([]string, 0, 1+len(tail))
				parts = append(parts, resolved)
				for i := len(tail) - 1; i >= 0; i-- {
					parts = append(parts, tail[i])
				}
				return filepath.Clean(filepath.Join(parts...)), nil
			}
			parent := filepath.Dir(probe)
			if parent == probe {
				return filepath.Clean(cur), nil
			}
			tail = append(tail, filepath.Base(probe))
			probe = parent
		}
		if !found {
			return filepath.Clean(cur), nil
		}
	}
	return "", fmt.Errorf("too many symlink hops resolving %q", absPath)
}

func hasAncestorSameFile(path string, target os.FileInfo) bool {
	if target == nil {
		return false
	}
	cur := filepath.Clean(path)
	for {
		if st, err := os.Stat(cur); err == nil && os.SameFile(st, target) {
			return true
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			return false
		}
		cur = parent
	}
}

func isPathWithin(parent, child string) bool {
	rel, err := filepath.Rel(parent, child)
	if err != nil {
		return false
	}
	return rel == "." || (rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)))
}

func localStoreRoot(s Store) (string, bool) {
	if s == nil {
		return "", false
	}
	if l, ok := s.(*LocalFS); ok {
		return l.Root(), true
	}
	if s.Kind() == DriverLocal {
		if root := strings.TrimSpace(s.Info().Root); root != "" {
			return root, true
		}
	}
	return "", false
}

func storeIdentity(s Store) migrateStoreIdentity {
	info := s.Info()
	driver := strings.TrimSpace(info.Driver)
	if driver == "" {
		driver = strings.TrimSpace(s.Kind())
	}
	if root, ok := localStoreRoot(s); ok {
		if abs, err := filepath.Abs(root); err == nil {
			if canon, err := resolveLocalRoot(abs); err == nil {
				root = canon
			} else {
				root = filepath.Clean(abs)
			}
		} else {
			root = filepath.Clean(strings.TrimSpace(root))
		}
		return migrateStoreIdentity{
			Driver: DriverLocal,
			Root:   root,
		}
	}
	endpoint := strings.TrimRight(strings.TrimSpace(info.Endpoint), "/")
	if s3s, ok := s.(*S3Store); ok && s3s.endpoint != nil && s3s.endpoint.Path != "" {
		endpoint += strings.TrimRight(s3s.endpoint.Path, "/")
	}
	return migrateStoreIdentity{
		Driver:   driver,
		Endpoint: endpoint,
		Region:   strings.TrimSpace(info.Region),
		Bucket:   strings.TrimSpace(info.Bucket),
		Prefix:   strings.Trim(strings.TrimSpace(info.Prefix), "/"),
	}
}

// MigrateOptions configures Store-to-Store object migration (e.g. local filesystem -> S3/R2).
type MigrateOptions struct {
	Prefix       string // optional logical prefix filter
	Concurrency  int    // parallel copy workers (default 4, max 32)
	DryRun       bool   // inspect and count work without writing to dst
	VerifySHA256 bool   // for content-addressed keys, verify bytes match their key digest before Put / DeleteSource
	DeleteSource bool   // delete source object after verified transfer (never in DryRun)
	StateFile    string // optional checkpoint file of completed keys for fast resume
	OnProgress   func(MigrateProgress)
}

// MigrateProgress reports one key's migration outcome.
type MigrateProgress struct {
	Key    string
	Action string // "copied" | "skipped" | "planned" | "failed"
	Bytes  int64
	Done   int
	Total  int
	Err    error
}

// MigrateReport summarizes a Migrate run.
type MigrateReport struct {
	TotalKeys    int      `json:"totalKeys"`
	CopiedKeys   int      `json:"copiedKeys"`
	SkippedKeys  int      `json:"skippedKeys"`
	PlannedKeys  int      `json:"plannedKeys"`
	DeletedKeys  int      `json:"deletedKeys"`
	FailedKeys   int      `json:"failedKeys"`
	BytesCopied  int64    `json:"bytesCopied"`
	BytesSkipped int64    `json:"bytesSkipped"`
	BytesPlanned int64    `json:"bytesPlanned"`
	DryRun       bool     `json:"dryRun"`
	Errors       []string `json:"errors,omitempty"`
}

// Migrate copies objects matching opts.Prefix from src to dst.
//
// Idempotency: keys that already exist in dst (or appear in opts.StateFile) are skipped
// without re-uploading.
// Resumability: when opts.StateFile is set, each completed/verified key is appended to the
// checkpoint file so a restarted run skips completed keys without even issuing HEAD requests.
// OnProgress callbacks are serialized so callers do not need external synchronization.
func Migrate(ctx context.Context, src, dst Store, opts MigrateOptions) (MigrateReport, error) {
	if src == nil || dst == nil {
		return MigrateReport{}, fmt.Errorf("migrate: both source and destination stores are required")
	}
	report := MigrateReport{DryRun: opts.DryRun}

	// Defensively reject aliased (symlink/mount) or nested local roots before any state write,
	// copy, or deletion.
	if srcRoot, ok1 := localStoreRoot(src); ok1 {
		if dstRoot, ok2 := localStoreRoot(dst); ok2 {
			if err := ValidateLocalMigrationRoots(srcRoot, dstRoot); err != nil {
				return report, fmt.Errorf("migrate: %w", err)
			}
		}
	}

	concurrency := opts.Concurrency
	if concurrency <= 0 {
		concurrency = 4
	}
	if concurrency > 32 {
		concurrency = 32
	}

	stateMeta := migrateStateMeta{
		Source:      storeIdentity(src),
		Destination: storeIdentity(dst),
	}
	completed, legacyUnboundState, stateOut, err := openMigrateState(opts.StateFile, stateMeta, opts.DryRun)
	if err != nil {
		return report, err
	}
	if stateOut != nil {
		defer stateOut.Close()
	}

	keys, err := src.List(ctx, opts.Prefix)
	if err != nil {
		return report, fmt.Errorf("list source objects: %w", err)
	}
	report.TotalKeys = len(keys)
	if len(keys) == 0 {
		return report, nil
	}

	type workItem struct {
		key string
	}
	jobs := make(chan workItem, len(keys))
	for _, k := range keys {
		jobs <- workItem{key: k}
	}
	close(jobs)

	var (
		mu         sync.Mutex
		stateMu    sync.Mutex
		progressMu sync.Mutex
		doneCnt    int
		wg         sync.WaitGroup
	)

	recordState := func(key string) error {
		if stateOut == nil {
			return nil
		}
		stateMu.Lock()
		defer stateMu.Unlock()
		if _, err := fmt.Fprintln(stateOut, key); err != nil {
			return err
		}
		return stateOut.Sync()
	}

	emit := func(p MigrateProgress) {
		if opts.OnProgress == nil {
			return
		}
		progressMu.Lock()
		opts.OnProgress(p)
		progressMu.Unlock()
	}

	failKey := func(key string, err error) {
		mu.Lock()
		report.FailedKeys++
		report.Errors = append(report.Errors, fmt.Sprintf("%s: %v", key, err))
		doneCnt++
		d := doneCnt
		mu.Unlock()
		emit(MigrateProgress{Key: key, Action: "failed", Done: d, Total: report.TotalKeys, Err: err})
	}

	worker := func() {
		defer wg.Done()
		for item := range jobs {
			if ctx.Err() != nil {
				return
			}
			key := item.key

			// Fast path: key recorded in a bound resume state file (0 remote requests unless DeleteSource is requested).
			_, seen := completed[key]
			if seen && !legacyUnboundState {
				srcMeta, headErr := src.Head(ctx, key)
				var sz int64
				if headErr == nil {
					sz = srcMeta.Size
				}
				deleted := false
				if opts.DeleteSource && !opts.DryRun {
					if headErr != nil {
						failKey(key, fmt.Errorf("stat source before delete: %w", headErr))
						continue
					}
					if err := verifyAndDeleteSource(ctx, src, dst, key, srcMeta, opts.VerifySHA256, false); err != nil {
						failKey(key, err)
						continue
					}
					deleted = true
				}
				mu.Lock()
				report.SkippedKeys++
				report.BytesSkipped += sz
				if deleted {
					report.DeletedKeys++
				}
				doneCnt++
				d := doneCnt
				mu.Unlock()
				emit(MigrateProgress{Key: key, Action: "skipped", Bytes: sz, Done: d, Total: report.TotalKeys})
				continue
			}

			exists, existsErr := dst.Exists(ctx, key)
			if existsErr != nil {
				failKey(key, fmt.Errorf("check destination: %w", existsErr))
				continue
			}

			if exists {
				srcMeta, headErr := src.Head(ctx, key)
				var sz int64
				if headErr == nil {
					sz = srcMeta.Size
				}
				// Unbound legacy state files carry no destination identity; always verify
				// destination size and sha256 against source before trusting a skip.
				if seen && legacyUnboundState {
					if headErr != nil {
						failKey(key, fmt.Errorf("stat source for legacy state revalidation: %w", headErr))
						continue
					}
					if err := verifyDestination(ctx, src, dst, key, srcMeta, true); err != nil {
						failKey(key, err)
						continue
					}
				}
				deleted := false
				if opts.DeleteSource && !opts.DryRun {
					if headErr != nil {
						failKey(key, fmt.Errorf("stat source before delete: %w", headErr))
						continue
					}
					if seen && legacyUnboundState {
						if err := src.Delete(ctx, key); err != nil {
							failKey(key, fmt.Errorf("delete source: %w", err))
							continue
						}
					} else if err := verifyAndDeleteSource(ctx, src, dst, key, srcMeta, opts.VerifySHA256, false); err != nil {
						failKey(key, err)
						continue
					}
					deleted = true
				}
				if !opts.DryRun && !seen {
					if stErr := recordState(key); stErr != nil {
						mu.Lock()
						report.Errors = append(report.Errors, fmt.Sprintf("%s: persist state: %v", key, stErr))
						mu.Unlock()
					}
				}
				mu.Lock()
				report.SkippedKeys++
				report.BytesSkipped += sz
				if deleted {
					report.DeletedKeys++
				}
				doneCnt++
				d := doneCnt
				mu.Unlock()
				emit(MigrateProgress{Key: key, Action: "skipped", Bytes: sz, Done: d, Total: report.TotalKeys})
				continue
			}

			meta, headErr := src.Head(ctx, key)
			if headErr != nil {
				failKey(key, fmt.Errorf("stat source: %w", headErr))
				continue
			}

			if opts.DryRun {
				mu.Lock()
				report.PlannedKeys++
				report.BytesPlanned += meta.Size
				doneCnt++
				d := doneCnt
				mu.Unlock()
				emit(MigrateProgress{Key: key, Action: "planned", Bytes: meta.Size, Done: d, Total: report.TotalKeys})
				continue
			}

			n, copyErr := copyObject(ctx, src, dst, key, meta, opts.VerifySHA256)
			if copyErr != nil {
				failKey(key, copyErr)
				continue
			}

			if !seen {
				if stErr := recordState(key); stErr != nil {
					mu.Lock()
					report.Errors = append(report.Errors, fmt.Sprintf("%s: persist state: %v", key, stErr))
					mu.Unlock()
				}
			}

			deleted := false
			if opts.DeleteSource {
				copiedMeta := meta
				copiedMeta.Size = n
				if err := verifyAndDeleteSource(ctx, src, dst, key, copiedMeta, opts.VerifySHA256, true); err != nil {
					failKey(key, err)
					continue
				}
				deleted = true
			}

			mu.Lock()
			report.CopiedKeys++
			report.BytesCopied += n
			if deleted {
				report.DeletedKeys++
			}
			doneCnt++
			d := doneCnt
			mu.Unlock()
			emit(MigrateProgress{Key: key, Action: "copied", Bytes: n, Done: d, Total: report.TotalKeys})
		}
	}

	wg.Add(concurrency)
	for i := 0; i < concurrency; i++ {
		go worker()
	}
	wg.Wait()

	if ctx.Err() != nil {
		return report, ctx.Err()
	}
	if report.FailedKeys > 0 {
		return report, fmt.Errorf("migrate completed with %d failed object(s)", report.FailedKeys)
	}
	return report, nil
}

func hashStoreObject(ctx context.Context, store Store, key string) (string, int64, error) {
	rc, err := store.Get(ctx, key)
	if err != nil {
		return "", 0, err
	}
	h := sha256.New()
	n, copyErr := io.Copy(h, rc)
	closeErr := rc.Close()
	if copyErr != nil {
		return "", 0, copyErr
	}
	if closeErr != nil {
		return "", 0, closeErr
	}
	return hex.EncodeToString(h.Sum(nil)), n, nil
}

// verifyDestination confirms key exists in dst with matching byte length and, when verifySHA256
// is enabled, verifies content integrity: for content-addressed keys, dst bytes must match the
// key's embedded sha256 digest; for legacy keys without an embedded digest, both src and dst are
// streamed through sha256 and compared so equal-length corrupted bytes fail closed.
func verifyDestination(
	ctx context.Context,
	src, dst Store,
	key string,
	srcMeta ObjectMeta,
	verifySHA256 bool,
) error {
	dstMeta, err := dst.Head(ctx, key)
	if err != nil {
		return fmt.Errorf("verify destination: %w", err)
	}
	if srcMeta.Size >= 0 && dstMeta.Size != srcMeta.Size {
		return fmt.Errorf("destination size %d != source size %d", dstMeta.Size, srcMeta.Size)
	}
	if verifySHA256 {
		if wantDigest, ok := SHA256FromContentKey(key); ok {
			got, _, err := hashStoreObject(ctx, dst, key)
			if err != nil {
				return fmt.Errorf("verify destination sha256: %w", err)
			}
			if got != wantDigest {
				return fmt.Errorf("destination sha256 %s != expected %s", got, wantDigest)
			}
		} else {
			srcDigest, srcBytes, err := hashStoreObject(ctx, src, key)
			if err != nil {
				return fmt.Errorf("verify source sha256: %w", err)
			}
			dstDigest, dstBytes, err := hashStoreObject(ctx, dst, key)
			if err != nil {
				return fmt.Errorf("verify destination sha256: %w", err)
			}
			if dstBytes != srcBytes {
				return fmt.Errorf("destination size %d != source size %d", dstBytes, srcBytes)
			}
			if dstDigest != srcDigest {
				return fmt.Errorf("destination sha256 %s != source sha256 %s", dstDigest, srcDigest)
			}
		}
	}
	return nil
}

// verifyAndDeleteSource confirms the destination copy exists with matching byte length (and
// sha256 integrity for both content-addressed and legacy keys when verifySHA256 is enabled and
// the object was not just uploaded in this run) before deleting the source copy.
func verifyAndDeleteSource(
	ctx context.Context,
	src, dst Store,
	key string,
	srcMeta ObjectMeta,
	verifySHA256 bool,
	justVerifiedCopy bool,
) error {
	if err := verifyDestination(ctx, src, dst, key, srcMeta, verifySHA256 && !justVerifiedCopy); err != nil {
		return fmt.Errorf("refusing to delete source: %w", err)
	}
	if err := src.Delete(ctx, key); err != nil {
		return fmt.Errorf("delete source: %w", err)
	}
	return nil
}

func copyObject(ctx context.Context, src, dst Store, key string, meta ObjectMeta, verifySHA256 bool) (int64, error) {
	rc, err := src.Get(ctx, key)
	if err != nil {
		return 0, fmt.Errorf("read source: %w", err)
	}
	defer rc.Close()

	putOpts := make([]PutOption, 0, 4)
	if meta.ContentType != "" {
		putOpts = append(putOpts, WithContentType(meta.ContentType))
	}
	if meta.CacheControl != "" {
		putOpts = append(putOpts, WithCacheControl(meta.CacheControl))
	}
	if meta.Size >= 0 {
		putOpts = append(putOpts, WithContentLength(meta.Size))
	}
	if len(meta.Metadata) > 0 {
		putOpts = append(putOpts, WithMetadata(meta.Metadata))
	}

	if verifySHA256 {
		if wantDigest, ok := SHA256FromContentKey(key); ok {
			tmp, err := os.CreateTemp("", "ton618-migrate-*")
			if err != nil {
				return 0, fmt.Errorf("create verify spool: %w", err)
			}
			defer func() {
				_ = tmp.Close()
				_ = os.Remove(tmp.Name())
			}()
			h := sha256.New()
			n, err := io.Copy(io.MultiWriter(tmp, h), rc)
			if err != nil {
				return 0, fmt.Errorf("read source for verify: %w", err)
			}
			gotDigest := hex.EncodeToString(h.Sum(nil))
			if gotDigest != wantDigest {
				return 0, fmt.Errorf("sha256 mismatch: expected %s, got %s", wantDigest, gotDigest)
			}
			if _, err := tmp.Seek(0, io.SeekStart); err != nil {
				return 0, fmt.Errorf("rewind verify spool: %w", err)
			}
			putOpts = append(putOpts, WithContentLength(n), WithSHA256(gotDigest))
			written, putErr := dst.Put(ctx, key, tmp, putOpts...)
			if putErr != nil {
				return 0, fmt.Errorf("write destination: %w", putErr)
			}
			return written, nil
		}
	}

	written, putErr := dst.Put(ctx, key, rc, putOpts...)
	if putErr != nil {
		return 0, fmt.Errorf("write destination: %w", putErr)
	}
	return written, nil
}

func openMigrateState(path string, wantMeta migrateStateMeta, dryRun bool) (map[string]struct{}, bool, *os.File, error) {
	completed := map[string]struct{}{}
	path = strings.TrimSpace(path)
	if path == "" {
		return completed, false, nil, nil
	}

	var (
		hasHeader     bool
		fileMeta      migrateStateMeta
		legacyUnbound bool
	)

	if f, err := os.Open(path); err == nil {
		scanner := bufio.NewScanner(f)
		// Keys can be up to a few KiB; allow 64 KiB lines.
		scanner.Buffer(make([]byte, 4096), 64*1024)
		for scanner.Scan() {
			line := strings.TrimSpace(scanner.Text())
			if line == "" {
				continue
			}
			if strings.HasPrefix(line, migrateStateHeaderPrefix) {
				raw := strings.TrimSpace(strings.TrimPrefix(line, migrateStateHeaderPrefix))
				var parsed migrateStateMeta
				if err := json.Unmarshal([]byte(raw), &parsed); err != nil ||
					parsed.Source.Driver == "" || parsed.Destination.Driver == "" {
					_ = f.Close()
					return nil, false, nil, fmt.Errorf("corrupt migrate state header in %q", path)
				}
				if hasHeader && parsed != fileMeta {
					_ = f.Close()
					return nil, false, nil, fmt.Errorf("conflicting migrate state headers in %q", path)
				}
				hasHeader = true
				fileMeta = parsed
				continue
			}
			if strings.HasPrefix(line, "#") {
				continue
			}
			completed[line] = struct{}{}
		}
		scanErr := scanner.Err()
		_ = f.Close()
		if scanErr != nil {
			return nil, false, nil, fmt.Errorf("read migrate state file: %w", scanErr)
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, false, nil, fmt.Errorf("open migrate state file: %w", err)
	}

	if hasHeader {
		if fileMeta != wantMeta {
			return nil, false, nil, fmt.Errorf(
				"migrate state file %q is bound to (%s -> %s), not (%s -> %s); remove it or pass a different --state-file",
				path, fileMeta.Source, fileMeta.Destination, wantMeta.Source, wantMeta.Destination,
			)
		}
	} else if len(completed) > 0 {
		// Unbound legacy state file without a header: never skip blindly without revalidating
		// destination existence and content hash.
		legacyUnbound = true
	}

	if dryRun {
		return completed, legacyUnbound, nil, nil
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, false, nil, fmt.Errorf("prepare migrate state dir: %w", err)
	}
	out, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return nil, false, nil, fmt.Errorf("open migrate state file for append: %w", err)
	}
	if !hasHeader && !legacyUnbound {
		encoded, err := json.Marshal(wantMeta)
		if err != nil {
			_ = out.Close()
			return nil, false, nil, fmt.Errorf("encode migrate state header: %w", err)
		}
		if _, err := fmt.Fprintf(out, "%s%s\n", migrateStateHeaderPrefix, encoded); err != nil {
			_ = out.Close()
			return nil, false, nil, fmt.Errorf("write migrate state header: %w", err)
		}
		if err := out.Sync(); err != nil {
			_ = out.Close()
			return nil, false, nil, fmt.Errorf("sync migrate state header: %w", err)
		}
	}
	return completed, legacyUnbound, out, nil
}
