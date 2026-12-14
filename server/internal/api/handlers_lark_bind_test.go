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

	"github.com/google/uuid"
	larkim "github.com/larksuite/oapi-sdk-go/v3/service/im/v1"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/config"
	"github.com/SnowingFox/ton618/server/internal/connectors"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/turn"
)

type recordingSender struct {
	mu    sync.Mutex
	sends []turn.StartTurnInput
}

func (s *recordingSender) SendOrSteer(_ context.Context, _ string, in turn.StartTurnInput) (turn.SendResult, error) {
	s.mu.Lock()
	s.sends = append(s.sends, in)
	s.mu.Unlock()
	return turn.SendResult{}, nil
}

func (s *recordingSender) count() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.sends)
}

// TestLarkBindLinkFlow walks the account-binding page API: read the link, refuse a non-member,
// confirm as a member (the held message reaches the bot as that user), refuse a reused link, and
// list/unlink linked senders. Also checks /issue from chat files an issue in the bot's project.
func TestLarkBindLinkFlow(t *testing.T) {
	store := openAPITestDB(t)
	ctx := context.Background()
	lark := &apiFakeLark{}
	sender := &recordingSender{}
	mgr := connectors.NewManager(connectors.Deps{
		Store:      store,
		Sender:     sender,
		Logger:     log.New(io.Discard, "", 0),
		Identities: NewLarkIdentityStore(store),
		NewLarkAPI: func(protocol.LarkConnectorConfig) connectors.LarkAPI { return lark },
		NewLarkStream: func(protocol.LarkConnectorConfig, func(context.Context, *larkim.P2MessageReceiveV1) error, connectors.LarkStreamHooks) connectors.LarkStream {
			return blockingStream{}
		},
	})
	t.Cleanup(func() {
		c, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		mgr.Close(c)
	})
	srv := NewServer(Dependencies{Config: config.Load(), DB: store, Connectors: mgr})
	router := srv.Router()

	suffix := uuid.NewString()[:8]
	member, err := store.CreateUser(ctx, protocol.User{Name: "Ada " + suffix, Email: "ada-" + suffix + "@example.com", Role: "member"})
	if err != nil {
		t.Fatalf("create member: %v", err)
	}
	outsiderWS, err := store.CreateWorkspace(ctx, protocol.Workspace{Name: "Elsewhere " + suffix, Slug: "elsewhere-" + suffix})
	if err != nil {
		t.Fatalf("create workspace: %v", err)
	}
	outsider, err := store.CreateUser(ctx, protocol.User{WorkspaceID: outsiderWS.ID, Name: "Eve " + suffix, Email: "eve-" + suffix + "@example.com", Role: "member"})
	if err != nil {
		t.Fatalf("create outsider: %v", err)
	}
	_, _ = store.Pool().Exec(ctx, `DELETE FROM workspace_members WHERE workspace_id = $1 AND user_id = $2`, db.DefaultWorkspaceID, outsider.ID)
	bot, err := store.CreateThread(ctx, protocol.Thread{
		WorkspaceID: db.DefaultWorkspaceID, TargetID: db.DefaultLocalTargetID, Title: "Bind Bot " + suffix,
		Harness: protocol.HarnessClaudeCode, IsCaptain: true,
	})
	if err != nil {
		t.Fatalf("create bot: %v", err)
	}
	conn, err := store.CreateConnector(ctx, protocol.Connector{
		WorkspaceID: db.DefaultWorkspaceID, Kind: protocol.ConnectorKindLark, Name: "Feishu", BotID: bot.ID, Enabled: true,
		Lark: &protocol.LarkConnectorConfig{AppID: "cli_bind", AppSecret: "s", Domain: "feishu"},
	})
	if err != nil {
		t.Fatalf("create connector: %v", err)
	}
	t.Cleanup(func() {
		bg := context.Background()
		_ = store.DeleteConnector(bg, conn.ID)
		_ = store.DeleteThread(bg, bot.ID)
		_, _ = store.Pool().Exec(bg, `DELETE FROM users WHERE id = ANY($1)`, []string{member.ID, outsider.ID})
		_, _ = store.Pool().Exec(bg, `DELETE FROM workspaces WHERE id = $1`, outsiderWS.ID)
	})

	if conn.FirstMessageAt != "" {
		t.Fatalf("new connector should be waiting for its first message")
	}
	if first, _ := store.MarkConnectorFirstMessage(ctx, conn.ID); !first {
		t.Fatal("first mark should report true")
	}
	if first, _ := store.MarkConnectorFirstMessage(ctx, conn.ID); first {
		t.Fatal("second mark should report false")
	}
	if got, _ := store.GetConnector(ctx, conn.ID); got.FirstMessageAt == "" {
		t.Fatal("firstMessageAt not set")
	}

	token := "tok-" + suffix
	pending, _ := json.Marshal(connectors.LarkPending{MessageID: "om_held", ChatID: "oc_dm", ChatType: "p2p", SenderOpen: "ou_ada", Text: "deploy status?"})
	if err := store.CreateConnectorBindToken(ctx, connectors.HashBindToken(token), db.ConnectorBindToken{
		ConnectorID: conn.ID, ExternalID: "ou_ada", Pending: pending, ExpiresAt: time.Now().Add(time.Hour),
	}); err != nil {
		t.Fatalf("create token: %v", err)
	}

	as := func(u protocol.User, method, path, body string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		var rdr io.Reader
		if body != "" {
			rdr = bytes.NewBufferString(body)
		}
		req := httptest.NewRequest(method, path, rdr)
		req = req.WithContext(auth.WithPrincipal(req.Context(), auth.Principal{Kind: auth.PrincipalUser, UserID: u.ID, WorkspaceID: u.WorkspaceID, Role: auth.RoleMember, Scopes: []auth.Scope{auth.ScopeAll}}))
		router.ServeHTTP(rec, req)
		return rec
	}

	rec := as(member, http.MethodGet, "/api/connectors/lark/bind/"+token, "")
	var info LarkBindInfo
	_ = json.Unmarshal(rec.Body.Bytes(), &info)
	if rec.Code != http.StatusOK || info.Status != "pending" || !info.Member || info.Message != "deploy status?" || info.Cloud != "Feishu" || info.BotID != bot.ID || info.SenderID != "ou_ada" || info.SenderWhere != "direct message" {
		t.Fatalf("bind info: %d %s", rec.Code, rec.Body.String())
	}
	if rec := as(member, http.MethodGet, "/api/connectors/lark/bind/nope", ""); rec.Code != http.StatusNotFound {
		t.Fatalf("unknown token: %d", rec.Code)
	}

	rec = as(outsider, http.MethodGet, "/api/connectors/lark/bind/"+token, "")
	_ = json.Unmarshal(rec.Body.Bytes(), &info)
	if info.Member {
		t.Fatalf("outsider reported as member: %s", rec.Body.String())
	}
	if rec := as(outsider, http.MethodPost, "/api/connectors/lark/bind/"+token, ""); rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), "not_a_member") {
		t.Fatalf("outsider confirm: %d %s", rec.Code, rec.Body.String())
	}

	rec = as(member, http.MethodPost, "/api/connectors/lark/bind/"+token, "")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"delivered":true`) {
		t.Fatalf("confirm: %d %s", rec.Code, rec.Body.String())
	}
	deadline := time.Now().Add(5 * time.Second)
	for sender.count() == 0 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if sender.count() != 1 {
		t.Fatalf("held message not delivered")
	}
	sender.mu.Lock()
	got := sender.sends[0]
	sender.mu.Unlock()
	if got.UserID != member.ID || !strings.Contains(got.Message, "deploy status?") || !strings.Contains(got.Message, "message_id=om_held") {
		t.Fatalf("delivered %+v", got)
	}
	if ci, err := store.GetConnectorIdentity(ctx, conn.ID, "ou_ada"); err != nil || ci.UserID != member.ID {
		t.Fatalf("identity not linked: %+v %v", ci, err)
	}

	if rec := as(member, http.MethodPost, "/api/connectors/lark/bind/"+token, ""); rec.Code != http.StatusGone {
		t.Fatalf("reused link: %d %s", rec.Code, rec.Body.String())
	}
	// The used link no longer keeps the sender's message.
	if bt, err := store.GetConnectorBindToken(ctx, connectors.HashBindToken(token)); err != nil || string(bt.Pending) != "{}" {
		t.Fatalf("consumed link still holds its message: %s %v", bt.Pending, err)
	}

	// A paused connector delivers nothing, so the page must not say the bot is on it.
	paused := "tok-paused-" + suffix
	if err := store.CreateConnectorBindToken(ctx, connectors.HashBindToken(paused), db.ConnectorBindToken{
		ConnectorID: conn.ID, ExternalID: "ou_bob", Pending: pending, ExpiresAt: time.Now().Add(time.Hour),
	}); err != nil {
		t.Fatalf("create token: %v", err)
	}
	pc, _ := store.GetConnector(ctx, conn.ID)
	pc.Enabled = false
	if _, err := store.UpdateConnector(ctx, pc); err != nil {
		t.Fatalf("pause: %v", err)
	}
	if rec := as(member, http.MethodPost, "/api/connectors/lark/bind/"+paused, ""); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"delivered":false`) {
		t.Fatalf("paused confirm: %d %s", rec.Code, rec.Body.String())
	}
	pc.Enabled = true
	_, _ = store.UpdateConnector(ctx, pc)
	if ci, err := store.GetConnectorIdentity(ctx, conn.ID, "ou_bob"); err == nil {
		_ = store.UnlinkConnectorIdentity(ctx, conn.ID, ci.ID)
	}
	rec = as(member, http.MethodGet, "/api/connectors/lark/bind/"+token, "")
	_ = json.Unmarshal(rec.Body.Bytes(), &info)
	if info.Status != "linked" {
		t.Fatalf("status after linking = %q", info.Status)
	}

	// Linked senders: listed (member's workspace = default) and unlinkable.
	rec = as(member, http.MethodGet, "/api/connectors/"+conn.ID+"/identities", "")
	var linked []ConnectorIdentityView
	_ = json.Unmarshal(rec.Body.Bytes(), &linked)
	if rec.Code != http.StatusOK || len(linked) != 1 || linked[0].ExternalID != "ou_ada" || linked[0].UserName != member.Name {
		t.Fatalf("identities: %d %s", rec.Code, rec.Body.String())
	}
	if rec := as(outsider, http.MethodGet, "/api/connectors/"+conn.ID+"/identities", ""); rec.Code != http.StatusNotFound {
		t.Fatalf("outsider listed identities: %d", rec.Code)
	}
	// TON-90: a plain member can see links but not remove them on a captain they don't own.
	if rec := as(member, http.MethodDelete, "/api/connectors/"+conn.ID+"/identities/"+linked[0].ID, ""); rec.Code != http.StatusForbidden {
		t.Fatalf("member unlinked on someone else's captain: %d %s", rec.Code, rec.Body.String())
	}
	admin := member
	asAdmin := func(method, path string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(method, path, nil)
		req = req.WithContext(auth.WithPrincipal(req.Context(), auth.Principal{Kind: auth.PrincipalUser, UserID: admin.ID, WorkspaceID: admin.WorkspaceID, Role: auth.RoleAdmin, Scopes: []auth.Scope{auth.ScopeAll}}))
		router.ServeHTTP(rec, req)
		return rec
	}
	if rec := asAdmin(http.MethodDelete, "/api/connectors/"+conn.ID+"/identities/"+linked[0].ID); rec.Code != http.StatusNoContent {
		t.Fatalf("unlink as admin: %d %s", rec.Code, rec.Body.String())
	}
	if _, err := store.GetConnectorIdentity(ctx, conn.ID, "ou_ada"); err == nil {
		t.Fatal("identity still linked")
	}

	// /issue from chat: filed against the bot as captain, attributed to the user.
	creator := NewChatIssueCreator(store, "https://ton.example", nil)
	iss, link, err := creator.CreateIssueFromChat(ctx, conn, member.ID, "Fix login "+suffix, "Safari loops")
	if err != nil {
		t.Fatalf("create issue: %v", err)
	}
	t.Cleanup(func() { _, _ = store.Pool().Exec(context.Background(), `DELETE FROM issues WHERE id = $1`, iss.ID) })
	if iss.CaptainID != bot.ID || iss.Code == "" || !strings.Contains(iss.Description, "Safari loops") ||
		link != "https://ton.example/bots/"+bot.ID+"?issue="+iss.Code {
		t.Fatalf("issue %+v link %q", iss, link)
	}
}
