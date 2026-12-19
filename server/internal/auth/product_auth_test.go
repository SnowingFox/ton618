package auth

import (
	"context"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/config"
	"github.com/SnowingFox/ton618/server/internal/kv"
)

func TestNormalizeEmailAndOTPCodeFormat(t *testing.T) {
	got, err := NormalizeEmail("  Alice@Example.COM ")
	if err != nil || got != "alice@example.com" {
		t.Fatalf("NormalizeEmail valid: got=%q err=%v", got, err)
	}
	for _, bad := range []string{"", "not-an-email", "a@localhost", "a@.com", "a@b."} {
		if _, err := NormalizeEmail(bad); err == nil {
			t.Errorf("NormalizeEmail(%q) should fail", bad)
		}
	}
	code, err := GenerateOTPCode()
	if err != nil || len(code) != 6 {
		t.Fatalf("GenerateOTPCode: %q err=%v", code, err)
	}
	for _, ch := range code {
		if ch < '0' || ch > '9' {
			t.Fatalf("non-digit in OTP code: %q", code)
		}
	}
}

func TestSessionCSRFBinding(t *testing.T) {
	cfg := config.Config{AuthMode: "jwt", SecretKey: "test-secret-material-1234567890"}
	svc := NewService(nil, kv.NewMemory(), cfg, Options{})
	tokA := svc.CSRFTokenForSession("sid-alpha")
	tokB := svc.CSRFTokenForSession("sid-beta")
	if tokA == "" || tokA == tokB {
		t.Fatalf("expected distinct non-empty CSRF tokens, got %q vs %q", tokA, tokB)
	}
	if !svc.ValidCSRFToken("sid-alpha", tokA) {
		t.Fatal("valid CSRF token rejected")
	}
	if svc.ValidCSRFToken("sid-alpha", tokB) {
		t.Fatal("cross-session CSRF token accepted")
	}
}

func TestGoogleOAuthAuthorizeURLHasPKCE(t *testing.T) {
	g := &GoogleOAuth{ClientID: "cid-123", ClientSecret: "sec-456"}
	if !g.Enabled() {
		t.Fatal("expected enabled")
	}
	u := g.AuthorizeURL("https://ton618.ai-skills.sh/api/auth/google/callback", "st-1", "verifier-xyz")
	for _, want := range []string{"client_id=cid-123", "code_challenge_method=S256", "state=st-1", "prompt=select_account"} {
		if !containsSubstr(u, want) {
			t.Errorf("AuthorizeURL missing %q: %s", want, u)
		}
	}
}

func TestTurnTokenCarriesUserID(t *testing.T) {
	svc := NewService(nil, kv.NewMemory(), config.Config{AuthMode: "jwt"}, Options{})
	tok, err := svc.IssueTurnTokenForUser(context.Background(), "ws-1", "usr-alice", "th-1", "tu-1", "magpie", "magpie", time.Hour)
	if err != nil {
		t.Fatalf("IssueTurnTokenForUser: %v", err)
	}
	p, err := svc.ResolveToken(context.Background(), tok)
	if err != nil {
		t.Fatalf("ResolveToken: %v", err)
	}
	if p.Kind != PrincipalTurn || p.WorkspaceID != "ws-1" || p.UserID != "usr-alice" || p.RouteID != "magpie" {
		t.Fatalf("unexpected principal: %+v", p)
	}
}

func containsSubstr(s, sub string) bool {
	return len(sub) == 0 || (len(s) >= len(sub) && indexSubstr(s, sub) >= 0)
}

func indexSubstr(s, sub string) int {
	for i := 0; i <= len(s)-len(sub); i++ {
		if s[i:i+len(sub)] == sub {
			return i
		}
	}
	return -1
}

// TestCSRFKeySurvivesRestart is the TON-118 (A5) regression: prod sets only the secret key
// file, and a random per-process CSRF key broke every open tab's writes on each deploy. The
// server derives the key from the persistent secret, so two processes agree.
func TestCSRFKeySurvivesRestart(t *testing.T) {
	cfg := config.Config{AuthMode: "jwt"} // no GALAXIA_SECRET_KEY, as on prod
	fileKey := []byte("0123456789abcdef0123456789abcdef")
	before := NewService(nil, kv.NewMemory(), cfg, Options{CSRFSecret: DeriveCSRFSecret(fileKey)})
	after := NewService(nil, kv.NewMemory(), cfg, Options{CSRFSecret: DeriveCSRFSecret(fileKey)})
	tok := before.CSRFTokenForSession("sid-1")
	if !after.ValidCSRFToken("sid-1", tok) {
		t.Fatal("CSRF token from before the restart is rejected")
	}
	other := NewService(nil, kv.NewMemory(), cfg, Options{CSRFSecret: DeriveCSRFSecret([]byte("another-secret-key-of-32-bytes!!"))})
	if other.ValidCSRFToken("sid-1", tok) {
		t.Fatal("CSRF token accepted under another secret key")
	}
	if string(DeriveCSRFSecret(fileKey)) == string(fileKey) {
		t.Fatal("the secret key itself is used as the CSRF key")
	}
	// Without any key the old behaviour (random per process) remains.
	r1 := NewService(nil, kv.NewMemory(), cfg, Options{})
	r2 := NewService(nil, kv.NewMemory(), cfg, Options{})
	if r2.ValidCSRFToken("sid-1", r1.CSRFTokenForSession("sid-1")) {
		t.Fatal("random keys agree")
	}
}
