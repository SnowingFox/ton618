package api

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	larkim "github.com/larksuite/oapi-sdk-go/v3/service/im/v1"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/config"
	"github.com/SnowingFox/ton618/server/internal/connectors"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// fakeLarkAccounts answers begin, then pending until approve() is called, then success.
type fakeLarkAccounts struct {
	mu       sync.Mutex
	approved bool
	srv      *httptest.Server
}

func newFakeLarkAccounts(t *testing.T) *fakeLarkAccounts {
	f := &fakeLarkAccounts{}
	f.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		w.Header().Set("Content-Type", "application/json")
		if r.Form.Get("action") == "begin" {
			_ = json.NewEncoder(w).Encode(map[string]any{
				"device_code": "dc_x", "verification_uri_complete": "https://open.feishu.cn/page/launcher?user_code=WXYZ-1234",
				"interval": 1, "expires_in": 3600,
			})
			return
		}
		f.mu.Lock()
		ok := f.approved
		f.mu.Unlock()
		if !ok {
			w.WriteHeader(http.StatusBadRequest)
			_ = json.NewEncoder(w).Encode(map[string]any{"error": "authorization_pending"})
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"client_id": "cli_qr", "client_secret": "qr-secret", "user_info": map[string]any{"open_id": "ou_installer"},
		})
	}))
	t.Cleanup(f.srv.Close)
	return f
}

func (f *fakeLarkAccounts) approve() {
	f.mu.Lock()
	f.approved = true
	f.mu.Unlock()
}

func TestLarkRegistrationEndpointsCreateConnector(t *testing.T) {
	store := openAPITestDB(t)
	ctx := context.Background()
	lark := &apiFakeLark{}
	newAPI := func(protocol.LarkConnectorConfig) connectors.LarkAPI { return lark }
	mgr := connectors.NewManager(connectors.Deps{
		Store:      store,
		Sender:     nopSender{},
		Logger:     log.New(io.Discard, "", 0),
		NewLarkAPI: newAPI,
		NewLarkStream: func(protocol.LarkConnectorConfig, func(context.Context, *larkim.P2MessageReceiveV1) error, connectors.LarkStreamHooks) connectors.LarkStream {
			return blockingStream{}
		},
	})
	t.Cleanup(func() {
		c, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		mgr.Close(c)
	})
	accounts := newFakeLarkAccounts(t)
	srv := NewServer(Dependencies{Config: config.Load(), DB: store, Connectors: mgr})
	srv.larkRegistrar = connectors.NewLarkRegistrar(connectors.LarkRegistrarConfig{
		Client: connectors.NewLarkRegistrationClient(connectors.LarkRegistrationClientConfig{
			FeishuDomain: accounts.srv.URL, LarkDomain: accounts.srv.URL, TimeUnit: 10 * time.Millisecond,
		}),
		NewLarkAPI: newAPI,
		Logger:     log.New(io.Discard, "", 0),
	})
	t.Cleanup(srv.larkRegistrar.Close)
	router := srv.Router()

	do := func(method, path, body string, p *auth.Principal) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		var rdr io.Reader
		if body != "" {
			rdr = bytes.NewBufferString(body)
		}
		req := httptest.NewRequest(method, path, rdr)
		if p != nil {
			req = req.WithContext(auth.WithPrincipal(req.Context(), *p))
		}
		router.ServeHTTP(rec, req)
		return rec
	}

	bot, err := store.CreateThread(ctx, protocol.Thread{
		WorkspaceID: db.DefaultWorkspaceID, TargetID: db.DefaultLocalTargetID, Title: "Atlas",
		Harness: protocol.HarnessClaudeCode, IsCaptain: true, CaptainKind: protocol.CaptainKindConnector,
	})
	if err != nil {
		t.Fatalf("create bot: %v", err)
	}
	t.Cleanup(func() { _ = store.DeleteThread(context.Background(), bot.ID) })

	if rec := do(http.MethodPost, "/api/connectors/lark/register", `{"region":"mars","botId":"`+bot.ID+`"}`, nil); rec.Code != http.StatusBadRequest {
		t.Fatalf("bad region accepted: %d", rec.Code)
	}
	if rec := do(http.MethodPost, "/api/connectors/lark/register", `{"region":"feishu","botId":"nope"}`, nil); rec.Code != http.StatusBadRequest {
		t.Fatalf("unknown bot accepted: %d", rec.Code)
	}

	rec := do(http.MethodPost, "/api/connectors/lark/register", `{"region":"feishu","botId":"`+bot.ID+`"}`, nil)
	if rec.Code != http.StatusCreated {
		t.Fatalf("begin: %d %s", rec.Code, rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), "dc_x") {
		t.Fatalf("begin leaked the device code: %s", rec.Body.String())
	}
	var sess protocol.LarkRegistrationSession
	_ = json.Unmarshal(rec.Body.Bytes(), &sess)
	if sess.SessionID == "" || sess.Status != "pending" || sess.Interval != 1 || sess.Region != "feishu" ||
		!strings.Contains(sess.QRURL, "user_code=WXYZ-1234") || !strings.Contains(sess.QRURL, "name=Atlas") {
		t.Fatalf("begin session %+v", sess)
	}
	if _, err := time.Parse(time.RFC3339, sess.ExpiresAt); err != nil {
		t.Fatalf("expiresAt %q", sess.ExpiresAt)
	}

	// Another workspace member cannot see it.
	other := auth.Principal{Kind: auth.PrincipalUser, WorkspaceID: db.DefaultWorkspaceID, UserID: "someone-else", Role: auth.RoleMember, Scopes: []auth.Scope{auth.ScopeAll}}
	if rec := do(http.MethodGet, "/api/connectors/lark/register/"+sess.SessionID, "", &other); rec.Code != http.StatusNotFound {
		t.Fatalf("other user read the session: %d", rec.Code)
	}
	if rec := do(http.MethodDelete, "/api/connectors/lark/register/"+sess.SessionID, "", &other); rec.Code != http.StatusNotFound {
		t.Fatalf("other user cancelled the session: %d", rec.Code)
	}

	rec = do(http.MethodGet, "/api/connectors/lark/register/"+sess.SessionID, "", nil)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"status":"pending"`) {
		t.Fatalf("poll pending: %d %s", rec.Code, rec.Body.String())
	}

	accounts.approve()
	var done protocol.LarkRegistrationSession
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		rec = do(http.MethodGet, "/api/connectors/lark/register/"+sess.SessionID, "", nil)
		_ = json.Unmarshal(rec.Body.Bytes(), &done)
		if done.Status != "pending" {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if done.Status != "success" || done.Connector == nil || done.AppID != "cli_qr" || done.InstallerOpenID != "ou_installer" ||
		done.ConsoleURL != "https://open.feishu.cn/app/cli_qr" || done.BotName != "Bot" {
		t.Fatalf("finished session %+v (%s)", done, rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), "qr-secret") {
		t.Fatalf("session leaked the app secret: %s", rec.Body.String())
	}
	t.Cleanup(func() { _ = store.DeleteConnector(context.Background(), done.Connector.ID) })

	full, err := store.GetConnector(ctx, done.Connector.ID)
	if err != nil {
		t.Fatalf("get connector: %v", err)
	}
	if full.Kind != protocol.ConnectorKindLark || full.BotID != bot.ID || !full.Enabled || full.Name != "Bot" ||
		full.Lark.AppID != "cli_qr" || full.Lark.AppSecret != "qr-secret" || full.Lark.Domain != "feishu" ||
		len(full.Lark.AllowedUsers) != 0 ||
		full.Lark.InstallerOpenID != "ou_installer" || full.Lark.CreatedVia != "qr" || full.Lark.BotName != "Bot" {
		t.Fatalf("stored connector %+v lark=%+v", full, full.Lark)
	}
	// The person who scanned is linked to the signed-in user instead of an allow-list entry.
	if ci, err := store.GetConnectorIdentity(ctx, full.ID, "ou_installer"); err != nil || ci.UserID != db.DefaultUserID {
		t.Fatalf("installer not linked: %+v %v", ci, err)
	}

	// Scanning again for the same app refreshes the connector instead of adding a second one.
	rec = do(http.MethodPost, "/api/connectors/lark/register", `{"region":"feishu","botId":"`+bot.ID+`"}`, nil)
	if rec.Code != http.StatusCreated {
		t.Fatalf("second begin: %d %s", rec.Code, rec.Body.String())
	}
	var again protocol.LarkRegistrationSession
	_ = json.Unmarshal(rec.Body.Bytes(), &again)
	deadline = time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		rec = do(http.MethodGet, "/api/connectors/lark/register/"+again.SessionID, "", nil)
		_ = json.Unmarshal(rec.Body.Bytes(), &again)
		if again.Status != "pending" {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if again.Status != "success" || again.Connector == nil || again.Connector.ID != done.Connector.ID {
		t.Fatalf("rescan session %+v", again)
	}
	list, _ := store.ListConnectors(ctx, db.DefaultWorkspaceID)
	n := 0
	for _, c := range list {
		if c.Lark != nil && c.Lark.AppID == "cli_qr" {
			n++
		}
	}
	if n != 1 {
		t.Fatalf("%d connectors for one app", n)
	}

	// Test reports the bot name.
	rec = do(http.MethodPost, "/api/connectors/"+done.Connector.ID+"/test", "", nil)
	var tr protocol.ConnectorTestResult
	_ = json.Unmarshal(rec.Body.Bytes(), &tr)
	if rec.Code != http.StatusOK || !tr.OK || tr.BotName != "Bot" {
		t.Fatalf("test: %d %s", rec.Code, rec.Body.String())
	}

	// Cancel a pending session.
	rec = do(http.MethodPost, "/api/connectors/lark/register", `{"region":"lark","botId":"`+bot.ID+`"}`, nil)
	var pendingSess protocol.LarkRegistrationSession
	_ = json.Unmarshal(rec.Body.Bytes(), &pendingSess)
	if rec := do(http.MethodDelete, "/api/connectors/lark/register/"+pendingSess.SessionID, "", nil); rec.Code != http.StatusNoContent {
		t.Fatalf("cancel: %d", rec.Code)
	}
	if rec := do(http.MethodGet, "/api/connectors/lark/register/"+pendingSess.SessionID, "", nil); rec.Code != http.StatusNotFound {
		t.Fatalf("cancelled session still readable: %d", rec.Code)
	}
}
