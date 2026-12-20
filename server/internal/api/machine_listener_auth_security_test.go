package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/config"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/kv"
)

// TestMachineListenerBlocksAuthAndInviteLinkRoutes (TON-268):
// The untrusted machine listener (TON618_MACHINE_ADDR) must block /api/auth/password/*,
// /api/auth/sessions*, /api/invite-links/*, and all other /api/auth/* routes except
// /api/auth/whoami. handlePasswordLogin and handlePasswordChange must also reject
// auth.OnUntrustedListener(r) directly as defense in depth.
func TestMachineListenerBlocksAuthAndInviteLinkRoutes(t *testing.T) {
	store := openAPITestDB(t)
	suffix := uuid.NewString()[:8]
	user := "mluser" + suffix
	createPasswordUser(t, store, user, user+"@example.com", "machine-secret-pass")

	cfg := config.Config{
		Addr:           "127.0.0.1:8000",
		AuthMode:       "jwt",
		PublicURL:      "https://ton618.example.com",
		PasswordSignIn: true,
	}
	kvMem := kv.NewMemory()
	authSvc := auth.NewService(store, kvMem, cfg, auth.Options{})
	authSvc.SetSessionStore(store)
	srv := NewServer(Dependencies{Config: cfg, DB: store, Auth: authSvc, KV: kvMem})
	mainRouter := srv.Router()
	machineHandler := srv.MachineHandler(mainRouter)

	turnTok, err := authSvc.IssueTurnToken(context.Background(), db.DefaultWorkspaceID, "th-ml", "tu-ml", "", "", time.Hour)
	if err != nil {
		t.Fatalf("issue turn token: %v", err)
	}

	loginBody := `{"username":"` + user + `","password":"machine-secret-pass"}`

	// 1. MachineHandler must return 404 for every /api/auth/* (except /api/auth/whoami) and
	// /api/invite-links/* route, even with valid credentials or a turn token.
	blocked := []struct {
		name, method, path, body, token string
	}{
		{"password login", http.MethodPost, "/api/auth/password/login", loginBody, ""},
		{"password change", http.MethodPost, "/api/auth/password/change", `{"currentPassword":"x","newPassword":"yyyyyyyyyy"}`, turnTok},
		{"sessions list", http.MethodGet, "/api/auth/sessions", "", turnTok},
		{"sessions revoke one", http.MethodDelete, "/api/auth/sessions/sess-1", "", turnTok},
		{"sessions revoke others", http.MethodPost, "/api/auth/sessions/revoke-others", `{}`, turnTok},
		{"auth providers", http.MethodGet, "/api/auth/providers", "", ""},
		{"auth me", http.MethodGet, "/api/auth/me", "", turnTok},
		{"auth root", http.MethodGet, "/api/auth", "", turnTok},
		{"auth whoami trailing slash", http.MethodGet, "/api/auth/whoami/", "", turnTok},
		{"invite-links lookup", http.MethodPost, "/api/invite-links/lookup", `{"token":"inv_abc"}`, turnTok},
		{"invite-links accept", http.MethodPost, "/api/invite-links/accept", `{"token":"inv_abc"}`, turnTok},
		{"invite-links root", http.MethodPost, "/api/invite-links", `{}`, turnTok},
		{"invitations pending", http.MethodGet, "/api/invitations/pending", "", turnTok},
		{"encoded password login", http.MethodPost, "/api/auth/%70assword/login", loginBody, ""},
		{"encoded invite-links accept", http.MethodPost, "/api/invite-links/%61ccept", `{"token":"inv_abc"}`, turnTok},
	}
	for _, tc := range blocked {
		req := httptest.NewRequest(tc.method, tc.path, strings.NewReader(tc.body))
		req.RemoteAddr = "127.0.0.1:41234"
		req.Host = "host.docker.internal:8671"
		if tc.body != "" {
			req.Header.Set("Content-Type", "application/json")
		}
		if tc.token != "" {
			req.Header.Set("Authorization", "Bearer "+tc.token)
		}
		rec := httptest.NewRecorder()
		machineHandler.ServeHTTP(rec, req)
		if rec.Code != http.StatusNotFound {
			t.Fatalf("SECURITY VIOLATION: machine listener %s (%s %s) returned %d, want 404 (body=%s)", tc.name, tc.method, tc.path, rec.Code, rec.Body.String())
		}
		if len(rec.Result().Cookies()) != 0 {
			t.Fatalf("SECURITY VIOLATION: machine listener %s set cookies", tc.name)
		}
	}

	// 2. /api/auth/whoami MUST still work on the machine listener with a valid turn token.
	whoamiReq := httptest.NewRequest(http.MethodGet, "/api/auth/whoami", nil)
	whoamiReq.RemoteAddr = "127.0.0.1:41234"
	whoamiReq.Host = "host.docker.internal:8671"
	whoamiReq.Header.Set("Authorization", "Bearer "+turnTok)
	whoamiRec := httptest.NewRecorder()
	machineHandler.ServeHTTP(whoamiRec, whoamiReq)
	if whoamiRec.Code != http.StatusOK {
		t.Fatalf("machine listener /api/auth/whoami with turn token: got %d, want 200 (%s)", whoamiRec.Code, whoamiRec.Body.String())
	}

	// 3. Defense in depth: even if mainRouter is wrapped directly in auth.UntrustedListener
	// (bypassing MachineHandler's path filter), handlePasswordLogin MUST reject OnUntrustedListener.
	untrustedDirect := auth.UntrustedListener(mainRouter)
	directReq := httptest.NewRequest(http.MethodPost, "/api/auth/password/login", strings.NewReader(loginBody))
	directReq.RemoteAddr = "127.0.0.1:41234"
	directReq.Host = "ton618.example.com"
	directReq.Header.Set("Content-Type", "application/json")
	directRec := httptest.NewRecorder()
	untrustedDirect.ServeHTTP(directRec, directReq)
	if directRec.Code != http.StatusNotFound {
		t.Fatalf("SECURITY VIOLATION: handlePasswordLogin accepted request on auth.UntrustedListener: %d %s", directRec.Code, directRec.Body.String())
	}
	if len(directRec.Result().Cookies()) != 0 {
		t.Fatal("SECURITY VIOLATION: handlePasswordLogin set session cookie on auth.UntrustedListener")
	}

	// 4. Sanity check: the same valid password login still succeeds on the main (trusted) listener.
	mainReq := httptest.NewRequest(http.MethodPost, "/api/auth/password/login", strings.NewReader(loginBody))
	mainReq.RemoteAddr = "203.0.113.10:41234"
	mainReq.Host = "ton618.example.com"
	mainReq.Header.Set("Content-Type", "application/json")
	mainRec := httptest.NewRecorder()
	mainRouter.ServeHTTP(mainRec, mainReq)
	if mainRec.Code != http.StatusOK {
		t.Fatalf("main listener password login broke: %d %s", mainRec.Code, mainRec.Body.String())
	}
}
