package api

import (
	"github.com/SnowingFox/ton618/server/internal/config"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestClaudeTokenEndpointRetired(t *testing.T) {
	router := NewServer(Dependencies{Config: config.Load()}).Router()
	for _, body := range []string{`{"token":"never-echo-this"}`, `not-json`} {
		rec := httptest.NewRecorder()
		r := httptest.NewRequest("POST", "/api/model-connections/claude", strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		router.ServeHTTP(rec, r)
		if rec.Code != http.StatusGone || !strings.Contains(rec.Body.String(), "Claude Code on your computer") || strings.Contains(rec.Body.String(), "never-echo-this") {
			t.Fatalf("response %d %s", rec.Code, rec.Body.String())
		}
	}
}
