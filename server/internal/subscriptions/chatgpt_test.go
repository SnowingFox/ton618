package subscriptions

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	jose "github.com/go-jose/go-jose/v4"
)

type fakePlan struct {
	*ChatGPT
	client                                     *http.Client
	challenge, redirect, nonce, subject, scope string
	refreshes, revocations                     atomic.Int32
	revoked                                    atomic.Value
}

func newFakePlan(t *testing.T) *fakePlan {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	signer, err := jose.NewSigner(jose.SigningKey{Algorithm: jose.RS256, Key: key}, nil)
	if err != nil {
		t.Fatal(err)
	}
	p := &fakePlan{ChatGPT: &ChatGPT{dir: filepath.Join(t.TempDir(), "private")}, subject: "fake-person", scope: "resource.invoke chatgpt.tokens.use.direct"}
	mux := http.NewServeMux()
	ts := httptest.NewServer(mux)
	t.Cleanup(ts.Close)
	p.http = ts.Client()
	p.client = ts.Client()
	p.issuer, p.resource = ts.URL, ts.URL+"/v1"
	mux.HandleFunc("/.well-known/openid-configuration", func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(map[string]any{"issuer": ts.URL, "jwks_uri": ts.URL + "/keys", "revocation_endpoint": ts.URL + "/revoke"})
	})
	mux.HandleFunc("/keys", func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(jose.JSONWebKeySet{Keys: []jose.JSONWebKey{{Key: &key.PublicKey, Use: "sig", Algorithm: "RS256"}}})
	})
	mux.HandleFunc("/api/accounts/oauth/token", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "POST" || r.FormValue("client_id") != "issued" || r.FormValue("resource") != p.resource || r.FormValue("client_secret") != "" {
			t.Error("wrong public client grant")
		}
		if r.FormValue("grant_type") == "refresh_token" {
			p.refreshes.Add(1)
			if r.FormValue("refresh_token") != "test-refresh" || r.FormValue("scope") != "" {
				t.Error("incorrect rotation")
			}
			json.NewEncoder(w).Encode(map[string]any{"access_token": "test-access-2", "refresh_token": "test-refresh-2", "expires_in": 3600})
			return
		}
		sum := sha256.Sum256([]byte(r.FormValue("code_verifier")))
		if r.FormValue("grant_type") != "authorization_code" || r.FormValue("code") != "fake-code" || r.FormValue("redirect_uri") != p.redirect || base64.RawURLEncoding.EncodeToString(sum[:]) != p.challenge {
			t.Error("wrong callback or PKCE binding")
		}
		raw, _ := json.Marshal(map[string]any{"iss": ts.URL, "aud": "issued", "sub": p.subject, "exp": time.Now().Unix() + 600, "nonce": p.nonce})
		signed, err := signer.Sign(raw)
		if err != nil {
			t.Error(err)
			return
		}
		id, _ := signed.CompactSerialize()
		json.NewEncoder(w).Encode(map[string]any{"access_token": "test-access", "refresh_token": "test-refresh", "scope": p.scope, "id_token": id, "expires_in": 30})
	})
	mux.HandleFunc("/v1/models", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer test-access" {
			t.Error("wrong models credential")
		}
		json.NewEncoder(w).Encode(map[string]any{"models": []PlanModel{{"gpt-example", "Example", "list"}, {"internal", "Hidden", "hide"}}})
	})
	mux.HandleFunc("/revoke", func(w http.ResponseWriter, r *http.Request) {
		if r.FormValue("client_id") != "issued" || r.FormValue("token_type_hint") != "refresh_token" {
			t.Error("wrong revocation request")
		}
		p.revoked.Store(r.FormValue("token"))
		if p.revocations.Add(1) == 1 {
			w.WriteHeader(503)
		}
	})
	return p
}
func (p *fakePlan) login(t *testing.T, check func(url.Values), client string) error {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	return p.SignIn(ctx, false, func(link string) {
		u, err := url.Parse(link)
		if err != nil || u.Path != "/api/accounts/authorize" {
			t.Fatal("bad authorization endpoint")
		}
		q := u.Query()
		if !strings.HasPrefix(q.Get("redirect_uri"), "http://127.0.0.1:") || !strings.HasSuffix(q.Get("redirect_uri"), "/auth/callback") || q.Get("response_type") != "code" || q.Get("state") == "" || q.Get("nonce") == "" || q.Get("code_challenge_method") != "S256" || q.Get("resource") != p.resource || q.Get("scope") != "openid profile email offline_access resource.invoke chatgpt.tokens.use.direct" {
			t.Fatal("bad authorization parameters")
		}
		p.nonce, p.redirect, p.challenge = q.Get("nonce"), q.Get("redirect_uri"), q.Get("code_challenge")
		check(q)
		for _, state := range []string{"unrelated", q.Get("state")} {
			params := url.Values{"code": {"fake-code"}, "state": {state}}
			if client != "" {
				params.Set("client_id", client)
			}
			resp, err := p.client.Get(p.redirect + "?" + params.Encode())
			if err != nil {
				t.Fatal(err)
			}
			resp.Body.Close()
			if (resp.StatusCode == 200) != (state == q.Get("state")) {
				t.Fatal("state not enforced")
			}
		}
	})
}
func TestChatGPTPlanRegistrationRotationAndRevocation(t *testing.T) {
	ctx := t.Context()
	p := newFakePlan(t)
	var host string
	err := p.login(t, func(q url.Values) {
		host = q.Get("ext_agent_host_id")
		if !strings.HasPrefix(host, "urn:uuid:") || q.Get("client_id") != "dynamic_agent_client" || q.Get("agent_name_hint") != "ton618" {
			t.Fatal("wrong first registration")
		}
	}, "issued")
	if err != nil {
		t.Fatal(err)
	}
	status, err := p.Status(ctx)
	if err != nil || !status.Connected || status.Background || len(status.Models) != 1 || status.Models[0].Slug != "gpt-example" {
		t.Fatalf("bad status %+v, %v", status, err)
	}
	if b, _ := json.Marshal(status); strings.Contains(string(b), "test-") {
		t.Fatal("secret in status")
	}
	if fi, err := os.Stat(filepath.Join(p.dir, "session.json")); err != nil || fi.Mode().Perm() != 0600 {
		t.Fatal("credentials file is not private")
	}
	if _, err := p.Access(ctx, true, "gpt-example"); !errors.Is(err, ErrBackground) {
		t.Fatal("background allowed without consent")
	}
	if _, err := p.Access(ctx, false, "internal"); err == nil {
		t.Fatal("hidden model allowed")
	}
	if err := p.AllowBackground(ctx, true); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for range 12 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			other := *p.ChatGPT
			got, err := other.Access(ctx, true, "gpt-example")
			if err != nil || got != "test-access-2" {
				t.Error("rotated access unavailable")
			}
		}()
	}
	wg.Wait()
	if p.refreshes.Load() != 1 {
		t.Fatal("concurrent renewals")
	}
	if err := p.Disconnect(ctx); err != nil || p.revoked.Load() != "test-refresh-2" || p.revocations.Load() != 2 {
		t.Fatal("didn't retry revocation of the latest refresh token")
	}
	if s, _ := p.Status(ctx); s.Connected || s.Background || len(s.Models) > 0 {
		t.Fatal("session still present")
	}
	reauth := func(q url.Values) {
		if q.Get("client_id") != "issued" || q.Has("agent_name_hint") || q.Get("ext_agent_host_id") != host {
			t.Fatal("changed registration")
		}
	}
	if err := p.login(t, reauth, "other-client"); err == nil {
		t.Fatal("swapped client accepted")
	}
	p.subject = "someone-else"
	if err := p.login(t, reauth, ""); err == nil {
		t.Fatal("account switch accepted")
	}
	p.subject = "fake-person"
	if err := p.login(t, reauth, ""); err != nil {
		t.Fatal(err)
	}
}
func TestChatGPTPlanRequiresVerifiedIdentityAndPlanScope(t *testing.T) {
	p := newFakePlan(t)
	if err := p.login(t, func(url.Values) { p.nonce = "wrong-nonce" }, "issued"); err == nil {
		t.Fatal("invalid ID token nonce accepted")
	}
	p.scope = "openid resource.invoke"
	if err := p.login(t, func(url.Values) {}, "issued"); err == nil {
		t.Fatal("missing plan grant accepted")
	}
	if s, _ := p.Status(t.Context()); s.Connected {
		t.Fatal("invalid grant retained")
	}
}

func TestChatGPTPlanRefreshRecovery(t *testing.T) {
	for _, tc := range []struct {
		name         string
		status       int
		body         string
		disconnected bool
	}{
		{"revoked", 400, `{"error":"invalid_grant","error_description":"test-refresh"}`, true},
		{"invalid", 400, `{"error":"invalid_refresh_token"}`, true},
		{"expired", 401, `{"error":{"code":"token_expired"}}`, true},
		{"refresh expired", 400, `{"error":"refresh_token_expired"}`, true},
		{"invalidated", 401, `{"error":{"code":"refresh_token_invalidated"}}`, true},
		{"reused", 400, `{"error":"refresh_token_reused"}`, true},
		{"temporary", 503, `{"error":"temporarily_unavailable"}`, false},
		{"bad gateway", 502, `{"error":"invalid_grant"}`, false},
		{"throttled", 429, `{"error":"invalid_grant"}`, false},
		{"bad client", 400, `{"error":"invalid_client","error_description":"invalid_grant"}`, false},
		{"unknown", 401, `{"error":"unauthorized"}`, false},
		{"malformed", 400, `{"error":"invalid_grant"}...`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := t.Context()
			p := newFakePlan(t)
			var host string
			if err := p.login(t, func(q url.Values) { host = q.Get("ext_agent_host_id") }, "issued"); err != nil {
				t.Fatal(err)
			}
			if err := p.AllowBackground(ctx, true); err != nil {
				t.Fatal(err)
			}
			issuer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.FormValue("grant_type") != "refresh_token" {
					t.Error("unexpected provider request")
				}
				w.WriteHeader(tc.status)
				_, _ = w.Write([]byte(tc.body))
			}))
			defer issuer.Close()
			failing := *p.ChatGPT
			failing.issuer, failing.http = issuer.URL, issuer.Client()
			access, err := failing.Access(ctx, true, "gpt-example")
			if access != "" || err == nil || errors.Is(err, ErrChatGPTSignInRequired) != tc.disconnected || strings.Contains(err.Error(), "test-refresh") {
				t.Fatal("unexpected refresh result")
			}
			s, err := p.Status(ctx)
			if err != nil {
				t.Fatal(err)
			}
			if !tc.disconnected {
				if !s.Connected || !s.Background || len(s.Models) != 1 {
					t.Fatal("lost plan on temporary or unrecognized failure")
				}
				if got, err := p.Access(ctx, true, "gpt-example"); err != nil || got != "test-access-2" {
					t.Fatal("retry after temporary failure did not use saved grant")
				}
				return
			}
			if s.Connected || s.Background || len(s.Models) != 0 {
				t.Fatal("rejected grant still available")
			}
			var saved planFile
			raw, err := os.ReadFile(filepath.Join(p.dir, "session.json"))
			if err != nil || json.Unmarshal(raw, &saved) != nil || saved.Access != "" || saved.Refresh != "" || saved.Subject != p.subject {
				t.Fatal("expected credentials cleared and subject binding retained")
			}
			if err := p.login(t, func(q url.Values) {
				if q.Get("ext_agent_host_id") != host || q.Get("client_id") != "issued" || q.Has("agent_name_hint") {
					t.Fatal("lost registration after rejected refresh")
				}
			}, ""); err != nil {
				t.Fatal(err)
			}
			if s, err := p.Status(ctx); err != nil || !s.Connected || s.Background {
				t.Fatal("new sign-in must use fresh consent")
			}
		})
	}
}
