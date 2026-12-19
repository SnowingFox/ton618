package api

import (
	"context"
	"net/http"
	"time"

	"github.com/SnowingFox/ton618/server/internal/blobstore"
)

const (
	storageHealthCacheTTL = 30 * time.Second
	storageHealthTimeout  = 3 * time.Second
)

// publicStorageHealth is the minimal, secret-free storage summary exposed on unauthenticated
// GET /api/health. Internal paths, bucket names, and endpoints stay on authenticated /api/admin/storage.
type publicStorageHealth struct {
	OK          bool   `json:"ok"`
	Driver      string `json:"driver"`
	Provider    string `json:"provider"`
	Presignable bool   `json:"presignable"`
	LatencyMS   int64  `json:"latencyMs"`
	Error       string `json:"error,omitempty"`
}

// adminStorageStatus is the full operational storage summary returned by GET /api/admin/storage.
// Never contains credentials, access keys, secret keys, or session tokens.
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

// checkStorageHealth returns the storage backend health, caching healthy results briefly so
// high-frequency /api/health probes do not inflate S3/R2 Class B HeadBucket requests.
func (s *Server) checkStorageHealth(ctx context.Context, fresh bool) (blobstore.HealthResult, bool) {
	if s.blobs == nil {
		return blobstore.HealthResult{}, false
	}
	if !fresh {
		s.storageMu.Lock()
		if !s.storageAt.IsZero() && s.storageLast.OK && time.Since(s.storageAt) < storageHealthCacheTTL {
			cached := s.storageLast
			s.storageMu.Unlock()
			return cached, true
		}
		s.storageMu.Unlock()
	}

	checkCtx, cancel := context.WithTimeout(ctx, storageHealthTimeout)
	defer cancel()
	res := s.blobs.Health(checkCtx)

	s.storageMu.Lock()
	s.storageLast = res
	s.storageAt = time.Now()
	s.storageMu.Unlock()
	return res, true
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
// Route: GET /api/admin/storage (protected by requireAdmin)
func (s *Server) handleAdminStorage(w http.ResponseWriter, r *http.Request) {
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
