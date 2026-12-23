package api

import (
	"context"
	"errors"
	"log"
	"time"

	"github.com/SnowingFox/ton618/server/internal/blobstore"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/errkind"
)

// DefaultAttachmentQuotaBytes is the fallback per-workspace uploaded attachment storage quota (10 GiB)
// used when Config.AttachmentQuotaBytes is left at its zero value (TON-276).
const DefaultAttachmentQuotaBytes int64 = 10 << 30

func (s *Server) attachmentWorkspaceQuotaBytes() int64 {
	if s.cfg.AttachmentQuotaBytes > 0 {
		return s.cfg.AttachmentQuotaBytes
	}
	if s.cfg.AttachmentQuotaBytes < 0 {
		return 0
	}
	return DefaultAttachmentQuotaBytes
}

// CleanupOrphanAttachments removes unattached uploads older than ttl AND any historical attachment
// rows pointing at threads that no longer exist, from both blobstore and DB. Returns the number of
// cleaned records.
func (s *Server) CleanupOrphanAttachments(ctx context.Context, ttl time.Duration) (int, error) {
	if s.db == nil || s.blobs == nil {
		return 0, nil
	}
	if ttl <= 0 {
		ttl = OrphanAttachmentTTL
	}
	cutoff := time.Now().UTC().Add(-ttl)
	total := 0
	for {
		orphans, err := s.db.ListOrphanUploadedAttachments(ctx, cutoff, 100)
		if err != nil {
			return total, err
		}
		if len(orphans) == 0 {
			break
		}
		progressed := 0
		for _, row := range orphans {
			if ctx.Err() != nil {
				return total, ctx.Err()
			}
			err := s.db.DeleteUnattachedUploadedAttachmentWithBlobLock(ctx, row.ID, row.BlobKey, func(lockCtx context.Context) error {
				if delErr := s.blobs.Delete(lockCtx, row.BlobKey); delErr != nil && !errors.Is(delErr, blobstore.ErrNotFound) {
					return delErr
				}
				return nil
			})
			if err != nil && !errors.Is(err, db.ErrNotFound) {
				if !errors.Is(err, db.ErrAttachmentInUse) {
					log.Printf("attachments: orphan cleanup deferred for %s: %s", row.ID, errkind.Of(err))
				}
				continue
			}
			total++
			progressed++
		}
		if progressed == 0 {
			break
		}
	}
	dangling, err := s.cleanupDanglingThreadAttachments(ctx)
	total += dangling
	return total, err
}

func (s *Server) cleanupDanglingThreadAttachments(ctx context.Context) (int, error) {
	total := 0
	for {
		dangling, err := s.db.ListDanglingThreadAttachments(ctx, 100)
		if err != nil {
			return total, err
		}
		if len(dangling) == 0 {
			return total, nil
		}
		progressed := 0
		for _, row := range dangling {
			if ctx.Err() != nil {
				return total, ctx.Err()
			}
			err := s.db.DeleteDanglingThreadAttachmentWithBlobLock(ctx, row.ID, row.BlobKey, func(lockCtx context.Context) error {
				if delErr := s.blobs.Delete(lockCtx, row.BlobKey); delErr != nil && !errors.Is(delErr, blobstore.ErrNotFound) {
					return delErr
				}
				return nil
			})
			if err != nil && !errors.Is(err, db.ErrNotFound) {
				if !errors.Is(err, db.ErrAttachmentInUse) {
					log.Printf("attachments: dangling cleanup deferred for %s: %s", row.ID, errkind.Of(err))
				}
				continue
			}
			total++
			progressed++
		}
		if progressed == 0 {
			return total, nil
		}
	}
}

// StartAttachmentCleanup runs periodic garbage collection for orphaned uploaded attachments until ctx is cancelled.
func (s *Server) StartAttachmentCleanup(ctx context.Context) {
	if s.db == nil || s.blobs == nil {
		return
	}
	go func() {
		sweep := func() {
			sweepCtx, cancel := context.WithTimeout(ctx, 2*time.Minute)
			defer cancel()
			if n, err := s.CleanupOrphanAttachments(sweepCtx, OrphanAttachmentTTL); err != nil {
				log.Printf("attachments: orphan cleanup error: %s", errkind.Of(err))
			} else if n > 0 {
				log.Printf("attachments: cleaned %d orphaned upload(s)", n)
			}
			s.sweepOrphanPreviewBlobsScheduled(sweepCtx)
		}
		// Run a first sweep shortly after boot, then hourly.
		initial := time.NewTimer(2 * time.Minute)
		defer initial.Stop()
		select {
		case <-ctx.Done():
			return
		case <-initial.C:
			sweep()
		}
		ticker := time.NewTicker(OrphanAttachmentSweepInterval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				sweep()
			}
		}
	}()
}
