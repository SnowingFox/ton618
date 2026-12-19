package blobstore

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
)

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
	concurrency := opts.Concurrency
	if concurrency <= 0 {
		concurrency = 4
	}
	if concurrency > 32 {
		concurrency = 32
	}

	report := MigrateReport{DryRun: opts.DryRun}

	completed, stateOut, err := openMigrateState(opts.StateFile, opts.DryRun)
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

			// Fast path: key already recorded in resume state file (0 remote requests unless DeleteSource is requested).
			if _, seen := completed[key]; seen {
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
				if !opts.DryRun {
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

			if stErr := recordState(key); stErr != nil {
				mu.Lock()
				report.Errors = append(report.Errors, fmt.Sprintf("%s: persist state: %v", key, stErr))
				mu.Unlock()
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

// verifyAndDeleteSource confirms the destination copy exists with matching byte length (and
// sha256 integrity for content-addressed keys when verifySHA256 is enabled and the object was not
// just uploaded and verified in this run) before deleting the source copy.
func verifyAndDeleteSource(
	ctx context.Context,
	src, dst Store,
	key string,
	srcMeta ObjectMeta,
	verifySHA256 bool,
	justVerifiedCopy bool,
) error {
	dstMeta, err := dst.Head(ctx, key)
	if err != nil {
		return fmt.Errorf("verify destination before deleting source: %w", err)
	}
	if srcMeta.Size >= 0 && dstMeta.Size != srcMeta.Size {
		return fmt.Errorf("refusing to delete source: destination size %d != source size %d", dstMeta.Size, srcMeta.Size)
	}
	if verifySHA256 && !justVerifiedCopy {
		if wantDigest, ok := SHA256FromContentKey(key); ok {
			rc, err := dst.Get(ctx, key)
			if err != nil {
				return fmt.Errorf("read destination to verify sha256 before delete: %w", err)
			}
			h := sha256.New()
			_, copyErr := io.Copy(h, rc)
			closeErr := rc.Close()
			if copyErr != nil {
				return fmt.Errorf("verify destination sha256 before delete: %w", copyErr)
			}
			if closeErr != nil {
				return fmt.Errorf("verify destination sha256 close: %w", closeErr)
			}
			if got := hex.EncodeToString(h.Sum(nil)); got != wantDigest {
				return fmt.Errorf("refusing to delete source: destination sha256 %s != expected %s", got, wantDigest)
			}
		}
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

func openMigrateState(path string, dryRun bool) (map[string]struct{}, *os.File, error) {
	completed := map[string]struct{}{}
	path = strings.TrimSpace(path)
	if path == "" {
		return completed, nil, nil
	}
	if f, err := os.Open(path); err == nil {
		scanner := bufio.NewScanner(f)
		// Keys can be up to a few KiB; allow 64 KiB lines.
		scanner.Buffer(make([]byte, 4096), 64*1024)
		for scanner.Scan() {
			line := strings.TrimSpace(scanner.Text())
			if line == "" || strings.HasPrefix(line, "#") {
				continue
			}
			completed[line] = struct{}{}
		}
		scanErr := scanner.Err()
		_ = f.Close()
		if scanErr != nil {
			return nil, nil, fmt.Errorf("read migrate state file: %w", scanErr)
		}
	} else if !os.IsNotExist(err) {
		return nil, nil, fmt.Errorf("open migrate state file: %w", err)
	}

	if dryRun {
		return completed, nil, nil
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, nil, fmt.Errorf("prepare migrate state dir: %w", err)
	}
	out, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return nil, nil, fmt.Errorf("open migrate state file for append: %w", err)
	}
	return completed, out, nil
}
