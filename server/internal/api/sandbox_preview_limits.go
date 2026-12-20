package api

import (
	"context"
	"sync"
	"time"
)

// PreviewQuotas holds aggregate storage, count, creation-rate, and proxy concurrency budgets
// (M-6) to prevent an active turn or viewer flood from exhausting storage or proxy resources.
type PreviewQuotas struct {
	MaxActivePerThread         int
	MaxActivePerWorkspace      int
	MaxWorkspaceHTMLBytes      int64
	CreateRateMax              int
	CreateRateWindow           time.Duration
	MaxConcurrentPerPreview    int
	MaxConcurrentPerWorkspace  int
	MaxWebSocketsPerPreview    int
	RevokedRowRetention        time.Duration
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
		RevokedRowRetention:       30 * 24 * time.Hour,
	}
}

type previewLimiter struct {
	mu           sync.Mutex
	quotas       PreviewQuotas
	createEvents map[string][]time.Time // workspaceID -> recent expose timestamps
	perPreview   map[string]int         // previewID -> active HTTP+WS proxy streams
	perWorkspace map[string]int         // workspaceID -> active HTTP+WS proxy streams
	wsPerPreview map[string]int         // previewID -> active WS proxy streams
}

func newPreviewLimiter(q PreviewQuotas) *previewLimiter {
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

// AllowCreate enforces a sliding-window creation rate limit per workspace.
// Returns (allowed, retryAfterSeconds).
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

// AcquireStream reserves one concurrent proxy slot for previewID/workspaceID (and a WebSocket
// slot when isWS is true). Returns a release closure and ok=true, or (nil, false) on cap breach.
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

// gcOrphanPreviewBlob deletes blobKey from s.blobs under the cross-replica DB advisory blob lock
// if and only if zero active (non-revoked) sandbox_previews rows still reference it.
func (s *Server) gcOrphanPreviewBlob(ctx context.Context, blobKey string) {
	if s.db == nil || s.blobs == nil || blobKey == "" {
		return
	}
	_ = s.db.WithBlobLock(ctx, blobKey, func(lockCtx context.Context) error {
		n, err := s.db.CountSandboxPreviewsByBlobKey(lockCtx, blobKey)
		if err != nil || n > 0 {
			return err
		}
		_ = s.blobs.Delete(lockCtx, blobKey)
		return nil
	})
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
