package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/auth"
)

// TON-388: every way in answers a finished turn's token with 401 turn_ended, and does nothing.
func TestEndedTurnTokenIsRefusedWithItsReason(t *testing.T) {
	f := newSessionFixture(t)
	tok, err := f.authSvc.IssueTurnToken(f.ctx, f.aliceWS.ID, "th", "turn", "", "", time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	f.authSvc.RevokeTurnToken(f.ctx, tok)
	ask := func(method, path, token string) (int, string, string) {
		req := httptest.NewRequest(method, path, strings.NewReader("{}"))
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		f.router.ServeHTTP(rec, req)
		var body struct{ Code, Message string }
		_ = json.Unmarshal(rec.Body.Bytes(), &body)
		return rec.Code, body.Code, body.Message
	}
	for _, c := range [][2]string{{"GET", "/api/auth/whoami"}, {"GET", "/api/threads"}, {"POST", "/api/threads"}, {"POST", "/api/github/credential"}, {"GET", "/ws/events"}} {
		if status, code, msg := ask(c[0], c[1], tok); status != http.StatusUnauthorized || code != "turn_ended" || msg != auth.TurnEndedMessage {
			t.Errorf("%s %s: %d %q %q", c[0], c[1], status, code, msg)
		}
		if status, code, msg := ask(c[0], c[1], auth.TurnTokenPrefix+"neverissued"); status != http.StatusUnauthorized || code != "unauthorized" || !strings.Contains(msg, "invalid or unknown token") {
			t.Errorf("%s %s with a token nobody issued: %d %q %q", c[0], c[1], status, code, msg)
		}
	}
}
