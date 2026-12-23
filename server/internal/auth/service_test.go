package auth_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/config"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/kv"
	"github.com/SnowingFox/ton618/server/internal/node"
	"github.com/SnowingFox/ton618/server/internal/telemetry"
	"github.com/SnowingFox/ton618/server/internal/testdb"
)

// memStore is an in-memory auth.Store.
type memStore struct {
	mu     sync.Mutex
	keys   map[string]db.APIKeyRow
	nodes  map[string]db.NodeTokenRow
	roles  map[string]string
	rpm    int
	touchK int
}

func newMemStore() *memStore {
	return &memStore{keys: map[string]db.APIKeyRow{}, nodes: map[string]db.NodeTokenRow{}, roles: map[string]string{"u-owner": "owner", "u-member": "member", "u-admin": "admin"}}
}

func (m *memStore) CreateAPIKey(_ context.Context, k db.APIKeyRow) (db.APIKeyRow, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.keys[k.ID] = k
	return k, nil
}
func (m *memStore) GetAPIKeyBySecretHash(_ context.Context, h string) (db.APIKeyRow, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, k := range m.keys {
		if k.SecretHash == h {
			k.MemberRole, k.PlanRPM = m.roles[k.UserID], m.rpm
			return k, nil
		}
	}
	return db.APIKeyRow{}, db.ErrNotFound
}
func (m *memStore) GetAPIKey(_ context.Context, ws, id string) (db.APIKeyRow, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if k, ok := m.keys[id]; ok && k.WorkspaceID == ws {
		return k, nil
	}
	return db.APIKeyRow{}, db.ErrNotFound
}
func (m *memStore) ListAPIKeys(_ context.Context, ws string) ([]db.APIKeyRow, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := []db.APIKeyRow{}
	for _, k := range m.keys {
		if k.WorkspaceID == ws {
			out = append(out, k)
		}
	}
	return out, nil
}
func (m *memStore) RevokeAPIKey(_ context.Context, ws, id string, at time.Time) (db.APIKeyRow, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	k, ok := m.keys[id]
	if !ok || k.WorkspaceID != ws {
		return db.APIKeyRow{}, db.ErrNotFound
	}
	if k.RevokedAt == nil {
		k.RevokedAt = &at
	}
	m.keys[id] = k
	return k, nil
}
func (m *memStore) TouchAPIKey(context.Context, string, time.Time) error {
	m.mu.Lock()
	m.touchK++
	m.mu.Unlock()
	return nil
}
func (m *memStore) CreateNodeToken(_ context.Context, t db.NodeTokenRow) (db.NodeTokenRow, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.nodes[t.ID] = t
	return t, nil
}
func (m *memStore) GetNodeTokenBySecretHash(_ context.Context, h string) (db.NodeTokenRow, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, t := range m.nodes {
		if t.SecretHash == h {
			return t, nil
		}
	}
	return db.NodeTokenRow{}, db.ErrNotFound
}
func (*memStore) CountLiveNodeTokens(context.Context, string, time.Time) (int, error) { return 0, nil }

func (m *memStore) RevokeNodeTokens(_ context.Context, nodeID string, at time.Time) (int64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var n int64
	for id, t := range m.nodes {
		if t.NodeID == nodeID && t.RevokedAt == nil {
			t.RevokedAt = &at
			m.nodes[id] = t
			n++
		}
	}
	return n, nil
}
func (m *memStore) BindNodeToken(_ context.Context, id, process string, _ time.Time) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	t := m.nodes[id]
	if t.BoundTo == "" {
		t.BoundTo = process
		m.nodes[id] = t
	}
	return t.BoundTo == process, nil
}
func (m *memStore) TouchNodeToken(context.Context, string, time.Time) error { return nil }

type clock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *clock) now() time.Time { c.mu.Lock(); defer c.mu.Unlock(); return c.t }
func (c *clock) add(d time.Duration) {
	c.mu.Lock()
	c.t = c.t.Add(d)
	c.mu.Unlock()
}

func newService(t *testing.T, mode string) (*auth.Service, *memStore, *clock, *kv.Memory) {
	t.Helper()
	store := newMemStore()
	clk := &clock{t: time.Date(2026, 12, 11, 10, 0, 0, 0, time.UTC)}
	mem := kv.NewMemory()
	svc := auth.NewService(store, mem, config.Config{AuthMode: mode}, auth.Options{Now: clk.now})
	return svc, store, clk, mem
}

var owner = auth.Principal{Kind: auth.PrincipalLocalOwner, WorkspaceID: "default", UserID: "u-owner", Role: auth.RoleOwner}

func TestSecretShapeAndHashing(t *testing.T) {
	re := regexp.MustCompile(`^ton_sk_[0-9A-Za-z]{43}$`)
	seen := map[string]bool{}
	for i := 0; i < 200; i++ {
		s, err := auth.NewSecret(auth.APIKeyPrefix)
		if err != nil {
			t.Fatal(err)
		}
		if !re.MatchString(s) {
			t.Fatalf("secret %q has the wrong shape", s)
		}
		if seen[s] {
			t.Fatalf("duplicate secret %q", s)
		}
		seen[s] = true
		if h := auth.HashSecret(s); len(h) != 64 || h != auth.HashSecret(s) || h == auth.HashSecret(s+"x") {
			t.Fatalf("hash of %q: %q", s, h)
		}
		if p := auth.DisplayPrefix(s); len(p) != 13 || !strings.HasPrefix(s, p) {
			t.Fatalf("prefix %q of %q", p, s)
		}
	}
}

func TestAPIKeyLifecycle(t *testing.T) {
	svc, store, clk, _ := newService(t, "local")
	ctx := context.Background()

	created, err := svc.CreateAPIKey(ctx, owner, auth.CreateAPIKeyInput{Name: "ci", Scopes: []auth.Scope{auth.ScopeGateway, auth.ScopeThreads}, ExpiresInDays: 30})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(created.Secret, auth.APIKeyPrefix) || created.Key.Prefix != created.Secret[:13] || created.Key.ExpiresAt == "" {
		t.Fatalf("created %+v", created)
	}
	row := store.keys[created.Key.ID]
	if row.SecretHash != auth.HashSecret(created.Secret) || strings.Contains(row.SecretHash, created.Secret) {
		t.Fatalf("stored hash %q", row.SecretHash)
	}

	p, err := svc.ResolveToken(ctx, created.Secret)
	if err != nil {
		t.Fatal(err)
	}
	if p.Kind != auth.PrincipalUser || p.APIKeyID != created.Key.ID || p.UserID != "u-owner" || p.Role != auth.RoleOwner ||
		!p.HasScope(auth.ScopeGateway) || p.HasScope(auth.ScopeAdmin) || p.RateLimitRPM != auth.DefaultAPIRateLimitRPM {
		t.Fatalf("principal %+v", p)
	}
	// A plan rpm applies when the key has none.
	store.rpm = 300
	if p, _ := svc.ResolveToken(ctx, created.Secret); p.RateLimitRPM != 300 {
		t.Fatalf("plan rpm: %d", p.RateLimitRPM)
	}

	if _, err := svc.ResolveToken(ctx, created.Secret+"x"); err == nil {
		t.Fatal("tampered secret resolved")
	}
	if _, err := svc.ResolveToken(ctx, "ton_sk_unknown"); err == nil {
		t.Fatal("unknown key resolved")
	}

	// Expiry.
	clk.add(31 * 24 * time.Hour)
	if _, err := svc.ResolveToken(ctx, created.Secret); err == nil || !strings.Contains(err.Error(), "expired") {
		t.Fatalf("expired key: %v", err)
	}
	clk.add(-31 * 24 * time.Hour)

	// Revocation.
	if _, err := svc.RevokeAPIKey(ctx, owner, created.Key.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.ResolveToken(ctx, created.Secret); err == nil || !strings.Contains(err.Error(), "revoked") {
		t.Fatalf("revoked key: %v", err)
	}
}

func TestAPIKeyCreationLimits(t *testing.T) {
	svc, _, _, _ := newService(t, "local")
	ctx := context.Background()
	member := auth.Principal{Kind: auth.PrincipalUser, WorkspaceID: "default", UserID: "u-member", Role: auth.RoleMember, APIKeyID: "k1", Scopes: []auth.Scope{auth.ScopeThreads, auth.ScopeRead}}

	for name, tc := range map[string]struct {
		p      auth.Principal
		in     auth.CreateAPIKeyInput
		reject bool
	}{
		"default scope is gateway":       {p: owner, in: auth.CreateAPIKeyInput{Name: "a"}},
		"unknown scope":                  {p: owner, in: auth.CreateAPIKeyInput{Name: "a", Scopes: []auth.Scope{"root"}}, reject: true},
		"empty name":                     {p: owner, in: auth.CreateAPIKeyInput{Name: " "}, reject: true},
		"member cannot mint admin":       {p: member, in: auth.CreateAPIKeyInput{Name: "a", Scopes: []auth.Scope{auth.ScopeAdmin}}, reject: true},
		"member cannot mint full access": {p: member, in: auth.CreateAPIKeyInput{Name: "a", Scopes: []auth.Scope{auth.ScopeAll}}, reject: true},
		"key cannot exceed its scopes":   {p: member, in: auth.CreateAPIKeyInput{Name: "a", Scopes: []auth.Scope{auth.ScopeMachines}}, reject: true},
		"key may mint a subset":          {p: member, in: auth.CreateAPIKeyInput{Name: "a", Scopes: []auth.Scope{auth.ScopeRead}}},
		"member cannot mint service key": {p: member, in: auth.CreateAPIKeyInput{Name: "a", Scopes: []auth.Scope{auth.ScopeRead}, Kind: "service"}, reject: true},
	} {
		created, err := svc.CreateAPIKey(ctx, tc.p, tc.in)
		if tc.reject != (err != nil) {
			t.Fatalf("%s: err=%v", name, err)
		}
		if name == "default scope is gateway" && (len(created.Key.Scopes) != 1 || created.Key.Scopes[0] != auth.ScopeGateway) {
			t.Fatalf("default scopes %+v", created.Key.Scopes)
		}
	}

	// Members see and revoke only their own keys.
	ownerKey, _ := svc.CreateAPIKey(ctx, owner, auth.CreateAPIKeyInput{Name: "owner"})
	plain := auth.Principal{Kind: auth.PrincipalUser, WorkspaceID: "default", UserID: "u-member", Role: auth.RoleMember, Scopes: []auth.Scope{auth.ScopeRead}}
	list, _ := svc.ListAPIKeys(ctx, plain)
	for _, k := range list {
		if k.UserID != "u-member" {
			t.Fatalf("member sees %+v", k)
		}
	}
	if _, err := svc.RevokeAPIKey(ctx, plain, ownerKey.Key.ID); err == nil {
		t.Fatal("member revoked the owner's key")
	}
}

func TestTurnTokens(t *testing.T) {
	svc, _, clk, mem := newService(t, "local")
	ctx := context.Background()
	tok, err := svc.IssueTurnToken(ctx, "default", "th1", "tu1", "official", "official", 30*24*time.Hour)
	if err != nil || !strings.HasPrefix(tok, auth.TurnTokenPrefix) {
		t.Fatalf("issue: %q %v", tok, err)
	}
	p, err := svc.ResolveToken(ctx, tok)
	if err != nil || p.Kind != auth.PrincipalTurn || p.ThreadID != "th1" || p.TurnID != "tu1" || p.RouteID != "official" || p.WorkspaceID != "default" {
		t.Fatalf("resolve: %+v %v", p, err)
	}

	// kv-backed: a second server instance sharing the store resolves it.
	other := auth.NewService(newMemStore(), mem, config.Config{AuthMode: "local"}, auth.Options{Now: clk.now})
	if p2, err := other.ResolveToken(ctx, tok); err != nil || p2.TurnID != "tu1" {
		t.Fatalf("other instance: %+v %v", p2, err)
	}

	// TTL is capped at 8h.
	clk.add(8*time.Hour + time.Second)
	if _, err := svc.ResolveToken(ctx, tok); err == nil {
		t.Fatal("token outlived the 8h cap")
	}
	clk.add(-8*time.Hour - time.Second)

	// Revoked on turn end, everywhere.
	svc.RevokeTurnToken(ctx, tok)
	if _, err := svc.ResolveToken(ctx, tok); err == nil {
		t.Fatal("revoked turn token resolved")
	}
	fresh := auth.NewService(newMemStore(), mem, config.Config{AuthMode: "local"}, auth.Options{Now: clk.now})
	if _, err := fresh.ResolveToken(ctx, tok); err == nil {
		t.Fatal("revoked turn token resolved from kv")
	}
}

// req is a request from remote with Host 127.0.0.1:8618 (what the browser, the desktop app and
// the CLI send); headers["Host"] overrides it.
func req(remote string, headers map[string]string) *http.Request {
	r := httptest.NewRequest(http.MethodGet, "/api/threads", nil)
	r.RemoteAddr = remote
	r.Host = "127.0.0.1:8618"
	for k, v := range headers {
		if strings.EqualFold(k, "Host") {
			r.Host = v
			continue
		}
		r.Header.Set(k, v)
	}
	return r
}

func TestLoopbackResolveNotSpoofable(t *testing.T) {
	svc, _, _, _ := newService(t, "local")
	cases := []struct {
		name    string
		remote  string
		headers map[string]string
		want    auth.PrincipalKind
	}{
		{"ipv4 loopback", "127.0.0.1:5000", nil, auth.PrincipalLocalOwner},
		{"ipv6 loopback", "[::1]:5000", nil, auth.PrincipalLocalOwner},
		{"container bridge", "192.168.5.2:5000", nil, auth.PrincipalAnonymous},
		{"spoofed xff", "192.168.5.2:5000", map[string]string{"X-Forwarded-For": "127.0.0.1"}, auth.PrincipalAnonymous},
		{"spoofed real ip", "10.0.0.9:5000", map[string]string{"X-Real-IP": "127.0.0.1", "True-Client-IP": "::1"}, auth.PrincipalAnonymous},
		{"proxy on loopback keeps local", "127.0.0.1:5000", map[string]string{"X-Forwarded-For": "8.8.8.8"}, auth.PrincipalLocalOwner},
	}
	for _, tc := range cases {
		var got auth.Principal
		// RealIP (chi) rewrites RemoteAddr from forwarding headers; CapturePeer runs first.
		h := auth.CapturePeer(realIP(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
			got, _ = svc.Resolve(r)
		})))
		h.ServeHTTP(httptest.NewRecorder(), req(tc.remote, tc.headers))
		if got.Kind != tc.want {
			t.Fatalf("%s: got %s want %s", tc.name, got.Kind, tc.want)
		}
	}

	// jwt mode never trusts loopback.
	jwt, _, _, _ := newService(t, "jwt")
	if p, _ := jwt.Resolve(req("127.0.0.1:1", nil)); p.Kind != auth.PrincipalAnonymous {
		t.Fatalf("jwt loopback: %s", p.Kind)
	}
	// A bad token on loopback is an error, never the local owner.
	if _, err := svc.Resolve(req("127.0.0.1:1", map[string]string{"Authorization": "Bearer ton_sk_nope"})); err == nil {
		t.Fatal("bad token on loopback resolved")
	}
	// Trusted networks (docker-compose bridge) count as local.
	trusted := auth.NewService(newMemStore(), nil, config.Config{AuthMode: "local", AuthTrustedNetworks: "172.17.0.0/16, 10.1.2.3"}, auth.Options{})
	for remote, want := range map[string]auth.PrincipalKind{"172.17.0.1:9": auth.PrincipalLocalOwner, "10.1.2.3:9": auth.PrincipalLocalOwner, "10.1.2.4:9": auth.PrincipalAnonymous} {
		if p, _ := trusted.Resolve(req(remote, nil)); p.Kind != want {
			t.Fatalf("trusted %s: %s", remote, p.Kind)
		}
	}
}

// realIP mimics chi's middleware.RealIP (trusts forwarding headers).
func realIP(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		for _, h := range []string{"True-Client-IP", "X-Real-IP", "X-Forwarded-For"} {
			if v := r.Header.Get(h); v != "" {
				r.RemoteAddr = strings.TrimSpace(strings.Split(v, ",")[0])
				break
			}
		}
		next.ServeHTTP(w, r)
	})
}

type auditSink struct {
	telemetry.NoopSink
	mu     sync.Mutex
	audits []telemetry.AuditEntry
}

func (s *auditSink) Audit(a telemetry.AuditEntry) {
	s.mu.Lock()
	s.audits = append(s.audits, a)
	s.mu.Unlock()
}

func TestNodeAuthenticator(t *testing.T) {
	store := newMemStore()
	sink := &auditSink{}
	svc := auth.NewService(store, nil, config.Config{AuthMode: "local"}, auth.Options{Telemetry: sink})
	ctx := context.Background()
	machineTok, err := svc.IssueNodeToken(ctx, "default", "machine-m1", "machine", "m1", 3, 0)
	if err != nil {
		t.Fatal(err)
	}
	deviceTok, err := svc.IssueNodeToken(ctx, "default", "device-ab12", "device", "", 0, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.IssueNodeToken(ctx, "default", "machine-m2", "machine", "", 1, 0); err == nil {
		t.Fatal("machine token without machine id")
	}
	authn := svc.NodeAuthenticator()
	upgrade := func(remote, bearer string) *http.Request {
		r := httptest.NewRequest(http.MethodGet, "/ws/nodes", nil)
		r.RemoteAddr = remote
		r.Host = "127.0.0.1:8618"
		if bearer != "" {
			r.Header.Set("Authorization", "Bearer "+bearer)
		}
		return r
	}

	// Machine token: identity from the token row, generation fenced.
	id, err := authn(upgrade("192.168.5.2:1", machineTok), node.RegisterPayload{NodeID: "machine-m1", Kind: "machine", MachineID: "m1", Generation: 3})
	if err != nil || id.NodeID != "machine-m1" || id.Kind != "machine" || id.MachineID != "m1" || id.Generation != 3 || id.WorkspaceID != "default" {
		t.Fatalf("machine: %+v %v", id, err)
	}
	if id.CredentialID == "" {
		t.Fatal("the identity must name its token: running streams continue only with the same one")
	}
	if _, err := authn(upgrade("192.168.5.2:1", ""), node.RegisterPayload{NodeID: "machine-m1", Token: machineTok, Generation: 2}); err == nil {
		t.Fatal("stale generation accepted")
	}
	if _, err := authn(upgrade("192.168.5.2:1", machineTok), node.RegisterPayload{NodeID: "machine-other", Generation: 3}); err == nil {
		t.Fatal("token for another node id accepted")
	}
	// Token in the payload; claimed id empty → the token's.
	if id, err := authn(upgrade("10.0.0.5:1", ""), node.RegisterPayload{Token: deviceTok, Kind: "daemon"}); err != nil || id.NodeID != "device-ab12" || id.Kind != "device" || id.MachineID != "" {
		t.Fatalf("device: %+v %v", id, err)
	}
	// Loopback without token: legacy desktop daemon.
	if id, err := authn(upgrade("127.0.0.1:1", ""), node.RegisterPayload{NodeID: "laptop"}); err != nil || id.Kind != "daemon" || id.NodeID != "laptop" {
		t.Fatalf("loopback daemon: %+v %v", id, err)
	}
	// ...but never as a machine or a paired device.
	if _, err := authn(upgrade("127.0.0.1:1", ""), node.RegisterPayload{NodeID: "machine-m1"}); err == nil {
		t.Fatal("tokenless loopback claimed a machine node id")
	}
	if _, err := authn(upgrade("127.0.0.1:1", ""), node.RegisterPayload{NodeID: "x", Kind: "device"}); err == nil {
		t.Fatal("tokenless loopback registered as a device")
	}
	// Remote without token: rejected (and audited).
	if _, err := authn(upgrade("192.168.5.2:1", ""), node.RegisterPayload{NodeID: "laptop"}); err == nil {
		t.Fatal("remote tokenless daemon accepted")
	}
	if len(sink.audits) == 0 || sink.audits[len(sink.audits)-1].Action != "auth.denied" {
		t.Fatalf("audits %+v", sink.audits)
	}
	// Wrong token kinds and revoked tokens.
	apiKey, _ := svc.CreateAPIKey(ctx, owner, auth.CreateAPIKeyInput{Name: "k"})
	if _, err := authn(upgrade("10.0.0.5:1", apiKey.Secret), node.RegisterPayload{}); err == nil {
		t.Fatal("API key accepted as node token")
	}
	if err := svc.RevokeNodeTokens(ctx, "device-ab12"); err != nil {
		t.Fatal(err)
	}
	if _, err := authn(upgrade("10.0.0.5:1", deviceTok), node.RegisterPayload{}); err == nil {
		t.Fatal("revoked device token accepted")
	}
	// Node tokens resolve to node principals for other callers.
	if p, err := svc.ResolveToken(ctx, machineTok); err != nil || p.Kind != auth.PrincipalNode || p.MachineID != "m1" || p.Generation != 3 {
		t.Fatalf("node principal: %+v %v", p, err)
	}
	// jwt mode: loopback needs a token too.
	jwt := auth.NewService(store, nil, config.Config{AuthMode: "jwt"}, auth.Options{})
	if _, err := jwt.NodeAuthenticator()(upgrade("127.0.0.1:1", ""), node.RegisterPayload{NodeID: "laptop"}); err == nil {
		t.Fatal("jwt loopback tokenless daemon accepted")
	}
}

func TestRateLimiter(t *testing.T) {
	mem := kv.NewMemory()
	lim := auth.NewRateLimiter(mem)
	clk := &clock{t: time.Date(2026, 12, 11, 10, 0, 10, 0, time.UTC)}
	lim.SetClock(clk.now)
	ctx := context.Background()
	p := auth.Principal{Kind: auth.PrincipalUser, APIKeyID: "k1", RateLimitRPM: 3}
	for i := 0; i < 3; i++ {
		if ok, _ := lim.Allow(ctx, p); !ok {
			t.Fatalf("request %d refused", i)
		}
	}
	ok, retry := lim.Allow(ctx, p)
	if ok || retry != 50 {
		t.Fatalf("4th request: ok=%v retry=%d", ok, retry)
	}
	// Other keys and non-key principals are independent / unlimited.
	if ok, _ := lim.Allow(ctx, auth.Principal{Kind: auth.PrincipalUser, APIKeyID: "k2", RateLimitRPM: 3}); !ok {
		t.Fatal("other key limited")
	}
	for i := 0; i < 10; i++ {
		if ok, _ := lim.Allow(ctx, owner); !ok {
			t.Fatal("local owner limited")
		}
	}
	// The next minute window resets.
	clk.add(time.Minute)
	if ok, _ := lim.Allow(ctx, p); !ok {
		t.Fatal("new window refused")
	}

	rec := httptest.NewRecorder()
	auth.WriteRateLimited(rec, 7)
	if rec.Code != http.StatusTooManyRequests || rec.Header().Get("Retry-After") != "7" ||
		!strings.Contains(rec.Body.String(), `"_tag":"ton618/RateLimited"`) || !strings.Contains(rec.Body.String(), `"retryAfterSeconds":7`) {
		t.Fatalf("429: %d %v %s", rec.Code, rec.Header(), rec.Body)
	}
}

// TestPostgresRepo exercises the real repository (skipped without TON618_TEST_DATABASE_URL).
func TestPostgresRepo(t *testing.T) {
	dsn := testdb.DSN(t)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	store, err := db.Open(ctx, dsn)
	if err != nil {
		t.Skipf("postgres unreachable: %v", err)
	}
	defer store.Close()
	if err := store.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	if err := store.SeedLocalDefaults(ctx); err != nil {
		t.Fatal(err)
	}
	svc := auth.NewService(store, kv.NewMemory(), config.Config{AuthMode: "local"}, auth.Options{})
	local := svc.LocalOwner()

	created, err := svc.CreateAPIKey(ctx, local, auth.CreateAPIKeyInput{Name: "repo-" + uuid.NewString()[:6], Scopes: []auth.Scope{auth.ScopeGateway, auth.ScopeRead}, RateLimitRPM: 5})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = store.Pool().Exec(context.Background(), `DELETE FROM api_keys WHERE id = $1`, created.Key.ID)
	})
	p, err := svc.ResolveToken(ctx, created.Secret)
	if err != nil || p.Role != auth.RoleOwner || p.RateLimitRPM != 5 || len(p.Scopes) != 2 {
		t.Fatalf("resolve: %+v %v", p, err)
	}
	list, err := svc.ListAPIKeys(ctx, local)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, k := range list {
		found = found || k.ID == created.Key.ID
	}
	if !found {
		t.Fatal("created key not listed")
	}
	if _, err := svc.RevokeAPIKey(ctx, local, created.Key.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.ResolveToken(ctx, created.Secret); err == nil {
		t.Fatal("revoked key resolved")
	}

	nodeID := "machine-" + uuid.NewString()[:8]
	tok, err := svc.IssueNodeToken(ctx, db.DefaultWorkspaceID, nodeID, "machine", strings.TrimPrefix(nodeID, "machine-"), 7, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = store.Pool().Exec(context.Background(), `DELETE FROM node_tokens WHERE node_id = $1`, nodeID)
	})
	r := httptest.NewRequest(http.MethodGet, "/ws/nodes", nil)
	r.RemoteAddr = "192.168.5.2:4000"
	r.Header.Set("Authorization", "Bearer "+tok)
	if id, err := svc.NodeAuthenticator()(r, node.RegisterPayload{NodeID: nodeID, Generation: 7}); err != nil || id.Generation != 7 {
		t.Fatalf("node auth: %+v %v", id, err)
	}
	if err := svc.RevokeNodeTokens(ctx, nodeID); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.NodeAuthenticator()(r, node.RegisterPayload{NodeID: nodeID, Generation: 7}); err == nil {
		t.Fatal("revoked node token accepted")
	}
}

// Docker Desktop and Colima deliver container traffic for host.docker.internal from a loopback
// peer: the Host header tells a local caller from a container on the main listener.
func TestLocalOwnerNeedsLocalHost(t *testing.T) {
	svc, _, _, _ := newService(t, "local")
	for _, tc := range []struct {
		host string
		want auth.PrincipalKind
	}{
		{"127.0.0.1:8618", auth.PrincipalLocalOwner},
		{"localhost:5178", auth.PrincipalLocalOwner}, // Vite dev server (changeOrigin off)
		{"LOCALHOST", auth.PrincipalLocalOwner},
		{"[::1]:8618", auth.PrincipalLocalOwner},
		{"app.localhost:8618", auth.PrincipalLocalOwner},
		{"0.0.0.0:8618", auth.PrincipalLocalOwner},
		{"host.docker.internal:8618", auth.PrincipalAnonymous},
		{"HOST.DOCKER.INTERNAL", auth.PrincipalAnonymous},
		{"gateway.docker.internal:8618", auth.PrincipalAnonymous},
		{"192.168.5.2:8618", auth.PrincipalAnonymous}, // Colima VM gateway IP
		{"172.17.0.1:8618", auth.PrincipalAnonymous},  // docker bridge gateway
		{"ton618.example.com", auth.PrincipalAnonymous},
		{"", auth.PrincipalAnonymous},
	} {
		if p, _ := svc.Resolve(req("127.0.0.1:5000", map[string]string{"Host": tc.host})); p.Kind != tc.want {
			t.Fatalf("Host %q: got %s want %s", tc.host, p.Kind, tc.want)
		}
	}
	// A configured trusted network is explicit: its peers need no particular Host.
	trusted := auth.NewService(newMemStore(), nil, config.Config{AuthMode: "local", AuthTrustedNetworks: "172.17.0.0/16"}, auth.Options{})
	if p, _ := trusted.Resolve(req("172.17.0.1:9", map[string]string{"Host": "ton618.lan:8618"})); p.Kind != auth.PrincipalLocalOwner {
		t.Fatalf("trusted network with LAN host: %s", p.Kind)
	}
}

// The machine listener never grants the local owner: every caller needs a token.
func TestUntrustedListenerResolve(t *testing.T) {
	svc, _, _, _ := newService(t, "local")
	ctx := context.Background()
	onMachine := func(r *http.Request) *http.Request { return r.WithContext(auth.WithUntrustedListener(r.Context())) }

	if auth.OnUntrustedListener(req("127.0.0.1:1", nil)) {
		t.Fatal("main listener flagged untrusted")
	}
	var seen bool
	auth.UntrustedListener(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) { seen = auth.OnUntrustedListener(r) })).
		ServeHTTP(httptest.NewRecorder(), req("127.0.0.1:1", nil))
	if !seen {
		t.Fatal("UntrustedListener middleware did not flag the request")
	}

	// Tokenless loopback with a perfectly local Host: anonymous on the machine listener.
	for _, host := range []string{"127.0.0.1:8628", "localhost:8628", "host.docker.internal:8628"} {
		r := onMachine(req("127.0.0.1:5000", map[string]string{"Host": host}))
		if svc.TrustedPeer(r) {
			t.Fatalf("machine listener trusted peer with Host %s", host)
		}
		if p, err := svc.Resolve(r); err != nil || p.Kind != auth.PrincipalAnonymous {
			t.Fatalf("machine listener tokenless %s: %+v %v", host, p, err)
		}
	}
	// Trusted networks don't apply there either.
	trusted := auth.NewService(newMemStore(), nil, config.Config{AuthMode: "local", AuthTrustedNetworks: "172.17.0.0/16"}, auth.Options{})
	if p, _ := trusted.Resolve(onMachine(req("172.17.0.1:9", nil))); p.Kind != auth.PrincipalAnonymous {
		t.Fatalf("trusted network on machine listener: %s", p.Kind)
	}

	// Tokens work: API key, turn token, node token.
	key, err := svc.CreateAPIKey(ctx, owner, auth.CreateAPIKeyInput{Name: "m", Scopes: []auth.Scope{auth.ScopeRead}})
	if err != nil {
		t.Fatal(err)
	}
	turnTok, err := svc.IssueTurnToken(ctx, "default", "th", "tu", "official", "official", time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	nodeTok, err := svc.IssueNodeToken(ctx, "default", "machine-m1", "machine", "m1", 1, 0)
	if err != nil {
		t.Fatal(err)
	}
	for tok, want := range map[string]auth.PrincipalKind{key.Secret: auth.PrincipalUser, turnTok: auth.PrincipalTurn, nodeTok: auth.PrincipalNode} {
		p, err := svc.Resolve(onMachine(req("127.0.0.1:5000", map[string]string{"Authorization": "Bearer " + tok})))
		if err != nil || p.Kind != want {
			t.Fatalf("machine listener %s: %+v %v", auth.DisplayPrefix(tok), p, err)
		}
	}
	// A bad token is still an error there.
	if _, err := svc.Resolve(onMachine(req("127.0.0.1:5000", map[string]string{"Authorization": "Bearer ton_sk_nope"}))); err == nil {
		t.Fatal("bad token resolved on the machine listener")
	}
}

// Tokenless daemons: only the desktop app's daemon on the main listener (loopback peer, local
// Host). Containers dialing host.docker.internal and anything on the machine listener need a
// node token.
func TestNodeAuthenticatorUntrusted(t *testing.T) {
	store := newMemStore()
	svc := auth.NewService(store, nil, config.Config{AuthMode: "local"}, auth.Options{})
	authn := svc.NodeAuthenticator()
	upgrade := func(host, bearer string, machineListener bool) *http.Request {
		r := httptest.NewRequest(http.MethodGet, "/ws/nodes", nil)
		r.RemoteAddr = "127.0.0.1:40000"
		r.Host = host
		if bearer != "" {
			r.Header.Set("Authorization", "Bearer "+bearer)
		}
		if machineListener {
			r = r.WithContext(auth.WithUntrustedListener(r.Context()))
		}
		return r
	}
	if id, err := authn(upgrade("127.0.0.1:8618", "", false), node.RegisterPayload{NodeID: "laptop"}); err != nil || id.Kind != "daemon" {
		t.Fatalf("desktop daemon: %+v %v", id, err)
	}
	if _, err := authn(upgrade("host.docker.internal:8618", "", false), node.RegisterPayload{NodeID: "sneaky"}); err == nil {
		t.Fatal("tokenless daemon via host.docker.internal accepted")
	}
	if _, err := authn(upgrade("192.168.5.2:8618", "", false), node.RegisterPayload{NodeID: "sneaky"}); err == nil {
		t.Fatal("tokenless daemon via the VM gateway IP accepted")
	}
	for _, host := range []string{"127.0.0.1:8628", "host.docker.internal:8628"} {
		if _, err := authn(upgrade(host, "", true), node.RegisterPayload{NodeID: "laptop"}); err == nil {
			t.Fatalf("tokenless daemon on the machine listener (Host %s) accepted", host)
		}
	}
	tok, err := svc.IssueNodeToken(context.Background(), "default", "machine-m9", "machine", "m9", 2, 0)
	if err != nil {
		t.Fatal(err)
	}
	if id, err := authn(upgrade("host.docker.internal:8628", tok, true), node.RegisterPayload{NodeID: "machine-m9", Kind: "machine", MachineID: "m9", Generation: 2}); err != nil || id.NodeID != "machine-m9" || id.Kind != "machine" {
		t.Fatalf("machine token on the machine listener: %+v %v", id, err)
	}
}

// TestAPIKeyRoleFollowsMembership (TON-105): a user key acts with its creator's membership role
// in the key's workspace (memStore.roles stands in for workspace_members) and is refused once
// the creator is not a member; service keys keep the member/admin-by-scope rule; in local mode
// the local owner's keys stay owner.
func TestAPIKeyRoleFollowsMembership(t *testing.T) {
	ctx := context.Background()
	for _, mode := range []string{"jwt", "local"} {
		svc, store, _, _ := newService(t, mode)
		mint := func(creator auth.Principal, in auth.CreateAPIKeyInput) string {
			t.Helper()
			in.Name = "k"
			c, err := svc.CreateAPIKey(ctx, creator, in)
			if err != nil {
				t.Fatalf("%s: mint %+v: %v", mode, in, err)
			}
			return c.Secret
		}
		human := func(uid string, role auth.Role) auth.Principal {
			return auth.Principal{Kind: auth.PrincipalUser, WorkspaceID: "ws-team", UserID: uid, Role: role, Scopes: []auth.Scope{auth.ScopeAll}}
		}
		memberKey := mint(human("u-member", auth.RoleMember), auth.CreateAPIKeyInput{Scopes: []auth.Scope{auth.ScopeRead}})
		adminKey := mint(human("u-admin", auth.RoleAdmin), auth.CreateAPIKeyInput{Scopes: []auth.Scope{auth.ScopeAll}})
		serviceKey := mint(human("u-admin", auth.RoleAdmin), auth.CreateAPIKeyInput{Kind: "service", Scopes: []auth.Scope{auth.ScopeRead}})

		if p, err := svc.ResolveToken(ctx, memberKey); err != nil || p.Role != auth.RoleMember {
			t.Fatalf("%s: member key = %+v (%v)", mode, p, err)
		}
		if p, err := svc.ResolveToken(ctx, adminKey); err != nil || p.Role != auth.RoleAdmin || !p.IsAdmin() {
			t.Fatalf("%s: admin key = %+v (%v)", mode, p, err)
		}
		// Demotion and removal take effect on the next use.
		store.mu.Lock()
		store.roles["u-admin"] = "member"
		delete(store.roles, "u-member")
		store.mu.Unlock()
		if p, err := svc.ResolveToken(ctx, adminKey); err != nil || p.Role != auth.RoleMember || p.IsAdmin() {
			t.Fatalf("%s: demoted admin key = %+v (%v)", mode, p, err)
		}
		if _, err := svc.ResolveToken(ctx, memberKey); !errors.Is(err, auth.ErrNotMember) || !errors.Is(err, auth.ErrUnauthorized) {
			t.Fatalf("%s: removed member key err = %v, want ErrNotMember", mode, err)
		}
		// A service key is the workspace's: member rights unless scoped admin, whoever left.
		if p, err := svc.ResolveToken(ctx, serviceKey); err != nil || p.Role != auth.RoleMember {
			t.Fatalf("%s: service key = %+v (%v)", mode, p, err)
		}
	}

	// Local mode: the local owner's key is owner even where it has no membership row.
	svc, _, _, _ := newService(t, "local")
	k, err := svc.CreateAPIKey(ctx, svc.LocalOwner(), auth.CreateAPIKeyInput{Name: "local", Scopes: []auth.Scope{auth.ScopeAll}})
	if err != nil {
		t.Fatal(err)
	}
	if p, err := svc.ResolveToken(ctx, k.Secret); err != nil || p.Role != auth.RoleOwner {
		t.Fatalf("local owner key = %+v (%v)", p, err)
	}
	// jwt mode never makes that exception.
	jsvc, _, _, _ := newService(t, "jwt")
	jk, err := jsvc.CreateAPIKey(ctx, jsvc.LocalOwner(), auth.CreateAPIKeyInput{Name: "x", Scopes: []auth.Scope{auth.ScopeAll}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := jsvc.ResolveToken(ctx, jk.Secret); !errors.Is(err, auth.ErrNotMember) {
		t.Fatalf("jwt non-member key err = %v", err)
	}
}

// TestRevokeUserTurnTokens (TON-105): a removed member's live turn tokens in that workspace
// stop resolving; other users' and other workspaces' tokens are untouched.
func TestRevokeUserTurnTokens(t *testing.T) {
	svc, _, _, _ := newService(t, "jwt")
	ctx := context.Background()
	mine, _ := svc.IssueTurnTokenForUser(ctx, "ws-team", "u-gone", "th1", "tu1", "", "", time.Hour)
	elsewhere, _ := svc.IssueTurnTokenForUser(ctx, "ws-other", "u-gone", "th2", "tu2", "", "", time.Hour)
	theirs, _ := svc.IssueTurnTokenForUser(ctx, "ws-team", "u-stays", "th3", "tu3", "", "", time.Hour)
	if n := svc.RevokeUserTurnTokens(ctx, "ws-team", "u-gone"); n != 1 {
		t.Fatalf("revoked %d tokens, want 1", n)
	}
	if _, err := svc.ResolveToken(ctx, mine); err == nil {
		t.Fatal("the removed member's turn token must stop resolving")
	}
	for _, tok := range []string{elsewhere, theirs} {
		if _, err := svc.ResolveToken(ctx, tok); err != nil {
			t.Fatalf("unrelated turn token: %v", err)
		}
	}
}
