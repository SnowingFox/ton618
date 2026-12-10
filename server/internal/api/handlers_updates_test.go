package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

func TestIsNewerVersion(t *testing.T) {
	cases := []struct {
		latest  string
		current string
		want    bool
	}{
		{"0.2.0", "0.1.0", true},
		{"v0.2.0", "0.1.0", true},
		{"0.1.1", "0.1.0", true},
		{"1.0.0", "0.9.9", true},
		{"0.1.0", "0.1.0", false},
		{"0.1.0", "0.2.0", false},
		{"0.2.0", "0.2.0-rc.1", true},
		{"0.2.0-rc.2", "0.2.0-rc.1", true},
		{"0.2.0-rc.1", "0.2.0", false},
		// Dev / source builds never claim an update is available
		{"0.2.0", "dev", false},
		{"0.2.0", "0.1.0-14-gf1415e96", false},
		{"0.2.0", "0.1.0-dev", false},
		{"", "0.1.0", false},
		{"0.2.0", "", false},
	}

	for _, tc := range cases {
		if got := IsNewerVersion(tc.latest, tc.current); got != tc.want {
			t.Errorf("IsNewerVersion(%q, %q) = %v, want %v", tc.latest, tc.current, got, tc.want)
		}
	}
}

func TestUpdateCheckerEndpointsAndCache(t *testing.T) {
	var hits atomic.Int32
	gh := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		if r.URL.Path != "/repos/SnowingFox/ton618/releases/latest" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"tag_name":     "v0.2.0",
			"html_url":     "https://github.com/SnowingFox/ton618/releases/tag/v0.2.0",
			"body":         "## Highlights\n- Auto-update support",
			"published_at": "2026-12-10T00:00:00Z",
			"draft":        false,
			"prerelease":   false,
		})
	}))
	defer gh.Close()

	srv := NewServer(Dependencies{})
	srv.updates.httpClient = gh.Client()
	srv.updates.apiBaseURL = func() string { return gh.URL }
	srv.updates.repo = func() string { return "SnowingFox/ton618" }
	srv.updates.version = func() string { return "0.1.0" }
	srv.updates.cacheTTL = time.Minute

	router := srv.Router()

	// First GET hits GitHub and caches the result.
	req1 := httptest.NewRequest(http.MethodGet, "/api/updates", nil)
	rec1 := httptest.NewRecorder()
	router.ServeHTTP(rec1, req1)
	if rec1.Code != http.StatusOK {
		t.Fatalf("GET /api/updates status = %d, want 200", rec1.Code)
	}
	var info1 UpdateCheckInfo
	if err := json.Unmarshal(rec1.Body.Bytes(), &info1); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if !info1.Available || info1.LatestVersion != "0.2.0" || info1.CurrentVersion != "0.1.0" {
		t.Fatalf("unexpected info1: %+v", info1)
	}
	if hits.Load() != 1 {
		t.Fatalf("expected 1 upstream hit, got %d", hits.Load())
	}

	// Second GET serves from cache without hitting GitHub again.
	req2 := httptest.NewRequest(http.MethodGet, "/api/updates", nil)
	rec2 := httptest.NewRecorder()
	router.ServeHTTP(rec2, req2)
	if hits.Load() != 1 {
		t.Fatalf("expected cached GET (still 1 hit), got %d", hits.Load())
	}

	// POST /api/updates/check forces a fresh check.
	req3 := httptest.NewRequest(http.MethodPost, "/api/updates/check", nil)
	rec3 := httptest.NewRecorder()
	router.ServeHTTP(rec3, req3)
	if rec3.Code != http.StatusOK {
		t.Fatalf("POST /api/updates/check status = %d, want 200", rec3.Code)
	}
	if hits.Load() != 2 {
		t.Fatalf("expected forced check (2 hits), got %d", hits.Load())
	}
}

func TestUpdateCheckerHandles404Gracefully(t *testing.T) {
	gh := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.NotFound(w, nil)
	}))
	defer gh.Close()

	checker := newUpdateChecker()
	checker.httpClient = gh.Client()
	checker.apiBaseURL = func() string { return gh.URL }
	checker.repo = func() string { return "SnowingFox/ton618" }
	checker.version = func() string { return "0.1.0" }

	info := checker.Check(context.Background(), true)
	if info.Error != "" {
		t.Fatalf("expected no error on 404 (no published releases yet), got %q", info.Error)
	}
	if info.Available {
		t.Fatalf("expected available=false on 404")
	}
	if info.LatestVersion != "0.1.0" {
		t.Fatalf("expected latestVersion=0.1.0, got %q", info.LatestVersion)
	}
}

func TestUpdateCheckerRateLimitErrorNotCached(t *testing.T) {
	var hits atomic.Int32
	gh := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hits.Add(1)
		w.WriteHeader(http.StatusForbidden)
	}))
	defer gh.Close()

	checker := newUpdateChecker()
	checker.httpClient = gh.Client()
	checker.apiBaseURL = func() string { return gh.URL }
	checker.repo = func() string { return "SnowingFox/ton618" }
	checker.version = func() string { return "0.1.0" }

	info1 := checker.Check(context.Background(), false)
	if info1.Error == "" {
		t.Fatalf("expected rate-limit error message")
	}
	// Errors must not be cached so subsequent calls can recover.
	_ = checker.Check(context.Background(), false)
	if hits.Load() != 2 {
		t.Fatalf("expected error response not to be cached (2 hits), got %d", hits.Load())
	}
}
