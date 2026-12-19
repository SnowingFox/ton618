package api

import (
	"context"
	"net/http"
	"time"

	"github.com/SnowingFox/ton618/server/internal/blobstore"
)

const (
	storageHealthCacheTTL      = 30 * time.Second
	storageHealthErrorCacheTTL = 5 * time.Second
	storageHealthTimeout       = 1500 * time.Millisecond
)

// publicStorageHealth is the minimal, secret-free storage summary exposed on unauthenticated
// GET /api/health. Internal paths, bucket names, and endpoints stay on operator-only /api/admin/storage.
type publicStorageHealth struct {
	OK          bool   `json:"ok"`
	Driver      string `json:"driver"`
	Provider    string `json:"provider"`
	Presignable bool   `json:"presignable"`
	LatencyMS   int64  `json:"latencyMs"`
	Error       string `json:"error,omitempty"`
}

// adminStorageStatus is the full operational storage summary returned by GET /api/admin/storage.
// Operator-only; never contains credentials, access keys, secret keys, or session tokens.
type adminStorageStatus struct {
	Configured      bool   `json:"configured"`
	OK              bool   `json:"ok"`
	Driver          string `json:"driver"`
	Provider        string `json:"provider"`
	Bucket          string `json:"bucket,omitempty"`
	Prefix          string `json:"prefix,omitempty"`
	Endpoint        string `json:"endpoint,omitempty"`
	Region          string `json:"region,omitempty"`
	Root            string `json:"root,omitempty"`
	Presignable     bool   `json:"presignable"`
	PresignRedirect bool   `json:"presignRedirect"`
	LatencyMS       int64  `json:"latencyMs"`
	Error           string `json:"error,omitempty"`
	CheckedAt       string `json:"checkedAt,omitempty"`
}

// checkStorageHealth returns the storage backend health with short TTL caching (30s for healthy,
// 5s for unhealthy) and singleflight deduplication so bursts of /api/health polls never amplify
// S3/R2 Class B HeadBucket requests or stall health probes during backend outages.
// Only authenticated operator endpoints should pass fresh=true.
func (s *Server) checkStorageHealth(ctx context.Context, fresh bool) (blobstore.HealthResult, bool) {
	if s.blobs == nil {
		return blobstore.HealthResult{}, false
	}

	for {
		s.storageMu.Lock()
		if !fresh && !s.storageAt.IsZero() {
			ttl := storageHealthErrorCacheTTL
			if s.storageLast.OK {
				ttl = storageHealthCacheTTL
			}
			if time.Since(s.storageAt) < ttl {
				cached := s.storageLast
				s.storageMu.Unlock()
				return cached, true
			}
		}
		if s.storageInFlight != nil {
			waitCh := s.storageInFlight
			s.storageMu.Unlock()
			select {
			case <-waitCh:
				// The in-flight probe just populated s.storageLast; return it on the next iteration.
				fresh = false
				continue
			case <-ctx.Done():
				return blobstore.HealthResult{
					OK:        false,
					Info:      s.blobs.Info(),
					Error:     "storage health check timed out",
					CheckedAt: time.Now().UTC(),
				}, true
			}
		}
		done := make(chan struct{})
		s.storageInFlight = done
		s.storageMu.Unlock()

		// Detach from a single caller's cancellation so coalesced waiters still receive the result,
		// bounded strictly by storageHealthTimeout.
		checkCtx, cancel := context.WithTimeout(context.Background(), storageHealthTimeout)
		res := s.blobs.Health(checkCtx)
		cancel()

		s.storageMu.Lock()
		s.storageLast = res
		s.storageAt = time.Now()
		s.storageInFlight = nil
		close(done)
		s.storageMu.Unlock()
		return res, true
	}
}

func sanitizePublicStorageHealth(res blobstore.HealthResult) publicStorageHealth {
	out := publicStorageHealth{
		OK:          res.OK,
		Driver:      res.Info.Driver,
		Provider:    res.Info.Provider,
		Presignable: res.Info.Presignable,
		LatencyMS:   res.LatencyMS,
	}
	if !res.OK {
		out.Error = "storage unavailable"
	}
	return out
}

// handleAdminStorage returns the active storage provider details and runs a fresh live health check.
//
// Route: GET /api/admin/storage (requireAdmin + requireBillingOperator: global infrastructure
// details such as bucket, endpoint, and local filesystem root are operator-only in multi-tenant jwt mode).
func (s *Server) handleAdminStorage(w http.ResponseWriter, r *http.Request) {
	if !s.requireBillingOperator(w, r) {
		return
	}
	if s.blobs == nil {
		writeJSON(w, http.StatusOK, adminStorageStatus{
			Configured: false,
			OK:         false,
			Error:      "storage provider is not configured",
		})
		return
	}
	res, _ := s.checkStorageHealth(r.Context(), true)
	writeJSON(w, http.StatusOK, adminStorageStatus{
		Configured:      true,
		OK:              res.OK,
		Driver:          res.Info.Driver,
		Provider:        res.Info.Provider,
		Bucket:          res.Info.Bucket,
		Prefix:          res.Info.Prefix,
		Endpoint:        res.Info.Endpoint,
		Region:          res.Info.Region,
		Root:            res.Info.Root,
		Presignable:     res.Info.Presignable,
		PresignRedirect: s.cfg.Storage.PresignRedirect,
		LatencyMS:       res.LatencyMS,
		Error:           res.Error,
		CheckedAt:       res.CheckedAt.UTC().Format(time.RFC3339Nano),
	})
}
