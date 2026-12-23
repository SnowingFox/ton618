package api

import (
	"context"
	"errors"
	"log"
	"sync"
	"time"

	"github.com/SnowingFox/ton618/server/internal/blobstore"
	"github.com/SnowingFox/ton618/server/internal/errkind"
)

// PreviewQuotas holds aggregate storage, count, creation-rate, proxy concurrency, and WebSocket
// lifetime budgets (M-1, M-2, M-5, M-6).
type PreviewQuotas struct {
	MaxActivePerThread        int
	MaxActivePerWorkspace     int
	MaxWorkspaceHTMLBytes     int64
	CreateRateMax             int
	CreateRateWindow          time.Duration
	MaxConcurrentPerPreview   int
	MaxConcurrentPerWorkspace int
	MaxWebSocketsPerPreview   int
	WSIdleTimeout             time.Duration // app-data idle timeout (never reset by keepalive Pongs)
	WSMaxLifetime             time.Duration // hard ceiling regardless of traffic
	WSPingPeriod              time.Duration
	RevokedRowRetention       time.Duration
}

// DefaultPreviewQuotas returns the production resource budgets for sandbox previews.
func DefaultPreviewQuotas() PreviewQuotas {
	return PreviewQuotas{
		MaxActivePerThread:        20,
		MaxActivePerWorkspace:     200,
		MaxWorkspaceHTMLBytes:     200 << 20, // 200 MiB total active HTML snapshots per workspace
		CreateRateMax:             20,        // max 20 preview exposures per workspace per 5m window
		CreateRateWindow:          5 * time.Minute,
		MaxConcurrentPerPreview:   32,
		MaxConcurrentPerWorkspace: 128,
		MaxWebSocketsPerPreview:   8,
		WSIdleTimeout:             10 * time.Minute,
		WSMaxLifetime:             2 * time.Hour,
		WSPingPeriod:              30 * time.Second,
		RevokedRowRetention:       30 * 24 * time.Hour,
	}
}

type previewLimiter struct {
	mu           sync.Mutex
	quotas       PreviewQuotas
	createEvents map[string][]time.Time // fallback local sliding window when kv store is nil
	perPreview   map[string]int         // previewID -> active HTTP+WS proxy/blob streams
	perWorkspace map[string]int         // workspaceID -> active HTTP+WS proxy/blob streams
	wsPerPreview map[string]int         // previewID -> active WS proxy streams
}

func newPreviewLimiter(q PreviewQuotas) *previewLimiter {
	if q.WSIdleTimeout <= 0 {
		q.WSIdleTimeout = 10 * time.Minute
	}
	if q.WSMaxLifetime <= 0 {
		q.WSMaxLifetime = 2 * time.Hour
	}
	if q.WSPingPeriod <= 0 {
		q.WSPingPeriod = 30 * time.Second
	}
	return &previewLimiter{
		quotas:       q,
		createEvents: make(map[string][]time.Time),
		perPreview:   make(map[string]int),
		perWorkspace: make(map[string]int),
		wsPerPreview: make(map[string]int),
	}
}

func (s *Server) previewLimit() *previewLimiter {
	s.previewLimitsOnce.Do(func() {
		if s.previewLimits == nil {
			s.previewLimits = newPreviewLimiter(DefaultPreviewQuotas())
		}
	})
	return s.previewLimits
}

// allowPreviewCreate enforces the workspace creation rate limit using the shared kv.Store (Redis
// across replicas when configured, else memory kv) and falls back to the local sliding window.
func (s *Server) allowPreviewCreate(ctx context.Context, workspaceID string, now time.Time) (bool, int) {
	limiter := s.previewLimit()
	maxReqs := limiter.quotas.CreateRateMax
	window := limiter.quotas.CreateRateWindow
	if maxReqs <= 0 || window <= 0 {
		return true, 0
	}
	if s.kv != nil {
		bucket := now.UTC().Unix() / int64(window.Seconds())
		key := "ton618:preview_create:" + workspaceID + ":" + time.Unix(bucket*int64(window.Seconds()), 0).UTC().Format("20060102150405")
		if n, err := s.kv.Incr(ctx, key, window); err == nil {
			if n > int64(maxReqs) {
				retry := int(window.Seconds()) - int(now.UTC().Unix()%int64(window.Seconds()))
				if retry < 1 {
					retry = 1
				}
				return false, retry
			}
			return true, 0
		}
	}
	return limiter.AllowCreate(workspaceID, now)
}

// AllowCreate enforces a local sliding-window creation rate limit per workspace.
func (l *previewLimiter) AllowCreate(workspaceID string, now time.Time) (bool, int) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.quotas.CreateRateMax <= 0 || l.quotas.CreateRateWindow <= 0 {
		return true, 0
	}
	cutoff := now.Add(-l.quotas.CreateRateWindow)
	prev := l.createEvents[workspaceID]
	kept := prev[:0]
	for _, ts := range prev {
		if ts.After(cutoff) {
			kept = append(kept, ts)
		}
	}
	if len(kept) >= l.quotas.CreateRateMax {
		l.createEvents[workspaceID] = kept
		wait := int(kept[0].Add(l.quotas.CreateRateWindow).Sub(now).Seconds()) + 1
		if wait < 1 {
			wait = 1
		}
		return false, wait
	}
	kept = append(kept, now)
	l.createEvents[workspaceID] = kept
	return true, 0
}

// AcquireStream reserves one concurrent HTTP/blob/WS slot for previewID/workspaceID.
func (l *previewLimiter) AcquireStream(workspaceID, previewID string, isWS bool) (func(), bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.quotas.MaxConcurrentPerPreview > 0 && l.perPreview[previewID] >= l.quotas.MaxConcurrentPerPreview {
		return nil, false
	}
	if l.quotas.MaxConcurrentPerWorkspace > 0 && l.perWorkspace[workspaceID] >= l.quotas.MaxConcurrentPerWorkspace {
		return nil, false
	}
	if isWS && l.quotas.MaxWebSocketsPerPreview > 0 && l.wsPerPreview[previewID] >= l.quotas.MaxWebSocketsPerPreview {
		return nil, false
	}
	l.perPreview[previewID]++
	l.perWorkspace[workspaceID]++
	if isWS {
		l.wsPerPreview[previewID]++
	}
	var once sync.Once
	release := func() {
		once.Do(func() {
			l.mu.Lock()
			defer l.mu.Unlock()
			if l.perPreview[previewID] <= 1 {
				delete(l.perPreview, previewID)
			} else {
				l.perPreview[previewID]--
			}
			if l.perWorkspace[workspaceID] <= 1 {
				delete(l.perWorkspace, workspaceID)
			} else {
				l.perWorkspace[workspaceID]--
			}
			if isWS {
				if l.wsPerPreview[previewID] <= 1 {
					delete(l.wsPerPreview, previewID)
				} else {
					l.wsPerPreview[previewID]--
				}
			}
		})
	}
	return release, true
}

// gcOrphanPreviewBlob deletes blobKey from s.blobs under the shared cross-replica DB advisory
// blob lock iff zero active rows across attachments, drive, and sandbox_previews reference it.
func (s *Server) gcOrphanPreviewBlob(ctx context.Context, blobKey string) {
	if s.db == nil || s.blobs == nil || blobKey == "" {
		return
	}
	_, _ = s.db.DeleteOrphanBlobWithLock(ctx, blobKey, func(lockCtx context.Context) error {
		if err := s.blobs.Delete(lockCtx, blobKey); err != nil && !errors.Is(err, blobstore.ErrNotFound) {
			return err
		}
		return nil
	})
}

// SweepOrphanPreviewBlobs walks `previews/` objects in blobstore and safely deletes any blob older
// than minAge with zero active DB references (covers SQL ON DELETE CASCADE of threads/workspaces
// and crashed uploads — M-3).
func (s *Server) SweepOrphanPreviewBlobs(ctx context.Context, minAge time.Duration) (int, error) {
	if s.db == nil || s.blobs == nil {
		return 0, nil
	}
	s.purgeExpiredSandboxPreviews(ctx)
	keys, err := s.blobs.List(ctx, "previews/")
	if err != nil {
		return 0, err
	}
	cutoff := time.Now().UTC().Add(-minAge)
	cleaned := 0
	for _, key := range keys {
		if ctx.Err() != nil {
			return cleaned, ctx.Err()
		}
		if minAge > 0 {
			meta, herr := s.blobs.Head(ctx, key)
			if herr != nil {
				continue
			}
			if !meta.LastModified.IsZero() && meta.LastModified.After(cutoff) {
				continue
			}
		}
		deleted, derr := s.db.DeleteOrphanBlobWithLock(ctx, key, func(lockCtx context.Context) error {
			if err := s.blobs.Delete(lockCtx, key); err != nil && !errors.Is(err, blobstore.ErrNotFound) {
				return err
			}
			return nil
		})
		if derr == nil && deleted {
			cleaned++
		}
	}
	return cleaned, nil
}

func (s *Server) sweepOrphanPreviewBlobsScheduled(ctx context.Context) {
	if n, err := s.SweepOrphanPreviewBlobs(ctx, 10*time.Minute); err != nil {
		log.Printf("previews: orphan blob sweep error: %s", errkind.Of(err))
	} else if n > 0 {
		log.Printf("previews: cleaned %d orphaned HTML blob(s)", n)
	}
}

// purgeExpiredSandboxPreviews removes revoked rows older than retention and GCs orphaned blobs.
func (s *Server) purgeExpiredSandboxPreviews(ctx context.Context) {
	if s.db == nil {
		return
	}
	retention := s.previewLimit().quotas.RevokedRowRetention
	if retention <= 0 {
		return
	}
	_, keys, err := s.db.PurgeExpiredRevokedPreviews(ctx, time.Now().UTC().Add(-retention), 200)
	if err != nil {
		return
	}
	for _, k := range keys {
		s.gcOrphanPreviewBlob(ctx, k)
	}
}
