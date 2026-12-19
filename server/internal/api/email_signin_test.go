package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/config"
	"github.com/SnowingFox/ton618/server/internal/kv"
)

// TestEmailSignInModes: GALAXIA_EMAIL_SIGNIN decides whether the OTP service exists, what
// /api/auth/providers reports, and whether /api/auth/email/* is mounted at all.
func TestEmailSignInModes(t *testing.T) {
	store := openAPITestDB(t)
	email := "ton81-" + uuid.NewString()[:8] + "@example.com"
	t.Cleanup(func() {
		_, _ = store.Pool().Exec(context.Background(), `DELETE FROM email_verification_codes WHERE email = $1`, email)
	})
	codes := func() int {
		var n int
		_ = store.Pool().QueryRow(context.Background(), `SELECT count(*) FROM email_verification_codes WHERE email = $1`, email).Scan(&n)
		return n
	}

	local := config.Config{Addr: "127.0.0.1:8618", AuthMode: "local"}
	prod := config.Config{Addr: "127.0.0.1:8000", AuthMode: "jwt", Env: "production", PublicURL: "https://ton618.ai-skills.sh"}
	devLog := config.EmailConfig{Provider: "dev_log"}
	resend := config.EmailConfig{Provider: "resend", ResendKey: "re_test"}

	for _, tc := range []struct {
		name         string
		base         config.Config
		email        config.EmailConfig
		mode         string
		wantOn       bool
		wantProvider string
	}{
		{"prod, dev_log, auto", prod, devLog, "auto", false, ""},
		{"prod, dev_log, on (refused)", prod, devLog, "on", false, ""},
		{"prod, resend, off", prod, resend, "off", false, ""},
		{"prod, resend, auto", prod, resend, "auto", true, "resend"},
		{"local, dev_log, auto", local, devLog, "auto", true, "dev_log"},
		{"local, dev_log, off", local, devLog, "off", false, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := tc.base
			cfg.Email = tc.email
			cfg.Email.SignIn = tc.mode
			cfg.Email.LogContent = cfg.LocalDevServer()
			kvMem := kv.NewMemory()
			authSvc := auth.NewService(store, kvMem, cfg, auth.Options{})
			srv := NewServer(Dependencies{Config: cfg, DB: store, Auth: authSvc, KV: kvMem})
			if (srv.otpSvc != nil) != tc.wantOn {
				t.Fatalf("OTP service constructed = %v, want %v", srv.otpSvc != nil, tc.wantOn)
			}
			if tc.wantOn {
				// Never actually send (resend) or log: the capture mailer stands in.
				mailer := &captureMailer{}
				srv.mailer = mailer
				srv.otpSvc = auth.NewOTPService(store, authSvc, mailer, kvMem)
			}
			router := srv.Router()
			do := func(method, path, body string) *httptest.ResponseRecorder {
				req := httptest.NewRequest(method, path, strings.NewReader(body))
				req.RemoteAddr = "203.0.113.9:40000"
				req.Host = "galaxia.example.com"
				if body != "" {
					req.Header.Set("Content-Type", "application/json")
				}
				rec := httptest.NewRecorder()
				router.ServeHTTP(rec, req)
				return rec
			}

			rec := do(http.MethodGet, "/api/auth/providers", "")
			var p AuthProviders
			if rec.Code != 200 || json.Unmarshal(rec.Body.Bytes(), &p) != nil {
				t.Fatalf("providers: %d %s", rec.Code, rec.Body)
			}
			if p.Email != tc.wantOn {
				t.Fatalf("providers email = %v, want %v: %s", p.Email, tc.wantOn, rec.Body)
			}
			if !tc.wantOn && (p.EmailProvider != "" || strings.Contains(rec.Body.String(), "emailProvider")) {
				t.Fatalf("providers must not name a mail provider when email is off: %s", rec.Body)
			}

			before := codes()
			start := do(http.MethodPost, "/api/auth/email/start", `{"email":"`+email+`"}`)
			verify := do(http.MethodPost, "/api/auth/email/verify", `{"email":"`+email+`","code":"123456"}`)
			if !tc.wantOn {
				if start.Code != http.StatusNotFound || verify.Code != http.StatusNotFound {
					t.Fatalf("email off: start %d %s, verify %d %s; want 404", start.Code, start.Body, verify.Code, verify.Body)
				}
				if codes() != before {
					t.Fatal("email off: a code was generated")
				}
				return
			}
			if start.Code != http.StatusOK {
				t.Fatalf("email on: start %d %s", start.Code, start.Body)
			}
			if strings.Contains(start.Body.String(), `"code"`) {
				t.Fatalf("the code must never be returned: %s", start.Body)
			}
			if codes() != before+1 {
				t.Fatal("email on: no code stored")
			}
			_, _ = store.Pool().Exec(context.Background(), `DELETE FROM email_verification_codes WHERE email = $1`, email)
		})
	}
}
