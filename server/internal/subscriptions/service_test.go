package subscriptions

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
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

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/grants"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/target"
)

type memStore struct {
	mu   sync.Mutex
	rows map[string]db.ModelConnectionRow
}

func newMemStore() *memStore { return &memStore{rows: map[string]db.ModelConnectionRow{}} }

func (m *memStore) ListModelConnections(_ context.Context, userID, provider string) ([]db.ModelConnectionRow, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := []db.ModelConnectionRow{}
	for _, r := range m.rows {
		if r.UserID == userID && (provider == "" || r.Provider == provider) {
			out = append(out, r)
		}
	}
	return out, nil
}
func (m *memStore) GetModelConnection(_ context.Context, id string) (db.ModelConnectionRow, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	r, ok := m.rows[id]
	if !ok {
		return r, db.ErrNotFound
	}
	return r, nil
}
func (m *memStore) UpsertModelConnection(_ context.Context, r db.ModelConnectionRow) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if old, ok := m.rows[r.ID]; ok {
		r.CreatedAt = old.CreatedAt
	} else {
		r.CreatedAt = time.Now()
	}
	r.UpdatedAt = time.Now()
	m.rows[r.ID] = r
	return nil
}
func (m *memStore) SetModelConnectionStatus(_ context.Context, id, status, lastError string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	r := m.rows[id]
	r.Status, r.LastError = status, lastError
	m.rows[id] = r
	return nil
}
func (m *memStore) DeleteModelConnection(_ context.Context, id, userID string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if r, ok := m.rows[id]; !ok || r.UserID != userID {
		return db.ErrNotFound
	}
	delete(m.rows, id)
	return nil
}

func testBox(t *testing.T) *grants.SecretBox {
	t.Helper()
	b, err := grants.NewSecretBox([]byte("0123456789abcdef0123456789abcdef"))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func jwt(claims map[string]any) string {
	raw, _ := json.Marshal(claims)
	return "eyJhbGciOiJub25lIn0." + base64.RawURLEncoding.EncodeToString(raw) + ".sig"
}

// fakeOpenAI implements the device-code endpoints: pending until approved, then tokens.
type fakeOpenAI struct {
	srv      *httptest.Server
	approved atomic.Bool
	refresh  atomic.Int32
	exp      time.Time
	lastForm string
}

func newFakeOpenAI(t *testing.T) *fakeOpenAI {
	f := &fakeOpenAI{exp: time.Now().Add(10 * 24 * time.Hour)}
	f.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case codexUserCodePath:
			if !strings.Contains(string(body), CodexClientID) {
				http.Error(w, `{"error":{"code":"bad_client"}}`, 400)
				return
			}
			_, _ = io.WriteString(w, `{"device_auth_id":"dev_1","user_code":"ABCD-EFGH","interval":"1","expires_at":"`+time.Now().Add(time.Minute).UTC().Format(time.RFC3339)+`"}`)
		case codexDevTokenPath:
			if !f.approved.Load() {
				w.WriteHeader(403)
				_, _ = io.WriteString(w, `{"error":{"code":"deviceauth_authorization_pending","message":"pending"}}`)
				return
			}
			_, _ = io.WriteString(w, `{"authorization_code":"code_1","code_verifier":"ver_1"}`)
		case codexOAuthToken:
			f.lastForm = string(body)
			idTok := jwt(map[string]any{"email": "dev@example.com", "https://api.openai.com/auth": map[string]any{"chatgpt_account_id": "acct-123", "chatgpt_plan_type": "pro"}})
			access := jwt(map[string]any{"exp": f.exp.Unix()})
			if strings.Contains(string(body), "refresh_token") && strings.Contains(string(body), `"grant_type":"refresh_token"`) {
				f.refresh.Add(1)
				access = jwt(map[string]any{"exp": time.Now().Add(10 * 24 * time.Hour).Unix()})
			}
			_ = json.NewEncoder(w).Encode(map[string]string{"id_token": idTok, "access_token": access, "refresh_token": "rt_" + time.Now().Format("150405.000000")})
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(f.srv.Close)
	return f
}

func (f *fakeOpenAI) client() *CodexClient {
	return &CodexClient{Issuer: f.srv.URL, ClientID: CodexClientID, HTTP: f.srv.Client()}
}

func TestCodexDeviceFlowStoresSealedConnection(t *testing.T) {
	oa := newFakeOpenAI(t)
	store := newMemStore()
	svc := NewService(Options{Store: store, Box: testBox(t), Codex: oa.client()})

	sess, err := svc.StartCodexDevice(context.Background(), "ws1", "u1")
	if err != nil {
		t.Fatal(err)
	}
	if sess.Status != DevicePending || sess.UserCode != "ABCD-EFGH" || sess.VerificationURL != oa.srv.URL+"/codex/device" || sess.Interval != 1 {
		t.Fatalf("session %+v", sess)
	}
	if _, ok := svc.GetCodexDevice(sess.SessionID, "someone-else"); ok {
		t.Fatal("another user can read the session")
	}
	time.Sleep(1200 * time.Millisecond)
	if got, _ := svc.GetCodexDevice(sess.SessionID, "u1"); got.Status != DevicePending {
		t.Fatalf("should still be pending: %+v", got)
	}
	oa.approved.Store(true)
	deadline := time.Now().Add(5 * time.Second)
	var got protocol.CodexDeviceSession
	for time.Now().Before(deadline) {
		got, _ = svc.GetCodexDevice(sess.SessionID, "u1")
		if got.Status != DevicePending {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if got.Status != DeviceConnected || got.Connection == nil || got.Connection.AccountLabel != "dev@example.com" || got.Connection.PlanType != "pro" {
		t.Fatalf("finished session %+v", got)
	}
	if !strings.Contains(oa.lastForm, "code_verifier=ver_1") || !strings.Contains(oa.lastForm, "redirect_uri="+url.QueryEscape(oa.srv.URL+"/deviceauth/callback")) {
		t.Fatalf("token exchange form %s", oa.lastForm)
	}
	rows, _ := store.ListModelConnections(context.Background(), "u1", ProviderCodex)
	if len(rows) != 1 {
		t.Fatalf("rows %d", len(rows))
	}
	if strings.Contains(string(rows[0].SecretEnc), "rt_") || strings.Contains(string(rows[0].SecretEnc), "dev@example.com") {
		t.Fatal("tokens stored in the clear")
	}

	// Credential for a Codex subscription turn: auth.json in chatgpt mode with the tokens.
	cred, err := svc.CredentialFor(context.Background(), "u1", protocol.HarnessCodex, "subscription:codex")
	if err != nil || cred == nil {
		t.Fatalf("credential %v %v", cred, err)
	}
	var auth struct {
		Mode   string      `json:"auth_mode"`
		Tokens CodexTokens `json:"tokens"`
	}
	if json.Unmarshal(cred.CodexAuth, &auth) != nil || auth.Mode != "chatgpt" || auth.Tokens.AccountID != "acct-123" || auth.Tokens.RefreshToken == "" {
		t.Fatalf("auth.json %s", cred.CodexAuth)
	}
	if oa.refresh.Load() != 0 {
		t.Fatal("a fresh token shouldn't be refreshed")
	}
	// Other users, harnesses and routes get nothing.
	for _, tc := range []struct {
		user    string
		harness protocol.HarnessID
		route   string
	}{{"u2", protocol.HarnessCodex, "subscription:codex"}, {"u1", protocol.HarnessClaudeCode, "subscription:codex"}, {"u1", protocol.HarnessCodex, "official"}} {
		if c, _ := svc.CredentialFor(context.Background(), tc.user, tc.harness, tc.route); c != nil {
			t.Fatalf("%+v got a credential", tc)
		}
	}

	// Signing in again to the same ChatGPT account replaces the connection.
	if _, err := svc.saveCodex(context.Background(), "ws1", "u1", auth.Tokens); err != nil {
		t.Fatal(err)
	}
	if rows, _ := store.ListModelConnections(context.Background(), "u1", ProviderCodex); len(rows) != 1 {
		t.Fatalf("re-sign-in duplicated the connection: %d", len(rows))
	}
}

func TestCodexTokensRefreshNearExpiry(t *testing.T) {
	oa := newFakeOpenAI(t)
	oa.exp = time.Now().Add(time.Hour) // inside the refresh window
	store := newMemStore()
	svc := NewService(Options{Store: store, Box: testBox(t), Codex: oa.client()})
	tokens, err := oa.client().exchange(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	conn, err := svc.saveCodex(context.Background(), "ws1", "u1", tokens)
	if err != nil {
		t.Fatal(err)
	}
	cred, err := svc.CredentialFor(context.Background(), "u1", protocol.HarnessCodex, "subscription:codex")
	if err != nil || cred == nil || oa.refresh.Load() != 1 {
		t.Fatalf("refresh count %d cred %v err %v", oa.refresh.Load(), cred, err)
	}
	row, _ := store.GetModelConnection(context.Background(), conn.ID)
	if row.ExpiresAt == nil || time.Until(*row.ExpiresAt) < 24*time.Hour {
		t.Fatalf("refreshed expiry not saved: %v", row.ExpiresAt)
	}
}

func TestClaudeSetupToken(t *testing.T) {
	store := newMemStore()
	svc := NewService(Options{Store: store, Box: testBox(t)})
	if _, err := svc.ConnectClaude(context.Background(), "ws1", "u1", "sk-ant-api03-notasetuptoken", ""); err != ErrInvalidClaudeToken {
		t.Fatalf("API key accepted as a setup token: %v", err)
	}
	tok := "sk-ant-oat01-" + strings.Repeat("A", 40) + "wxyz"
	conn, err := svc.ConnectClaude(context.Background(), "ws1", "u1", "  "+tok+"\n", "")
	if err != nil {
		t.Fatal(err)
	}
	if conn.Provider != ProviderClaude || conn.AccountLabel != "…wxyz" || conn.Status != StatusConnected || conn.ExpiresAt == "" {
		t.Fatalf("connection %+v", conn)
	}
	if b, _ := json.Marshal(conn); strings.Contains(string(b), "oat01") {
		t.Fatal("API view leaks the token")
	}
	cred, err := svc.CredentialFor(context.Background(), "u1", protocol.HarnessClaudeCode, "subscription:claude")
	if err != nil || cred == nil || cred.Env["CLAUDE_CODE_OAUTH_TOKEN"] != tok {
		t.Fatalf("credential %+v %v", cred, err)
	}
	if !svc.HasConnection(context.Background(), "u1", ProviderClaude) || svc.HasConnection(context.Background(), "u1", ProviderCodex) {
		t.Fatal("HasConnection")
	}
	if err := svc.Delete(context.Background(), conn.ID, "u2"); err == nil {
		t.Fatal("another user deleted the connection")
	}
	if err := svc.Delete(context.Background(), conn.ID, "u1"); err != nil {
		t.Fatal(err)
	}
}

func TestUnavailableWithoutSecretKey(t *testing.T) {
	svc := NewService(Options{Store: newMemStore()})
	if _, err := svc.ConnectClaude(context.Background(), "ws", "u", "sk-ant-oat01-"+strings.Repeat("a", 30), ""); err != ErrUnavailable {
		t.Fatalf("err %v", err)
	}
	if c, err := svc.CredentialFor(context.Background(), "u", protocol.HarnessClaudeCode, "subscription:claude"); c != nil || err != nil {
		t.Fatalf("%v %v", c, err)
	}
}

// A placed Codex sign-in is removed when the turn ends, so it doesn't stay readable on a shared
// target.
func TestUnplaceRemovesCodexSignIn(t *testing.T) {
	home := t.TempDir()
	tgt := target.NewLocalTarget(home, home, map[string]string{"HOME": home})
	cred := &Credential{ConnectionID: "conn-1", Provider: ProviderCodex, CodexAuth: []byte(`{"tokens":{}}`)}
	env, err := Materialize(context.Background(), tgt, cred)
	if err != nil {
		t.Fatalf("materialize: %v", err)
	}
	auth := filepath.Join(env["CODEX_HOME"], "auth.json")
	if _, err := os.Stat(auth); err != nil {
		t.Fatalf("auth.json not placed: %v", err)
	}
	if err := Unplace(context.Background(), tgt, cred); err != nil {
		t.Fatalf("unplace: %v", err)
	}
	if _, err := os.Stat(auth); !os.IsNotExist(err) {
		t.Fatalf("auth.json still on disk after the turn: %v", err)
	}
}
