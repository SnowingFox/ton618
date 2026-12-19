package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"log"
	"strings"
	"time"

	"github.com/SnowingFox/ton618/server/internal/blobstore"
	"github.com/SnowingFox/ton618/server/internal/config"
)

const storageUsage = `usage: ton618-server storage <command> [flags]

Manage the unified object storage provider (local | s3: Cloudflare R2, AWS S3).

Commands:
  health   [--json]                Check configured storage provider connectivity
  migrate  [flags]                 Copy local blobs to the configured S3/R2 bucket (idempotent, resumable)

Migrate flags:
  --from-dir <path>      Local source directory (default: TON618_STORAGE_LOCAL_DIR / TON618_BLOB_DIR)
  --prefix <prefix>      Only migrate keys starting with this prefix
  --concurrency <n>      Parallel copy workers (default: 4)
  --state-file <path>    Checkpoint file recording migrated keys for fast resume
  --verify-sha256        Verify content-addressed sha256 hashes before uploading (default: true)
  --dry-run              Plan without uploading anything
  --delete-source        Remove local copies after verified transfer (default: false)
  --json                 Print summary as JSON
`

func openStorageProvider(sc config.StorageConfig) (blobstore.Store, error) {
	return blobstore.Open(blobstore.OpenConfig{
		Driver:   sc.Driver,
		LocalDir: sc.LocalDir,
		S3: blobstore.S3Config{
			Endpoint:        sc.S3.Endpoint,
			Region:          sc.S3.Region,
			Bucket:          sc.S3.Bucket,
			KeyPrefix:       sc.S3.KeyPrefix,
			AccessKeyID:     sc.S3.AccessKeyID,
			SecretAccessKey: sc.S3.SecretAccessKey,
			SessionToken:    sc.S3.SessionToken,
			ForcePathStyle:  sc.S3.ForcePathStyle,
			AccountID:       sc.S3.AccountID,
			PartSizeBytes:   sc.S3.PartSizeBytes,
		},
	})
}

func logStorageProvider(logger *log.Logger, store blobstore.Store) {
	if logger == nil || store == nil {
		return
	}
	info := store.Info()
	if info.Driver == blobstore.DriverLocal {
		logger.Printf("storage provider: local (root=%s)", info.Root)
		return
	}
	prefixNote := ""
	if info.Prefix != "" {
		prefixNote = ", prefix=" + info.Prefix
	}
	logger.Printf("storage provider: %s (provider=%s, bucket=%s%s, region=%s, endpoint=%s)",
		info.Driver, info.Provider, info.Bucket, prefixNote, info.Region, info.Endpoint)
}

// runStorageCommand executes `ton618-server storage <health|migrate>` (TON-221).
func runStorageCommand(args []string, cfg config.Config, stdout, stderr io.Writer) int {
	if len(args) == 0 || args[0] == "-h" || args[0] == "--help" || args[0] == "help" {
		fmt.Fprint(stderr, storageUsage)
		return 2
	}
	switch args[0] {
	case "health":
		return runStorageHealthCommand(args[1:], cfg, stdout, stderr)
	case "migrate":
		return runStorageMigrateCommand(args[1:], cfg, stdout, stderr)
	default:
		fmt.Fprintf(stderr, "storage: unknown command %q\n\n%s", args[0], storageUsage)
		return 2
	}
}

func runStorageHealthCommand(args []string, cfg config.Config, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("storage health", flag.ContinueOnError)
	fs.SetOutput(stderr)
	asJSON := fs.Bool("json", false, "output JSON")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	store, err := openStorageProvider(cfg.Storage)
	if err != nil {
		fmt.Fprintf(stderr, "storage health: %v\n", err)
		return 1
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	res := store.Health(ctx)
	if *asJSON {
		enc := json.NewEncoder(stdout)
		enc.SetIndent("", "  ")
		_ = enc.Encode(res)
	} else {
		state := "ok"
		if !res.OK {
			state = "unhealthy"
		}
		target := res.Info.Root
		if res.Info.Driver == blobstore.DriverS3 {
			target = res.Info.Bucket
			if res.Info.Prefix != "" {
				target += "/" + res.Info.Prefix
			}
		}
		fmt.Fprintf(stdout, "storage: %s (%s/%s, target=%s, latency=%dms)\n",
			state, res.Info.Driver, res.Info.Provider, target, res.LatencyMS)
		if res.Error != "" {
			fmt.Fprintf(stderr, "error: %s\n", res.Error)
		}
	}
	if !res.OK {
		return 1
	}
	return 0
}

func runStorageMigrateCommand(args []string, cfg config.Config, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("storage migrate", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fromDir := fs.String("from-dir", cfg.Storage.LocalDir, "local source directory")
	prefix := fs.String("prefix", "", "optional key prefix filter")
	concurrency := fs.Int("concurrency", 4, "parallel copy workers")
	stateFile := fs.String("state-file", "", "checkpoint file for resumable migration")
	verifySHA := fs.Bool("verify-sha256", true, "verify content-addressed sha256 hashes before uploading")
	dryRun := fs.Bool("dry-run", false, "plan without uploading anything")
	deleteSource := fs.Bool("delete-source", false, "delete local copies after verified transfer")
	asJSON := fs.Bool("json", false, "output summary JSON")
	if err := fs.Parse(args); err != nil {
		return 2
	}

	srcDir := config.ExpandHome(strings.TrimSpace(*fromDir))
	if srcDir == "" {
		fmt.Fprintln(stderr, "storage migrate: --from-dir is required")
		return 2
	}
	if blobstore.NormalizeDriver(cfg.Storage.Driver) == blobstore.DriverLocal {
		dstDir := config.ExpandHome(strings.TrimSpace(cfg.Storage.LocalDir))
		if dstDir != "" {
			if err := blobstore.ValidateLocalMigrationRoots(srcDir, dstDir); err != nil {
				fmt.Fprintf(stderr, "storage migrate: %v (set TON618_STORAGE_DRIVER=s3 and S3/R2 env vars)\n", err)
				return 2
			}
		}
	}
	src, err := blobstore.NewLocalFS(srcDir)
	if err != nil {
		fmt.Fprintf(stderr, "storage migrate: open source %s: %v\n", srcDir, err)
		return 1
	}

	dst, err := openStorageProvider(cfg.Storage)
	if err != nil {
		fmt.Fprintf(stderr, "storage migrate: open destination: %v\n", err)
		return 1
	}
	if dst.Kind() == blobstore.DriverLocal {
		if err := blobstore.ValidateLocalMigrationRoots(src.Root(), dst.Info().Root); err != nil {
			fmt.Fprintf(stderr, "storage migrate: %v (set TON618_STORAGE_DRIVER=s3 and S3/R2 env vars)\n", err)
			return 2
		}
	}

	ctx := context.Background()
	if !*dryRun {
		healthCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
		h := dst.Health(healthCtx)
		cancel()
		if !h.OK {
			fmt.Fprintf(stderr, "storage migrate: destination health check failed: %s\n", h.Error)
			return 1
		}
	}

	report, migErr := blobstore.Migrate(ctx, src, dst, blobstore.MigrateOptions{
		Prefix:       *prefix,
		Concurrency:  *concurrency,
		DryRun:       *dryRun,
		VerifySHA256: *verifySHA,
		DeleteSource: *deleteSource,
		StateFile:    strings.TrimSpace(*stateFile),
		OnProgress: func(p blobstore.MigrateProgress) {
			if *asJSON {
				return
			}
			if p.Err != nil {
				fmt.Fprintf(stderr, "[%d/%d] FAILED %s: %v\n", p.Done, p.Total, p.Key, p.Err)
				return
			}
			if p.Done == p.Total || p.Done%50 == 0 || p.Total <= 20 {
				fmt.Fprintf(stderr, "[%d/%d] %s %s (%d bytes)\n", p.Done, p.Total, p.Action, p.Key, p.Bytes)
			}
		},
	})

	if *asJSON {
		enc := json.NewEncoder(stdout)
		enc.SetIndent("", "  ")
		_ = enc.Encode(report)
	} else if report.DryRun {
		fmt.Fprintf(stdout, "dry-run complete: %d total, %d to copy (%d bytes), %d already present (%d bytes)\n",
			report.TotalKeys, report.PlannedKeys, report.BytesPlanned, report.SkippedKeys, report.BytesSkipped)
	} else {
		fmt.Fprintf(stdout, "migration complete: %d total, %d copied (%d bytes), %d skipped (%d bytes), %d deleted, %d failed\n",
			report.TotalKeys, report.CopiedKeys, report.BytesCopied, report.SkippedKeys, report.BytesSkipped, report.DeletedKeys, report.FailedKeys)
	}

	if migErr != nil {
		fmt.Fprintf(stderr, "storage migrate: %v\n", migErr)
		return 1
	}
	return 0
}
