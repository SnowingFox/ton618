package api

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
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

	auth2 "github.com/SnowingFox/ton618/server/internal/auth"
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
	lowerBindVerifyInterval(t)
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

	auth := &fakeLarkUserAuth{}
	srv.larkUserAuth = auth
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
		req = req.WithContext(auth2.WithPrincipal(req.Context(), auth2.Principal{Kind: auth2.PrincipalUser, UserID: u.ID, WorkspaceID: u.WorkspaceID, Role: auth2.RoleMember, Scopes: []auth2.Scope{auth2.ScopeAll}}))
		router.ServeHTTP(rec, req)
		return rec
	}

	// A member sees the link's state, never the held message or the sender (TON-132).
	rec := as(member, http.MethodGet, "/api/connectors/lark/bind/"+token, "")
	var info LarkBindInfo
	_ = json.Unmarshal(rec.Body.Bytes(), &info)
	if rec.Code != http.StatusOK || info.Status != "pending" || !info.Member || info.Cloud != "Feishu" || info.Verify != nil {
		t.Fatalf("bind info: %d %s", rec.Code, rec.Body.String())
	}
	for _, leak := range []string{"deploy status?", "ou_ada", bot.ID, "Bind Bot", "Default"} {
		if strings.Contains(rec.Body.String(), leak) {
			t.Fatalf("pending bind info leaks %q: %s", leak, rec.Body.String())
		}
	}
	if rec := as(member, http.MethodGet, "/api/connectors/lark/bind/nope", ""); rec.Code != http.StatusNotFound {
		t.Fatalf("unknown token: %d", rec.Code)
	}

	rec = as(outsider, http.MethodGet, "/api/connectors/lark/bind/"+token, "")
	if rec.Code != http.StatusOK || strings.TrimSpace(rec.Body.String()) != `{"status":"pending","member":false}` {
		t.Fatalf("outsider bind info: %d %s", rec.Code, rec.Body.String())
	}
	if rec := as(outsider, http.MethodPost, "/api/connectors/lark/bind/"+token+"/verify", ""); rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), "not_a_member") {
		t.Fatalf("outsider verify: %d %s", rec.Code, rec.Body.String())
	}
	// The old one-click confirm links nobody now.
	if rec := as(member, http.MethodPost, "/api/connectors/lark/bind/"+token, ""); rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "lark_check_required") {
		t.Fatalf("legacy confirm: %d %s", rec.Code, rec.Body.String())
	}
	if _, err := store.GetConnectorIdentity(ctx, conn.ID, "ou_ada"); err == nil {
		t.Fatal("legacy confirm linked the sender")
	}

	// Start the Feishu check; a reload resumes the same one.
	rec = as(member, http.MethodPost, "/api/connectors/lark/bind/"+token+"/verify", "")
	var v LarkBindVerifyView
	_ = json.Unmarshal(rec.Body.Bytes(), &v)
	if rec.Code != http.StatusOK || v.Status != "pending" || v.ID == "" || v.VerifyURL == "" || v.UserCode != "ABCD-EFGH" {
		t.Fatalf("start verify: %d %s", rec.Code, rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), "dev_") {
		t.Fatalf("device code reached the browser: %s", rec.Body.String())
	}
	rec = as(member, http.MethodPost, "/api/connectors/lark/bind/"+token+"/verify", "")
	var again LarkBindVerifyView
	_ = json.Unmarshal(rec.Body.Bytes(), &again)
	if again.ID != v.ID || auth.beginCount() != 1 {
		t.Fatalf("verify not resumed: %s (begins %d)", rec.Body.String(), auth.beginCount())
	}
	rec = as(member, http.MethodGet, "/api/connectors/lark/bind/"+token, "")
	_ = json.Unmarshal(rec.Body.Bytes(), &info)
	if info.Verify == nil || info.Verify.ID != v.ID {
		t.Fatalf("bind info without the open check: %s", rec.Body.String())
	}
	// Someone else (even a member) can't poll this member's check.
	other, err := store.CreateUser(ctx, protocol.User{Name: "Bo " + suffix, Email: "bo-" + suffix + "@example.com", Role: "member"})
	if err != nil {
		t.Fatalf("create other: %v", err)
	}
	t.Cleanup(func() { _, _ = store.Pool().Exec(context.Background(), `DELETE FROM users WHERE id = $1`, other.ID) })
	auth.approve("ou_ada", "Ada Lark")
	if rec := as(other, http.MethodPost, "/api/connectors/lark/bind/"+token+"/verify/"+v.ID, ""); !strings.Contains(rec.Body.String(), `"status":"expired"`) {
		t.Fatalf("other member polled the check: %d %s", rec.Code, rec.Body.String())
	}

	// Lark confirms ou_ada; the member confirms once more: linked, the held message reaches
	// the bot as the member.
	rec = as(member, http.MethodPost, "/api/connectors/lark/bind/"+token+"/verify/"+v.ID, "")
	_ = json.Unmarshal(rec.Body.Bytes(), &v)
	if v.Status != "approved" || v.LarkName != "Ada Lark" {
		t.Fatalf("approved: %s", rec.Body.String())
	}
	rec = as(member, http.MethodPost, "/api/connectors/lark/bind/"+token+"/verify/"+v.ID+"/confirm", "")
	_ = json.Unmarshal(rec.Body.Bytes(), &v)
	if rec.Code != http.StatusOK || v.Status != "linked" || !v.Delivered || v.BotID != bot.ID {
		t.Fatalf("poll verify: %d %s", rec.Code, rec.Body.String())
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
	if ci, err := store.GetConnectorIdentity(ctx, conn.ID, "ou_ada"); err != nil || ci.UserID != member.ID || ci.ExternalName != "Ada Lark" {
		t.Fatalf("identity not linked: %+v %v", ci, err)
	}
	// The used link no longer keeps the sender's message.
	if bt, err := store.GetConnectorBindToken(ctx, connectors.HashBindToken(token)); err != nil || string(bt.Pending) != "{}" {
		t.Fatalf("consumed link still holds its message: %s %v", bt.Pending, err)
	}
	rec = as(member, http.MethodGet, "/api/connectors/lark/bind/"+token, "")
	_ = json.Unmarshal(rec.Body.Bytes(), &info)
	if info.Status != "linked" || info.BotID != bot.ID {
		t.Fatalf("status after linking: %s", rec.Body.String())
	}
	// Anyone else sees only "used".
	rec = as(other, http.MethodGet, "/api/connectors/lark/bind/"+token, "")
	if !strings.Contains(rec.Body.String(), `"status":"used"`) || strings.Contains(rec.Body.String(), bot.ID) {
		t.Fatalf("other's view of a used link: %s", rec.Body.String())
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
	auth.reset()
	rec = as(member, http.MethodPost, "/api/connectors/lark/bind/"+paused+"/verify", "")
	_ = json.Unmarshal(rec.Body.Bytes(), &v)
	auth.approve("ou_bob", "")
	_ = as(member, http.MethodPost, "/api/connectors/lark/bind/"+paused+"/verify/"+v.ID, "")
	rec = as(member, http.MethodPost, "/api/connectors/lark/bind/"+paused+"/verify/"+v.ID+"/confirm", "")
	if !strings.Contains(rec.Body.String(), `"status":"linked"`) || strings.Contains(rec.Body.String(), `"delivered":true`) {
		t.Fatalf("paused confirm: %d %s", rec.Code, rec.Body.String())
	}
	pc.Enabled = true
	_, _ = store.UpdateConnector(ctx, pc)
	if ci, err := store.GetConnectorIdentity(ctx, conn.ID, "ou_bob"); err == nil {
		_ = store.UnlinkConnectorIdentity(ctx, conn.ID, ci.ID)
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
	// TON-90: a plain member can't remove someone else's link on a captain they don't own
	// (their own they can, see TestLarkLinkedAccountsSelfService).
	if rec := as(other, http.MethodDelete, "/api/connectors/"+conn.ID+"/identities/"+linked[0].ID, ""); rec.Code != http.StatusForbidden {
		t.Fatalf("member unlinked someone else on a captain they don't own: %d %s", rec.Code, rec.Body.String())
	}
	admin := member
	asAdmin := func(method, path string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(method, path, nil)
		req = req.WithContext(auth2.WithPrincipal(req.Context(), auth2.Principal{Kind: auth2.PrincipalUser, UserID: admin.ID, WorkspaceID: admin.WorkspaceID, Role: auth2.RoleAdmin, Scopes: []auth2.Scope{auth2.ScopeAll}}))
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
		link != "https://ton.example/captains/"+bot.ID+"?issue="+iss.Code {
		t.Fatalf("issue %+v link %q", iss, link)
	}

	// Workstream /issue links point to /workstreams/<id>?issue=<code>.
	wsBot, err := store.CreateThread(ctx, protocol.Thread{
		WorkspaceID: db.DefaultWorkspaceID, TargetID: db.DefaultLocalTargetID, Title: "WS Bot " + suffix,
		Harness: protocol.HarnessClaudeCode, IsCaptain: true, CaptainKind: protocol.CaptainKindWorkstream,
	})
	if err != nil {
		t.Fatalf("create workstream bot: %v", err)
	}
	t.Cleanup(func() { _ = store.DeleteThread(context.Background(), wsBot.ID) })
	wsConn := conn
	wsConn.BotID = wsBot.ID
	wsIss, wsLink, err := creator.CreateIssueFromChat(ctx, wsConn, member.ID, "WS issue "+suffix, "From group")
	if err != nil {
		t.Fatalf("create workstream issue: %v", err)
	}
	t.Cleanup(func() { _, _ = store.Pool().Exec(context.Background(), `DELETE FROM issues WHERE id = $1`, wsIss.ID) })
	if wsLink != "https://ton.example/workstreams/"+wsBot.ID+"?issue="+wsIss.Code {
		t.Fatalf("workstream issue link = %q, want /workstreams/%s?issue=%s", wsLink, wsBot.ID, wsIss.Code)
	}
}

// fakeLarkUserAuth stands in for Feishu's device flow: Begin opens a check, Poll stays pending
// until approve() names the Lark account that approved it.
type fakeLarkUserAuth struct {
	mu       sync.Mutex
	begins   int
	openID   string
	name     string
	denied   bool
	approved bool
}

func (f *fakeLarkUserAuth) Begin(context.Context, protocol.LarkConnectorConfig) (connectors.LarkUserAuthBegin, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.begins++
	return connectors.LarkUserAuthBegin{
		DeviceCode: fmt.Sprintf("dev_%d", f.begins), VerifyURL: "https://accounts.feishu.cn/oauth/v1/device/verify?flow_id=x&user_code=ABCD-EFGH",
		UserCode: "ABCD-EFGH", ExpiresIn: 5 * time.Minute,
	}, nil
}

func (f *fakeLarkUserAuth) Poll(context.Context, protocol.LarkConnectorConfig, string) (connectors.LarkUserAuthPoll, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	switch {
	case f.denied:
		return connectors.LarkUserAuthPoll{Err: &connectors.LarkOAuthError{Code: "access_denied"}}, nil
	case f.approved:
		return connectors.LarkUserAuthPoll{OpenID: f.openID, Name: f.name}, nil
	}
	return connectors.LarkUserAuthPoll{Pending: true}, nil
}

func (f *fakeLarkUserAuth) approve(openID, name string) {
	f.mu.Lock()
	f.openID, f.name, f.approved = openID, name, true
	f.mu.Unlock()
}

func (f *fakeLarkUserAuth) reset() {
	f.mu.Lock()
	f.openID, f.name, f.approved, f.denied = "", "", false, false
	f.mu.Unlock()
}

func (f *fakeLarkUserAuth) beginCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.begins
}

func lowerBindVerifyInterval(t *testing.T) {
	old := larkBindVerifyMinInterval
	larkBindVerifyMinInterval = 0
	t.Cleanup(func() { larkBindVerifyMinInterval = old })
}
