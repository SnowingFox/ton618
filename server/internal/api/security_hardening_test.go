package api

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/config"
	"github.com/SnowingFox/ton618/server/internal/db"
)

func scopedAPIKeyPrincipal() auth.Principal {
	return auth.Principal{
		Kind:        auth.PrincipalUser,
		WorkspaceID: "ws-1",
		UserID:      "u-1",
		Role:        auth.RoleOwner,
		APIKeyID:    "key-1",
		Scopes:      []auth.Scope{auth.ScopeRead},
	}
}

// A scoped API key must not be able to mint a full-privilege CLI session. Otherwise any
// compromised read/gateway key would self-escalate to `*` on every workspace of its owner.
func TestCLIApproveRejectsAPIKeys(t *testing.T) {
	srv := &Server{}
	req := httptest.NewRequest(http.MethodPost, "/api/auth/cli/approve",
		strings.NewReader(`{"state":"s","callbackUrl":"http://127.0.0.1:8765/cb"}`))
	req = req.WithContext(auth.WithPrincipal(req.Context(), scopedAPIKeyPrincipal()))
	rec := httptest.NewRecorder()

	srv.handleCLIAuthApprove(rec, req)

	if rec.Code != http.StatusForbidden {
		t.Fatalf("API key should be refused, got %d %s", rec.Code, rec.Body.String())
	}
}

// Onboarding mutates the workspace and can invite people; a scoped API key must not call it.
func TestCompleteOnboardingRejectsAPIKeys(t *testing.T) {
	srv := &Server{db: &db.DB{}}
	req := httptest.NewRequest(http.MethodPost, "/api/auth/onboarding/complete",
		strings.NewReader(`{"workspaceName":"owned"}`))
	req = req.WithContext(auth.WithPrincipal(req.Context(), scopedAPIKeyPrincipal()))
	rec := httptest.NewRecorder()

	srv.handleCompleteOnboarding(rec, req)

	if rec.Code != http.StatusForbidden {
		t.Fatalf("API key should be refused, got %d %s", rec.Code, rec.Body.String())
	}
}

// The dev_log mailer writes OTP codes and invite links to the log; a production/jwt server must
// not build it unless the operator explicitly opts in.
func TestProductionJWTDisablesDevLogMailer(t *testing.T) {
	for _, tc := range []struct {
		name       string
		cfg        config.Config
		wantMailer bool
	}{
		{"local dev", config.Config{AuthMode: "local"}, true},
		{"jwt dev server", config.Config{AuthMode: "jwt"}, false},
		{"production", config.Config{AuthMode: "local", Env: "production"}, false},
		{"explicit opt-in", config.Config{AuthMode: "jwt", Email: config.EmailConfig{AllowDevLog: true}}, true},
	} {
		srv := NewServer(Dependencies{Config: tc.cfg})
		if got := srv.mailer != nil; got != tc.wantMailer {
			t.Fatalf("%s: mailer present = %v, want %v", tc.name, got, tc.wantMailer)
		}
		if !tc.wantMailer && srv.otpSvc != nil {
			t.Fatalf("%s: otp service should be disabled with the dev_log mailer", tc.name)
		}
	}
}
