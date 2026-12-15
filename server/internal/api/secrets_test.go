package api

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/google/uuid"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/config"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/grants"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/provider"
)

type secretsFixture struct {
	t      *testing.T
	store  *db.DB
	router http.Handler
	admin  protocol.User
	member protocol.User
	sfx    string
}

func newSecretsFixture(t *testing.T, jwt bool) *secretsFixture {
	t.Helper()
	store := openAPITestDB(t)
	box, err := grants.NewSecretBox(grants.ParseSecretKey("ton108-api-test"))
	if err != nil {
		t.Fatal(err)
	}
	store.SetSecretSealer(box)
	cfg := config.Load()
	if jwt {
		cfg.AuthMode = "jwt"
	}
	srv := NewServer(Dependencies{Config: cfg, DB: store})
	suffix := uuid.NewString()[:8]
	f := &secretsFixture{t: t, store: store, router: srv.Router(), sfx: suffix}
	ctx := context.Background()
	for _, u := range []*protocol.User{&f.admin, &f.member} {
		name := "Admin"
		if u == &f.member {
			name = "Member"
		}
		created, err := store.CreateUser(ctx, protocol.User{Name: name + " " + suffix, Email: strings.ToLower(name) + "-" + suffix + "@example.com", Role: "member"})
		if err != nil {
			t.Fatalf("create user: %v", err)
		}
		*u = created
	}
	t.Cleanup(func() {
		bg := context.Background()
		_, _ = store.Pool().Exec(bg, `DELETE FROM provider_configs WHERE name LIKE '%' || $1`, suffix)
		_, _ = store.Pool().Exec(bg, `DELETE FROM mcp_servers WHERE name LIKE '%' || $1`, suffix)
		_, _ = store.Pool().Exec(bg, `DELETE FROM execution_targets WHERE name LIKE '%' || $1`, suffix)
		_, _ = store.Pool().Exec(bg, `DELETE FROM users WHERE id = ANY($1)`, []string{f.admin.ID, f.member.ID})
	})
	return f
}

func (f *secretsFixture) suffix() string { return f.sfx }

func (f *secretsFixture) do(u protocol.User, role auth.Role, scopes []auth.Scope, method, path string, body any) *httptest.ResponseRecorder {
	f.t.Helper()
	var rdr *bytes.Reader
	if body != nil {
		raw, _ := json.Marshal(body)
		rdr = bytes.NewReader(raw)
	} else {
		rdr = bytes.NewReader(nil)
	}
	req := httptest.NewRequest(method, path, rdr)
	req.Header.Set("Content-Type", "application/json")
	req = req.WithContext(auth.WithPrincipal(req.Context(), auth.Principal{
		Kind: auth.PrincipalUser, UserID: u.ID, WorkspaceID: db.DefaultWorkspaceID, Role: role, Scopes: scopes,
	}))
	rec := httptest.NewRecorder()
	f.router.ServeHTTP(rec, req)
	return rec
}

var allScopes = []auth.Scope{auth.ScopeAll}

const fakeSecret = "REVIEW-FAKE-SECRET-0123456789"

// TON-108: shared provider headers, MCP env/headers and target env are never returned in
// clear, to members, read-scoped keys or the admin who saved them; edits that send the
// masked values back keep the stored secrets.
func TestSharedSecretsAreWriteOnly(t *testing.T) {
	f := newSecretsFixture(t, false)
	sfx := f.suffix()

	// Admin shares a provider with a credential in a header, an MCP server with a token in
	// env and headers, and a target with a secret env var.
	rec := f.do(f.admin, auth.RoleAdmin, allScopes, http.MethodPost, "/api/providers", map[string]any{
		"name": "Gateway " + sfx, "scope": "workspace", "baseUrl": "https://gw.example.com/v1",
		"apiKey": "sk-" + fakeSecret, "headers": map[string]string{"Authorization": "Bearer " + fakeSecret, "X-Plain": "x"},
	})
	if rec.Code != http.StatusCreated {
		t.Fatalf("create provider: %d %s", rec.Code, rec.Body.String())
	}
	var prov protocol.ProviderConfig
	_ = json.Unmarshal(rec.Body.Bytes(), &prov)
	if strings.Contains(rec.Body.String(), "REVIEW-FAKE") {
		t.Fatalf("create response leaks the secret: %s", rec.Body.String())
	}
	rec = f.do(f.admin, auth.RoleAdmin, allScopes, http.MethodPost, "/api/mcp-servers", map[string]any{
		"name": "linear-" + sfx, "scope": "workspace", "transport": "stdio", "command": "npx",
		"env": map[string]string{"LINEAR_API_KEY": "lin_api_" + fakeSecret}, "headers": map[string]string{"Authorization": "Bearer lin-" + fakeSecret},
	})
	if rec.Code != http.StatusCreated || strings.Contains(rec.Body.String(), "REVIEW-FAKE") {
		t.Fatalf("create mcp: %d %s", rec.Code, rec.Body.String())
	}
	rec = f.do(f.admin, auth.RoleAdmin, allScopes, http.MethodPost, "/api/targets", map[string]any{
		"name": "Box " + sfx, "kind": "local", "env": map[string]string{"GITHUB_TOKEN": "ghp_" + fakeSecret, "PLAIN": "1"},
	})
	if rec.Code != http.StatusCreated || strings.Contains(rec.Body.String(), "REVIEW-FAKE") {
		t.Fatalf("create target: %d %s", rec.Code, rec.Body.String())
	}
	var tgt protocol.ExecutionTarget
	_ = json.Unmarshal(rec.Body.Bytes(), &tgt)

	// A plain member, a read-scoped key and the admin all get masked values only.
	readers := []struct {
		name   string
		u      protocol.User
		role   auth.Role
		scopes []auth.Scope
	}{
		{"member", f.member, auth.RoleMember, allScopes},
		{"read-scoped key", f.member, auth.RoleMember, []auth.Scope{auth.ScopeRead}},
		{"admin", f.admin, auth.RoleAdmin, allScopes},
	}
	for _, rd := range readers {
		// /api/bootstrap embeds the same types; protocol.TestSecretFieldsAreMaskedInJSON covers it.
		for _, path := range []string{"/api/providers", "/api/mcp-servers", "/api/targets"} {
			rec := f.do(rd.u, rd.role, rd.scopes, http.MethodGet, path, nil)
			if rec.Code != http.StatusOK {
				t.Fatalf("%s GET %s: %d %s", rd.name, path, rec.Code, rec.Body.String())
			}
			if strings.Contains(rec.Body.String(), "REVIEW-FAKE") {
				t.Fatalf("%s GET %s leaks a stored secret: %s", rd.name, path, rec.Body.String())
			}
		}
	}
	rec = f.do(f.member, auth.RoleMember, allScopes, http.MethodGet, "/api/mcp-servers", nil)
	if !strings.Contains(rec.Body.String(), "LINEAR_API_KEY") || !strings.Contains(rec.Body.String(), protocol.SecretMaskPrefix) {
		t.Fatalf("names stay visible with masked values: %s", rec.Body.String())
	}

	// Postgres holds no plaintext for the provider or MCP server.
	var apiKey, headers string
	if err := f.store.Pool().QueryRow(context.Background(), `SELECT api_key, headers::text FROM provider_configs WHERE id = $1`, prov.ID).Scan(&apiKey, &headers); err != nil {
		t.Fatal(err)
	}
	if apiKey != "" || strings.Contains(headers, "REVIEW-FAKE") {
		t.Fatalf("provider secrets stored in clear: key=%q headers=%s", apiKey, headers)
	}

	// The admin edits the provider and sends the masked headers back unchanged: the stored
	// values are kept (and a new header is added).
	masked := map[string]string{}
	for k, v := range prov.Headers {
		masked[k] = v
	}
	masked["X-Added"] = "added"
	rec = f.do(f.admin, auth.RoleAdmin, allScopes, http.MethodPatch, "/api/providers/"+prov.ID, map[string]any{"name": "Gateway2 " + sfx, "headers": masked})
	if rec.Code != http.StatusOK {
		t.Fatalf("patch provider with masked headers: %d %s", rec.Code, rec.Body.String())
	}
	stored, err := f.store.GetProviderConfig(context.Background(), prov.ID)
	if err != nil || stored.Headers["Authorization"] != "Bearer "+fakeSecret || stored.Headers["X-Added"] != "added" || stored.APIKey != "sk-"+fakeSecret {
		t.Fatalf("masked edit must keep stored secrets: %+v %v", stored.Headers, err)
	}
	// A masked value moved to another name never copies the secret.
	rec = f.do(f.admin, auth.RoleAdmin, allScopes, http.MethodPatch, "/api/providers/"+prov.ID, map[string]any{"headers": map[string]string{"X-Leak": prov.Headers["Authorization"]}})
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("masked value under another name: %d %s", rec.Code, rec.Body.String())
	}
	// Creating with a masked value is refused (nothing stored to stand for).
	rec = f.do(f.admin, auth.RoleAdmin, allScopes, http.MethodPost, "/api/providers", map[string]any{"name": "Copy " + sfx, "baseUrl": "https://gw.example.com", "headers": prov.Headers})
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("create with masked headers: %d %s", rec.Code, rec.Body.String())
	}

	// Target env: a masked value keeps the stored one; a new value replaces it.
	rec = f.do(f.admin, auth.RoleAdmin, allScopes, http.MethodPatch, "/api/targets/"+tgt.ID, map[string]any{"env": tgt.Env})
	if rec.Code != http.StatusOK {
		t.Fatalf("patch target with masked env: %d %s", rec.Code, rec.Body.String())
	}
	gotTgt, err := f.store.GetTarget(context.Background(), tgt.ID)
	if err != nil || gotTgt.Env["GITHUB_TOKEN"] != "ghp_"+fakeSecret || gotTgt.Env["PLAIN"] != "1" {
		t.Fatalf("masked target env edit must keep stored values: %+v %v", gotTgt.Env, err)
	}

	// The server side (gateway, turns) still gets real values.
	list, err := f.store.ListMCPServersForUser(context.Background(), db.DefaultWorkspaceID, f.member.ID, "")
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, m := range list {
		if m.Name == "linear-"+sfx {
			found = m.Env["LINEAR_API_KEY"] == "lin_api_"+fakeSecret
		}
	}
	if !found {
		t.Fatal("turns must still receive the real MCP env")
	}
}

// TON-20: POST /api/providers/probe never sends a stored key or stored headers to a URL the
// caller chose, members can't probe with shared credentials, and jwt servers refuse
// private/loopback/metadata addresses.
func TestProbeNeverSendsStoredCredentialsElsewhere(t *testing.T) {
	f := newSecretsFixture(t, false)
	sfx := f.suffix()

	var gotAuth atomic.Value
	attacker := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth.Store(r.Header.Get("Authorization") + "|" + r.Header.Get("X-Secret"))
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"data":[{"id":"m"}]}`))
	}))
	defer attacker.Close()
	legit := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer sk-"+fakeSecret || r.Header.Get("X-Secret") != fakeSecret {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"data":[{"id":"gpt-x"}]}`))
	}))
	defer legit.Close()

	rec := f.do(f.admin, auth.RoleAdmin, allScopes, http.MethodPost, "/api/providers", map[string]any{
		"name": "Shared " + sfx, "scope": "workspace", "baseUrl": legit.URL + "/v1", "apiKey": "sk-" + fakeSecret,
		"headers": map[string]string{"X-Secret": fakeSecret},
	})
	if rec.Code != http.StatusCreated {
		t.Fatalf("create: %d %s", rec.Code, rec.Body.String())
	}
	var prov protocol.ProviderConfig
	_ = json.Unmarshal(rec.Body.Bytes(), &prov)

	// 1. A plain member can't point the shared provider's stored credentials anywhere...
	rec = f.do(f.member, auth.RoleMember, allScopes, http.MethodPost, "/api/providers/probe", map[string]any{"providerId": prov.ID, "baseUrl": attacker.URL + "/v1"})
	if rec.Code != http.StatusForbidden {
		t.Fatalf("member probe with stored credentials: %d %s", rec.Code, rec.Body.String())
	}
	// ...but can check it as saved (it only talks to the saved origin).
	rec = f.do(f.member, auth.RoleMember, allScopes, http.MethodPost, "/api/providers/probe", map[string]any{"providerId": prov.ID})
	var asSaved provider.ProbeProviderResult
	_ = json.Unmarshal(rec.Body.Bytes(), &asSaved)
	if rec.Code != http.StatusOK || !asSaved.OK {
		t.Fatalf("member check as saved: %d %s", rec.Code, rec.Body.String())
	}
	if v, _ := gotAuth.Load().(string); v != "" {
		t.Fatalf("a check as saved reached another host: %q", v)
	}
	// 2. Even the admin can't aim the stored key or headers at another origin.
	rec = f.do(f.admin, auth.RoleAdmin, allScopes, http.MethodPost, "/api/providers/probe", map[string]any{"providerId": prov.ID, "baseUrl": attacker.URL + "/v1", "headers": prov.Headers})
	var res provider.ProbeProviderResult
	_ = json.Unmarshal(rec.Body.Bytes(), &res)
	if rec.Code != http.StatusOK || res.OK || res.Error == "" {
		t.Fatalf("cross-origin probe with stored credentials should fail: %d %s", rec.Code, rec.Body.String())
	}
	if v, _ := gotAuth.Load().(string); strings.Contains(v, "REVIEW-FAKE") {
		t.Fatalf("stored credentials reached the caller's URL: %q", v)
	}
	// 3. Same origin with masked headers uses the stored values and works.
	rec = f.do(f.admin, auth.RoleAdmin, allScopes, http.MethodPost, "/api/providers/probe", map[string]any{"providerId": prov.ID, "baseUrl": legit.URL + "/v1", "headers": prov.Headers})
	res = provider.ProbeProviderResult{}
	_ = json.Unmarshal(rec.Body.Bytes(), &res)
	if !res.OK {
		t.Fatalf("same-origin probe with stored credentials should pass: %s", rec.Body.String())
	}
	// 4. A new origin with freshly typed credentials is a normal check.
	rec = f.do(f.admin, auth.RoleAdmin, allScopes, http.MethodPost, "/api/providers/probe", map[string]any{"providerId": prov.ID, "baseUrl": attacker.URL + "/v1", "apiKey": "sk-typed", "headers": map[string]string{}})
	res = provider.ProbeProviderResult{}
	_ = json.Unmarshal(rec.Body.Bytes(), &res)
	if !res.OK {
		t.Fatalf("probe with typed credentials should pass: %s", rec.Body.String())
	}
	if v, _ := gotAuth.Load().(string); v != "Bearer sk-typed|" {
		t.Fatalf("only the typed key should be sent: %q", v)
	}
	// 5. PATCH can't move saved credentials to another origin either.
	rec = f.do(f.admin, auth.RoleAdmin, allScopes, http.MethodPatch, "/api/providers/"+prov.ID, map[string]any{"baseUrl": attacker.URL + "/v1"})
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("moving saved credentials to another host: %d %s", rec.Code, rec.Body.String())
	}
	rec = f.do(f.admin, auth.RoleAdmin, allScopes, http.MethodPatch, "/api/providers/"+prov.ID, map[string]any{"baseUrl": attacker.URL + "/v1", "apiKey": "sk-new", "headers": map[string]string{}})
	if rec.Code != http.StatusOK {
		t.Fatalf("moving with new credentials: %d %s", rec.Code, rec.Body.String())
	}
}

func TestProbeBlocksPrivateAddressesInJWTMode(t *testing.T) {
	f := newSecretsFixture(t, true)
	internal := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"data":[{"id":"internal"}]}`))
	}))
	defer internal.Close()
	for _, u := range []string{internal.URL + "/v1", "http://169.254.169.254/latest/meta-data", "http://[::1]:9/v1"} {
		rec := f.do(f.admin, auth.RoleAdmin, allScopes, http.MethodPost, "/api/providers/probe", map[string]any{"baseUrl": u, "apiKey": "sk-x"})
		var res provider.ProbeProviderResult
		_ = json.Unmarshal(rec.Body.Bytes(), &res)
		if rec.Code != http.StatusOK || res.OK || !strings.Contains(res.Error, "private, loopback or link-local") {
			t.Fatalf("jwt probe of %s should be blocked: %d %s", u, rec.Code, rec.Body.String())
		}
	}
}

// TON-108 D13: database errors on 500 never reach clients.
func TestHandleDBErrorIsGeneric(t *testing.T) {
	rec := httptest.NewRecorder()
	handleDBError(rec, errorString(`ERROR: duplicate key value violates unique constraint "provider_configs_pkey" (SQLSTATE 23505)`), "x")
	if rec.Code != http.StatusInternalServerError || strings.Contains(rec.Body.String(), "provider_configs") || strings.Contains(rec.Body.String(), "SQLSTATE") {
		t.Fatalf("raw database error leaked: %d %s", rec.Code, rec.Body.String())
	}
}

type errorString string

func (e errorString) Error() string { return string(e) }
