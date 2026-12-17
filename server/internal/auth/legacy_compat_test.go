package auth

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/config"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/kv"
)

// TON-187: cookies, tokens and secrets minted before the rename (ton618_*, ton_*, ton_ls_)
// must keep working; new ones use the galaxia_* names.

func TestHasTokenPrefixAcceptsNewAndLegacyNames(t *testing.T) {
	for _, tc := range []struct {
		token, prefix string
		want          bool
	}{
		{"galaxia_sk_abc", APIKeyPrefix, true},
		{"ton_sk_abc", APIKeyPrefix, true},
		{"galaxia_nt_abc", NodeTokenPrefix, true},
		{"ton_nt_abc", NodeTokenPrefix, true},
		{"galaxia_tt_abc", TurnTokenPrefix, true},
		{"ton_tt_abc", TurnTokenPrefix, true},
		{"galaxia_ss_abc", SessionPrefix, true},
		{"ton_ss_abc", SessionPrefix, true},
		{"galaxia_ls_abc", LocalSecretPrefix, true},
		{"ton_ls_abc", LocalSecretPrefix, true},
		{"ton_sk_abc", TurnTokenPrefix, false},
		{"other", APIKeyPrefix, false},
	} {
		if got := HasTokenPrefix(tc.token, tc.prefix); got != tc.want {
			t.Errorf("HasTokenPrefix(%q, %q) = %v, want %v", tc.token, tc.prefix, got, tc.want)
		}
	}
	if APIKeyPrefix != "galaxia_sk_" || NodeTokenPrefix != "galaxia_nt_" || TurnTokenPrefix != "galaxia_tt_" ||
		SessionPrefix != "galaxia_ss_" || LocalSecretPrefix != "galaxia_ls_" {
		t.Fatal("new tokens must be minted with the galaxia_* prefixes")
	}
}

func TestSessionCookiesReadOldNames(t *testing.T) {
	const tok = "ton_ss_legacytoken"
	req := httptest.NewRequest("GET", "/", nil)
	req.AddCookie(&http.Cookie{Name: LegacySessionCookie, Value: tok})
	if LegacySessionCookie != "ton618_session" || SessionCookie != "galaxia_session" {
		t.Fatalf("cookie names: new=%q legacy=%q", SessionCookie, LegacySessionCookie)
	}
	if got := SessionToken(req); got != tok {
		t.Fatalf("SessionToken(legacy cookie) = %q, want %q", got, tok)
	}
	// The new cookie wins when both are present.
	req.AddCookie(&http.Cookie{Name: SessionCookie, Value: "galaxia_ss_new"})
	if got := SessionToken(req); got != "galaxia_ss_new" {
		t.Fatalf("SessionToken(new cookie) = %q", got)
	}
	// A legacy cookie with a foreign value is not a session.
	bad := httptest.NewRequest("GET", "/", nil)
	bad.AddCookie(&http.Cookie{Name: LegacySessionCookie, Value: "not-a-session"})
	if got := SessionToken(bad); got != "" {
		t.Fatalf("SessionToken(foreign) = %q", got)
	}

	mreq := httptest.NewRequest("GET", "/", nil)
	mreq.AddCookie(&http.Cookie{Name: LegacyMockSessionCookie, Value: "ton_ss_mock"})
	if MockSessionCookie != "galaxia_mock_session" || LegacyMockSessionCookie != "ton618_mock_session" {
		t.Fatalf("mock cookie names: new=%q legacy=%q", MockSessionCookie, LegacyMockSessionCookie)
	}
	if got := MockSessionToken(mreq); got != "ton_ss_mock" {
		t.Fatalf("MockSessionToken(legacy cookie) = %q", got)
	}
}

func TestLocalSecretAcceptsLegacyPrefixAndCookie(t *testing.T) {
	dir := t.TempDir()
	legacy := "ton_ls_" + strings.Repeat("a", 43)
	path := filepath.Join(dir, "local-secret")
	if err := os.WriteFile(path, []byte(legacy+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	got, err := ReadLocalSecret(path)
	if err != nil || got != legacy {
		t.Fatalf("ReadLocalSecret(legacy file) = %q, %v", got, err)
	}
	// A freshly created secret uses the new prefix.
	fresh := filepath.Join(dir, "fresh-secret")
	created, isNew, err := LoadOrCreateLocalSecret(fresh)
	if err != nil || !isNew || !strings.HasPrefix(created, "galaxia_ls_") {
		t.Fatalf("LoadOrCreateLocalSecret = %q new=%v err=%v", created, isNew, err)
	}
	if _, err := ReadLocalSecret(fresh); err != nil {
		t.Fatalf("new secret unreadable: %v", err)
	}

	svc := NewService(nil, kv.NewMemory(), config.Config{AuthMode: "local"}, Options{LocalSecret: legacy})
	if LocalSecretCookie != "galaxia_ls" || LegacyLocalSecretCookie != "ton618_ls" {
		t.Fatalf("local secret cookies: new=%q legacy=%q", LocalSecretCookie, LegacyLocalSecretCookie)
	}
	// The pre-rename ton618_ls cookie still authenticates the browser as the local owner.
	old := httptest.NewRequest("GET", "/", nil)
	old.AddCookie(&http.Cookie{Name: LegacyLocalSecretCookie, Value: legacy})
	if !svc.localSecretCookie(old) {
		t.Fatal("legacy ton618_ls cookie rejected")
	}
	freshReq := httptest.NewRequest("GET", "/", nil)
	freshReq.AddCookie(&http.Cookie{Name: LocalSecretCookie, Value: legacy})
	if !svc.localSecretCookie(freshReq) {
		t.Fatal("galaxia_ls cookie rejected")
	}
	// The login link sets the new cookie name.
	rec := httptest.NewRecorder()
	req := httptest.NewRequest("GET", "/?ls="+legacy, nil)
	svc.LocalLoginHandler(http.NotFoundHandler()).ServeHTTP(rec, req)
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("login handler status %d", rec.Code)
	}
	found := false
	for _, c := range rec.Result().Cookies() {
		if c.Name == LocalSecretCookie && c.Value == legacy {
			found = true
		}
	}
	if !found {
		t.Fatalf("login did not set the %s cookie: %v", LocalSecretCookie, rec.Result().Cookies())
	}
}

// legacySessionStore is a SessionStore that serves one pre-rename session token (ton_ss_…).
type legacySessionStore struct {
	row   db.SessionRow
	users map[string]db.GitHubUserRow
}

func (s *legacySessionStore) CreateSession(context.Context, db.SessionRow) (db.SessionRow, error) {
	return db.SessionRow{}, nil
}
func (s *legacySessionStore) GetSessionByTokenHash(_ context.Context, h string) (db.SessionRow, error) {
	if h == s.row.TokenHash {
		return s.row, nil
	}
	return db.SessionRow{}, db.ErrNotFound
}
func (s *legacySessionStore) TouchSession(context.Context, string, time.Time) error  { return nil }
func (s *legacySessionStore) RevokeSession(context.Context, string, time.Time) error { return nil }
func (s *legacySessionStore) GetGitHubUser(_ context.Context, id string) (db.GitHubUserRow, error) {
	if u, ok := s.users[id]; ok {
		return u, nil
	}
	return db.GitHubUserRow{}, db.ErrNotFound
}

func TestResolveSessionAcceptsLegacyTokenPrefixAndCookie(t *testing.T) {
	now := time.Date(2026, 12, 17, 10, 0, 0, 0, time.UTC)
	tok := "ton_ss_" + strings.Repeat("b", 43)
	store := &legacySessionStore{
		row: db.SessionRow{
			ID: "sess-1", SID: "sid-1", UserID: "u-1", WorkspaceID: "default",
			TokenHash: HashSecret(tok), CreatedAt: now.Add(-time.Hour), ExpiresAt: now.Add(24 * time.Hour), Delivered: true,
		},
		users: map[string]db.GitHubUserRow{"u-1": {UserID: "u-1", WorkspaceID: "default", Role: "owner", Name: "Owner"}},
	}
	svc := NewService(nil, kv.NewMemory(), config.Config{AuthMode: "jwt"}, Options{Now: func() time.Time { return now }})
	svc.SetSessionStore(store)

	req := httptest.NewRequest("GET", "/", nil)
	req.AddCookie(&http.Cookie{Name: LegacySessionCookie, Value: tok})
	p, err := svc.resolveSession(req)
	if err != nil {
		t.Fatalf("legacy session cookie rejected: %v", err)
	}
	if p.UserID != "u-1" || p.SessionID != "sess-1" {
		t.Fatalf("principal = %+v", p)
	}
	// Bearer resolution (desktop/CLI session token) accepts the legacy prefix too.
	if p, err := svc.ResolveToken(context.Background(), tok); err != nil || p.UserID != "u-1" {
		t.Fatalf("ResolveToken(legacy session) = %+v, %v", p, err)
	}
}
