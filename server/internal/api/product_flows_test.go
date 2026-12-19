package api

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"sync"
	"testing"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/billing"
	"github.com/SnowingFox/ton618/server/internal/config"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/kv"
)

type captureMailer struct {
	mu   sync.Mutex
	msgs []auth.MailMessage
}

func (m *captureMailer) ProviderName() string { return "test" }

func (m *captureMailer) Send(_ context.Context, msg auth.MailMessage) error {
	m.mu.Lock()
	m.msgs = append(m.msgs, msg)
	m.mu.Unlock()
	return nil
}

func (m *captureMailer) lastCode() string {
	m.mu.Lock()
	defer m.mu.Unlock()
	if len(m.msgs) == 0 {
		return ""
	}
	re := regexp.MustCompile(`\b(\d{6})\b`)
	return re.FindString(m.msgs[len(m.msgs)-1].Text)
}

func TestEmailOTPOnboardingWorkspaceInvitationsAndSkills(t *testing.T) {
	store := openAPITestDB(t)
	cfg := config.Load()
	cfg.AuthMode = "jwt"
	cfg.Stripe = config.StripeConfig{}
	kvMem := kv.NewMemory()
	authSvc := auth.NewService(store, kvMem, cfg, auth.Options{})
	authSvc.SetSessionStore(store)
	ledger := billing.NewLedger(store, billing.Options{})

	srv := NewServer(Dependencies{
		Config:  cfg,
		DB:      store,
		Auth:    authSvc,
		KV:      kvMem,
		Billing: ledger,
		Ledger:  ledger,
	})
	mailer := &captureMailer{}
	srv.mailer = mailer
	srv.otpSvc = auth.NewOTPService(store, authSvc, mailer, kvMem)
	router := srv.Router()

	postJSON := func(path string, body any, cookie *http.Cookie, csrf, wsID string) *httptest.ResponseRecorder {
		t.Helper()
		var buf bytes.Buffer
		_ = json.NewEncoder(&buf).Encode(body)
		req := httptest.NewRequest(http.MethodPost, path, &buf)
		req.Header.Set("Content-Type", "application/json")
		if cookie != nil {
			req.AddCookie(cookie)
		}
		if csrf != "" {
			req.Header.Set(auth.CSRFHeader, csrf)
		}
		if wsID != "" {
			req.Header.Set(WorkspaceHeader, wsID)
		}
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		return rec
	}

	// 1. Start Email OTP sign-in.
	aliceEmail := "otp-alice-" + randomHex(4) + "@example.com"
	bobEmail := "otp-bob-" + randomHex(4) + "@example.com"
	t.Cleanup(func() {
		c := context.Background()
		_, _ = store.Pool().Exec(c, `DELETE FROM workspaces WHERE id IN (SELECT workspace_id FROM users WHERE email = ANY($1))`, []string{aliceEmail, bobEmail})
		_, _ = store.Pool().Exec(c, `DELETE FROM users WHERE email = ANY($1)`, []string{aliceEmail, bobEmail})
		_, _ = store.Pool().Exec(c, `DELETE FROM email_verification_codes WHERE email = ANY($1)`, []string{aliceEmail, bobEmail})
	})
	rec := postJSON("/api/auth/email/start", map[string]string{"email": aliceEmail}, nil, "", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("email start: %d %s", rec.Code, rec.Body)
	}
	code := mailer.lastCode()
	if len(code) != 6 {
		t.Fatalf("expected 6-digit OTP code, got %q", code)
	}

	// 2. Wrong code is rejected.
	if rec := postJSON("/api/auth/email/verify", map[string]string{"email": aliceEmail, "code": "000000"}, nil, "", ""); rec.Code != http.StatusUnauthorized {
		t.Fatalf("wrong OTP code should return 401, got %d", rec.Code)
	}

	// 3. Valid code signs in, sets HttpOnly session cookie, returns CSRF token.
	rec = postJSON("/api/auth/email/verify", map[string]string{"email": aliceEmail, "code": code}, nil, "", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("email verify: %d %s", rec.Code, rec.Body)
	}
	var verifyResp struct {
		OK          bool   `json:"ok"`
		WorkspaceID string `json:"workspaceId"`
		CSRFToken   string `json:"csrfToken"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &verifyResp)
	var sessionCookie *http.Cookie
	for _, c := range rec.Result().Cookies() {
		if c.Name == auth.SessionCookie {
			sessionCookie = c
		}
	}
	if sessionCookie == nil || verifyResp.CSRFToken == "" || verifyResp.WorkspaceID == "" {
		t.Fatalf("missing session/csrf/workspace: cookie=%v resp=%+v", sessionCookie, verifyResp)
	}

	// 4. Forged CSRF header on cookie session is rejected with 403.
	if rec := postJSON("/api/auth/onboarding/complete", map[string]any{"displayName": "Bad"}, sessionCookie, "forged-csrf", verifyResp.WorkspaceID); rec.Code != http.StatusForbidden {
		t.Fatalf("forged CSRF header should be 403, got %d", rec.Code)
	}

	// 5. Complete onboarding with valid CSRF token + invite Bob.
	rec = postJSON("/api/auth/onboarding/complete", map[string]any{
		"workspaceKind":           "team",
		"workspaceName":           "Orbital Labs",
		"defaultThreadVisibility": "private",
		"displayName":             "Alice Orbital",
		"inviteEmails":            []string{bobEmail},
	}, sessionCookie, verifyResp.CSRFToken, verifyResp.WorkspaceID)
	if rec.Code != http.StatusOK {
		t.Fatalf("complete onboarding: %d %s", rec.Code, rec.Body)
	}

	// 6. Import local skills (one workspace-shared, one personal) and verify scoping.
	rec = postJSON("/api/skills/import", map[string]any{
		"scope": "workspace",
		"skills": []map[string]any{
			{"name": "code-review-shared", "description": "Team review", "source": "claude-code", "content": "---\nname: code-review-shared\n---\nReview PRs."},
		},
	}, sessionCookie, verifyResp.CSRFToken, verifyResp.WorkspaceID)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"imported":1`) {
		t.Fatalf("import workspace skill: %d %s", rec.Code, rec.Body)
	}
	rec = postJSON("/api/skills/import", map[string]any{
		"scope": "personal",
		"skills": []map[string]any{
			{"name": "alice-private-skill", "description": "Private", "source": "agents", "content": "---\nname: alice-private-skill\n---\nSecret."},
		},
	}, sessionCookie, verifyResp.CSRFToken, verifyResp.WorkspaceID)
	if rec.Code != http.StatusOK {
		t.Fatalf("import personal skill: %d %s", rec.Code, rec.Body)
	}

	// 7. Desktop auto-enrollment mints an idempotent personal device node + token.
	rec = postJSON("/api/devices/enroll", map[string]any{
		"name":        "Alice MacBook",
		"hostname":    "alice-mbp",
		"os":          "darwin",
		"arch":        "arm64",
		"fingerprint": "fp-alice-test-001",
	}, sessionCookie, verifyResp.CSRFToken, verifyResp.WorkspaceID)
	if rec.Code != http.StatusOK {
		t.Fatalf("enroll desktop device: %d %s", rec.Code, rec.Body)
	}
	var enroll1 struct {
		NodeID    string `json:"nodeId"`
		NodeToken string `json:"nodeToken"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &enroll1)
	if enroll1.NodeID == "" || !strings.HasPrefix(enroll1.NodeToken, auth.NodeTokenPrefix) {
		t.Fatalf("unexpected enroll result: %+v", enroll1)
	}
	// Second enroll with same fingerprint reuses the exact same NodeID.
	rec = postJSON("/api/devices/enroll", map[string]any{
		"name":        "Alice MacBook Pro",
		"hostname":    "alice-mbp",
		"os":          "darwin",
		"arch":        "arm64",
		"fingerprint": "fp-alice-test-001",
	}, sessionCookie, verifyResp.CSRFToken, verifyResp.WorkspaceID)
	var enroll2 struct {
		NodeID string `json:"nodeId"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &enroll2)
	if enroll2.NodeID != enroll1.NodeID {
		t.Fatalf("re-enroll should reuse nodeId %q, got %q", enroll1.NodeID, enroll2.NodeID)
	}

	// 8. Bob signs in via Desktop OTP handoff (galaxia:// code exchange), accepts Alice's invite,
	//    and sees the shared skill but NEVER Alice's personal skill.
	rec = postJSON("/api/auth/email/start", map[string]string{"email": bobEmail}, nil, "", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("bob email start: %d %s", rec.Code, rec.Body)
	}
	bobCode := mailer.lastCode()
	nonce := "nonce-desktop-" + randomHex(8)
	rec = postJSON("/api/auth/email/verify", map[string]string{
		"email":        bobEmail,
		"code":         bobCode,
		"desktopNonce": nonce,
	}, nil, "", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("bob desktop verify: %d %s", rec.Code, rec.Body)
	}
	var desktopVerify struct {
		DesktopURL string `json:"desktopUrl"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &desktopVerify)
	if !strings.HasPrefix(desktopVerify.DesktopURL, "galaxia://auth/callback?") {
		t.Fatalf("expected galaxia:// deep link, got %q", desktopVerify.DesktopURL)
	}
	// Extract single-use exchange code from deep link.
	_, queryPart, _ := strings.Cut(desktopVerify.DesktopURL, "?")
	var exchangeCode string
	for _, kvPair := range strings.Split(queryPart, "&") {
		if k, v, ok := strings.Cut(kvPair, "="); ok && k == "code" {
			exchangeCode = v
		}
	}
	// Mismatched nonce fails cleanly.
	if rec := postJSON("/api/auth/desktop/exchange", map[string]string{"code": exchangeCode, "nonce": "wrong"}, nil, "", ""); rec.Code != http.StatusUnauthorized {
		t.Fatalf("wrong desktop nonce should return 401, got %d", rec.Code)
	}
	// Valid nonce succeeds once, second replay fails.
	rec = postJSON("/api/auth/desktop/exchange", map[string]string{"code": exchangeCode, "nonce": nonce}, nil, "", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("desktop exchange: %d %s", rec.Code, rec.Body)
	}
	var exch struct {
		SessionToken string `json:"sessionToken"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &exch)
	if !strings.HasPrefix(exch.SessionToken, auth.SessionPrefix) {
		t.Fatalf("expected galaxia_ss_ desktop session token, got %q", exch.SessionToken)
	}
	if rec := postJSON("/api/auth/desktop/exchange", map[string]string{"code": exchangeCode, "nonce": nonce}, nil, "", ""); rec.Code != http.StatusUnauthorized {
		t.Fatalf("replayed desktop exchange code must fail with 401, got %d", rec.Code)
	}

	// Bob lists pending invitations and accepts Alice's invite.
	bobReq := func(method, path, wsID string, body any) *httptest.ResponseRecorder {
		var buf bytes.Buffer
		if body != nil {
			_ = json.NewEncoder(&buf).Encode(body)
		}
		r := httptest.NewRequest(method, path, &buf)
		r.Header.Set("Authorization", "Bearer "+exch.SessionToken)
		if wsID != "" {
			r.Header.Set(WorkspaceHeader, wsID)
		}
		if body != nil {
			r.Header.Set("Content-Type", "application/json")
		}
		w := httptest.NewRecorder()
		router.ServeHTTP(w, r)
		return w
	}
	invRec := bobReq(http.MethodGet, "/api/invitations/pending", "", nil)
	if invRec.Code != http.StatusOK {
		t.Fatalf("bob pending invitations: %d %s", invRec.Code, invRec.Body)
	}
	var invs []struct {
		ID          string `json:"id"`
		WorkspaceID string `json:"workspaceId"`
	}
	_ = json.Unmarshal(invRec.Body.Bytes(), &invs)
	if len(invs) != 1 || invs[0].WorkspaceID != verifyResp.WorkspaceID {
		t.Fatalf("expected 1 invite to Alice's workspace, got %+v", invs)
	}
	if acc := bobReq(http.MethodPost, "/api/invitations/"+invs[0].ID+"/accept", "", map[string]any{}); acc.Code != http.StatusOK {
		t.Fatalf("accept invite: %d %s", acc.Code, acc.Body)
	}

	// Bob lists skills in Alice's team workspace: sees shared skill, does NOT see Alice's personal skill.
	skRec := bobReq(http.MethodGet, "/api/skills", verifyResp.WorkspaceID, nil)
	if skRec.Code != http.StatusOK {
		t.Fatalf("bob list skills: %d %s", skRec.Code, skRec.Body)
	}
	if !strings.Contains(skRec.Body.String(), "code-review-shared") {
		t.Fatalf("bob should see shared workspace skill: %s", skRec.Body)
	}
	if strings.Contains(skRec.Body.String(), "alice-private-skill") {
		t.Fatalf("SECURITY VIOLATION: bob saw alice's personal skill: %s", skRec.Body)
	}

	// Credits checkout is forbidden for Bob (member); for Alice (owner) it grants nothing without
	// Stripe (TON-106): 503 billing_unavailable.
	if rec := bobReq(http.MethodPost, "/api/billing/checkout/credits", verifyResp.WorkspaceID, map[string]any{"amountMicros": 20_000_000}); rec.Code != http.StatusForbidden {
		t.Fatalf("member credit checkout should be 403, got %d", rec.Code)
	}
	if rec := postJSON("/api/billing/checkout/credits", map[string]any{"amountMicros": 20_000_000}, sessionCookie, verifyResp.CSRFToken, verifyResp.WorkspaceID); rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), `"code":"billing_unavailable"`) {
		t.Fatalf("owner credit checkout without Stripe: %d %s", rec.Code, rec.Body)
	}

	_ = db.DefaultWorkspaceID
}
