package auth

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/config"
)

// TestSSOOIDCRequiresBothStringSubjects is the M-10 regression (OIDC Core §2 & §5.3.2):
// in openid mode, BOTH the signed ID token and UserInfo MUST independently supply a non-empty
// JSON string "sub" with exact string equality, regardless of any custom TON618_SSO_SUB_CLAIM
// storage selector. Plain OAuth2 mode (without "openid") retains alternate/numeric fallbacks.
func TestSSOOIDCRequiresBothStringSubjects(t *testing.T) {
	now := time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC)
	secret := "oidc-sub-test-secret"

	runExchange := func(t *testing.T, subClaim string, scopes []string, idClaims, userInfo map[string]any) (SSOUser, error) {
		t.Helper()
		var ts *httptest.Server
		ts = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/token":
				resp := map[string]any{"access_token": "at-sub"}
				if idClaims != nil {
					claims := map[string]any{
						"iss":   ts.URL,
						"aud":   "cid-sub",
						"iat":   now.Unix(),
						"exp":   now.Add(5 * time.Minute).Unix(),
						"nonce": "nonce-sub",
					}
					for k, v := range idClaims {
						claims[k] = v
					}
					resp["id_token"] = signHS256JWT(t, secret, map[string]any{"alg": "HS256", "typ": "JWT"}, claims)
				}
				_ = json.NewEncoder(w).Encode(resp)
			case "/userinfo":
				_ = json.NewEncoder(w).Encode(userInfo)
			default:
				http.NotFound(w, r)
			}
		}))
		defer ts.Close()

		sso := NewSSOOAuth(config.SSOConfig{
			ClientID:     "cid-sub",
			ClientSecret: secret,
			Issuer:       ts.URL,
			AuthURL:      ts.URL + "/auth",
			TokenURL:     ts.URL + "/token",
			UserInfoURL:  ts.URL + "/userinfo",
			Scopes:       scopes,
			SubClaim:     subClaim,
			PKCE:         true,
		})
		sso.Client = ts.Client()
		sso.nowFn = func() time.Time { return now }
		return sso.ExchangeAndFetchUser(context.Background(), "code", "https://app.example.com/cb", "verifier", "nonce-sub")
	}

	oidcScopes := []string{"openid", "email", "profile"}
	badCases := []struct {
		name     string
		subClaim string
		idClaims map[string]any
		userInfo map[string]any
	}{
		{
			name:     "missing_id_token_sub",
			idClaims: map[string]any{"email": "alice@example.com", "email_verified": true},
			userInfo: map[string]any{"sub": "u1", "email": "alice@example.com", "email_verified": true},
		},
		{
			name:     "missing_userinfo_sub",
			idClaims: map[string]any{"sub": "u1", "email": "alice@example.com", "email_verified": true},
			userInfo: map[string]any{"email": "alice@example.com", "email_verified": true},
		},
		{
			name:     "null_userinfo_sub",
			idClaims: map[string]any{"sub": "u1"},
			userInfo: map[string]any{"sub": nil, "email": "alice@example.com", "email_verified": true},
		},
		{
			name:     "numeric_userinfo_sub_paired_with_string_id_sub",
			idClaims: map[string]any{"sub": "12345"},
			userInfo: map[string]any{"sub": 12345, "email": "alice@example.com", "email_verified": true},
		},
		{
			name:     "numeric_id_sub_paired_with_string_userinfo_sub",
			idClaims: map[string]any{"sub": 12345},
			userInfo: map[string]any{"sub": "12345", "email": "alice@example.com", "email_verified": true},
		},
		{
			name:     "mismatched_string_subs",
			idClaims: map[string]any{"sub": "u1"},
			userInfo: map[string]any{"sub": "u2", "email": "alice@example.com", "email_verified": true},
		},
		{
			name:     "custom_sub_claim_both_standard_subs_missing",
			subClaim: "employee_id",
			idClaims: map[string]any{"employee_id": "E-100"},
			userInfo: map[string]any{"employee_id": "E-100", "email": "alice@example.com", "email_verified": true},
		},
		{
			name:     "custom_sub_claim_userinfo_standard_sub_missing",
			subClaim: "employee_id",
			idClaims: map[string]any{"sub": "oidc-1", "employee_id": "E-100"},
			userInfo: map[string]any{"employee_id": "E-100", "email": "alice@example.com", "email_verified": true},
		},
		{
			name:     "custom_sub_claim_standard_subs_mismatch",
			subClaim: "employee_id",
			idClaims: map[string]any{"sub": "oidc-1", "employee_id": "E-100"},
			userInfo: map[string]any{"sub": "oidc-2", "employee_id": "E-100", "email": "alice@example.com", "email_verified": true},
		},
	}

	for _, tc := range badCases {
		t.Run("reject_"+tc.name, func(t *testing.T) {
			if _, err := runExchange(t, tc.subClaim, oidcScopes, tc.idClaims, tc.userInfo); err == nil {
				t.Fatalf("%s: expected OIDC rejection, got nil", tc.name)
			}
		})
	}

	// Custom SubClaim in OIDC mode SUCCEEDS when BOTH ID token and UserInfo carry identical string "sub".
	t.Run("accept_custom_sub_claim_with_matching_oidc_subs", func(t *testing.T) {
		u, err := runExchange(t, "employee_id", oidcScopes,
			map[string]any{"sub": "oidc-1", "employee_id": "E-100"},
			map[string]any{"sub": "oidc-1", "employee_id": "E-100", "email": "alice@example.com", "email_verified": true},
		)
		if err != nil {
			t.Fatalf("expected valid custom SubClaim with matching OIDC subs: %v", err)
		}
		if u.Sub != "E-100" || u.SubClaim != "employee_id" || u.Email != "alice@example.com" || !u.EmailVerified {
			t.Fatalf("unexpected user: %+v", u)
		}
	})

	// Plain OAuth2 mode (no "openid" scope) preserves numeric id & alternate fallback without id_token.
	t.Run("accept_plain_oauth2_numeric_id_without_openid", func(t *testing.T) {
		u, err := runExchange(t, "", []string{"email", "profile"}, nil,
			map[string]any{"id": 987654, "email": "bob@example.com", "email_verified": true},
		)
		if err != nil {
			t.Fatalf("plain OAuth2 failed: %v", err)
		}
		if u.Sub != "987654" || u.SubClaim != "id" || u.Email != "bob@example.com" {
			t.Fatalf("unexpected plain OAuth2 user: %+v", u)
		}
	})
}
