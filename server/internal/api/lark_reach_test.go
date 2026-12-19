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
	"testing"
	"time"

	"github.com/google/uuid"
	larkim "github.com/larksuite/oapi-sdk-go/v3/service/im/v1"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/config"
	"github.com/SnowingFox/ton618/server/internal/connectors"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// larkReachFixture is a workspace with a captain owner, a plain member, a private captain with
// a Lark connector and one conversation running in its integration thread.
type larkReachFixture struct {
	t        *testing.T
	store    *db.DB
	router   http.Handler
	srv      *Server
	lark     *apiFakeLark
	owner    protocol.User
	member   protocol.User
	captain  protocol.Thread
	intTh    protocol.Thread
	conn     protocol.Connector
	conv     protocol.ExternalConversation
	suffix   string
	cleanups []func()
}

func newLarkReachFixture(t *testing.T, visibility string) *larkReachFixture {
	t.Helper()
	store := openAPITestDB(t)
	ctx := context.Background()
	f := &larkReachFixture{t: t, store: store, lark: &apiFakeLark{}, suffix: uuid.NewString()[:8]}
	mgr := connectors.NewManager(connectors.Deps{
		Store:      store,
		Sender:     nopSender{},
		Logger:     log.New(io.Discard, "", 0),
		NewLarkAPI: func(protocol.LarkConnectorConfig) connectors.LarkAPI { return f.lark },
		NewLarkStream: func(protocol.LarkConnectorConfig, func(context.Context, *larkim.P2MessageReceiveV1) error, connectors.LarkStreamHooks) connectors.LarkStream {
			return blockingStream{}
		},
	})
	t.Cleanup(func() {
		c, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		mgr.Close(c)
	})
	cfg := config.Load()
	f.srv = NewServer(Dependencies{Config: cfg, DB: store, Connectors: mgr})
	f.router = f.srv.Router()

	newUser := func(name string) protocol.User {
		u, err := store.CreateUser(ctx, protocol.User{Name: name + " " + f.suffix, Email: strings.ToLower(name) + "-" + f.suffix + "@example.com", Role: "member"})
		if err != nil {
			t.Fatalf("create %s: %v", name, err)
		}
		return u
	}
	f.owner = newUser("Olive")
	f.member = newUser("Max")
	var err error
	f.captain, err = store.CreateThread(ctx, protocol.Thread{
		WorkspaceID: db.DefaultWorkspaceID, TargetID: db.DefaultLocalTargetID, Title: "Reach Bot " + f.suffix,
		Harness: protocol.HarnessClaudeCode, IsCaptain: true, CreatedByUserID: f.owner.ID, Visibility: visibility,
	})
	if err != nil {
		t.Fatal(err)
	}
	f.conn, err = store.CreateConnector(ctx, protocol.Connector{
		WorkspaceID: db.DefaultWorkspaceID, Kind: protocol.ConnectorKindLark, Name: "Lark " + f.suffix, BotID: f.captain.ID, Enabled: true,
		Lark: &protocol.LarkConnectorConfig{AppID: "cli_reach_" + f.suffix, AppSecret: "s3cret", Domain: "feishu"},
	})
	if err != nil {
		t.Fatal(err)
	}
	f.conv, err = store.UpsertExternalConversation(ctx, protocol.ExternalConversation{
		ConnectorID: f.conn.ID, ExternalKey: "lark:oc_" + f.suffix,
		Meta: protocol.ExternalConversationMeta{ChatID: "oc_" + f.suffix, ChatType: "p2p", ReplyToMessageID: "om_last", SenderOpenID: "ou_bea", LastMessageText: "Q4 plan"},
	})
	if err != nil {
		t.Fatal(err)
	}
	f.intTh, err = store.CreateThread(ctx, connectors.NewIntegrationThread(f.captain, f.conn, f.conv))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.SetConversationThread(ctx, f.conv.ID, f.intTh.ID, ""); err != nil {
		t.Fatal(err)
	}
	f.conv, _ = store.GetExternalConversation(ctx, f.conv.ID)
	_, _ = store.AddConversationMessage(ctx, protocol.ConversationMessage{ConversationID: f.conv.ID, Direction: "in", SenderKind: "external", SenderID: "ou_bea", Text: "Q4 plan", ExternalID: "lark:om_last"})
	t.Cleanup(func() {
		bg := context.Background()
		_, _ = store.Pool().Exec(bg, `DELETE FROM connectors WHERE id = $1`, f.conn.ID)
		_, _ = store.Pool().Exec(bg, `DELETE FROM threads WHERE created_by_user_id = ANY($1)`, []string{f.owner.ID, f.member.ID})
		_, _ = store.Pool().Exec(bg, `DELETE FROM users WHERE id = ANY($1)`, []string{f.owner.ID, f.member.ID})
	})
	return f
}

func (f *larkReachFixture) do(p auth.Principal, method, path, body string) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	var rdr io.Reader
	if body != "" {
		rdr = bytes.NewBufferString(body)
	}
	req := httptest.NewRequest(method, path, rdr)
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	if p.WorkspaceID == "" {
		p.WorkspaceID = db.DefaultWorkspaceID
	}
	req = req.WithContext(auth.WithPrincipal(req.Context(), p))
	if p.Kind == auth.PrincipalTurn {
		if _, ok := f.srv.authorizeAPI(rec, req, p); !ok {
			return rec
		}
	}
	f.router.ServeHTTP(rec, req)
	return rec
}

func userP(u protocol.User) auth.Principal {
	return auth.Principal{Kind: auth.PrincipalUser, UserID: u.ID, Role: auth.RoleMember, Scopes: []auth.Scope{auth.ScopeAll}}
}

func turnP(threadID, userID string) auth.Principal {
	return auth.Principal{Kind: auth.PrincipalTurn, ThreadID: threadID, TurnID: "tu-" + threadID, UserID: userID}
}

func conversationIDs(t *testing.T, rec *httptest.ResponseRecorder) []string {
	t.Helper()
	var list []protocol.ExternalConversation
	if err := json.Unmarshal(rec.Body.Bytes(), &list); err != nil {
		t.Fatalf("decode %d %s: %v", rec.Code, rec.Body.String(), err)
	}
	ids := make([]string, 0, len(list))
	for _, c := range list {
		ids = append(ids, c.ID)
	}
	return ids
}

func containsID(ids []string, id string) bool {
	for _, v := range ids {
		if v == id {
			return true
		}
	}
	return false
}

// TON-133 (L3): a plain member can neither list nor reply into a private captain's Lark
// conversations, and the routes agree with /detail (all 404).
func TestPrivateCaptainConversationsHiddenFromMembers(t *testing.T) {
	f := newLarkReachFixture(t, "private")
	base := "/api/connectors/conversations"
	if rec := f.do(userP(f.member), http.MethodGet, "/api/threads/"+f.captain.ID, ""); rec.Code != http.StatusNotFound {
		t.Fatalf("member GET private captain: %d", rec.Code)
	}
	rec := f.do(userP(f.member), http.MethodGet, base+"?botId="+f.captain.ID, "")
	if rec.Code != http.StatusOK || containsID(conversationIDs(t, rec), f.conv.ID) || strings.Contains(rec.Body.String(), "Q4 plan") {
		t.Fatalf("member listed a private captain's conversation: %d %s", rec.Code, rec.Body.String())
	}
	for _, req := range []struct{ method, path, body string }{
		{http.MethodGet, base + "/" + f.conv.ID + "/detail", ""},
		{http.MethodPost, base + "/" + f.conv.ID + "/reply", `{"text":"hello from a member"}`},
		{http.MethodPatch, base + "/" + f.conv.ID, `{"paused":true}`},
		{http.MethodGet, base + "/" + f.conv.ID + "/files/file_v3_x?messageId=om_last", ""},
	} {
		if rec := f.do(userP(f.member), req.method, req.path, req.body); rec.Code != http.StatusNotFound {
			t.Fatalf("member %s %s: %d %s", req.method, req.path, rec.Code, rec.Body.String())
		}
	}
	f.lark.mu.Lock()
	defer f.lark.mu.Unlock()
	if len(f.lark.replies) != 0 {
		t.Fatalf("Lark received %v", f.lark.replies)
	}
	// The owner still sees it.
	if rec := f.do(userP(f.owner), http.MethodGet, base+"?botId="+f.captain.ID, ""); !containsID(conversationIDs(t, rec), f.conv.ID) {
		t.Fatalf("owner lost the conversation: %s", rec.Body.String())
	}
}

// TON-133 (L3, L7): on a workspace-visible captain a member sees conversations and may mark
// them read, but replying as the bot, muting and pausing need the right to manage its chat
// connections (the captain's owner here).
func TestConversationWritesNeedConnectorManager(t *testing.T) {
	f := newLarkReachFixture(t, "workspace")
	base := "/api/connectors/conversations/" + f.conv.ID
	if rec := f.do(userP(f.member), http.MethodGet, "/api/connectors/conversations?botId="+f.captain.ID, ""); !containsID(conversationIDs(t, rec), f.conv.ID) {
		t.Fatalf("member should see a workspace captain's conversation: %s", rec.Body.String())
	}
	if rec := f.do(userP(f.member), http.MethodPatch, base, `{"read":true}`); rec.Code != http.StatusOK {
		t.Fatalf("member mark read: %d %s", rec.Code, rec.Body.String())
	}
	for _, body := range []string{`{"paused":true}`, `{"muted":true}`} {
		if rec := f.do(userP(f.member), http.MethodPatch, base, body); rec.Code != http.StatusForbidden {
			t.Fatalf("member PATCH %s: %d %s", body, rec.Code, rec.Body.String())
		}
	}
	if rec := f.do(userP(f.member), http.MethodPost, base+"/reply", `{"text":"hi"}`); rec.Code != http.StatusForbidden {
		t.Fatalf("member reply: %d %s", rec.Code, rec.Body.String())
	}
	if c, _ := f.store.GetExternalConversation(context.Background(), f.conv.ID); c.Paused || c.Muted {
		t.Fatal("member changed the conversation's flags")
	}
	if rec := f.do(userP(f.owner), http.MethodPatch, base, `{"paused":true}`); rec.Code != http.StatusOK {
		t.Fatalf("owner pause: %d %s", rec.Code, rec.Body.String())
	}
	// The Integrations view tells the UI who may mute and pause.
	for _, tc := range []struct {
		u    protocol.User
		want bool
	}{{f.owner, true}, {f.member, false}} {
		rec := f.do(userP(tc.u), http.MethodGet, "/api/bots/"+f.captain.ID+"/integrations", "")
		var out protocol.BotIntegrations
		_ = json.Unmarshal(rec.Body.Bytes(), &out)
		if rec.Code != http.StatusOK || out.CanManage != tc.want {
			t.Fatalf("%s: integrations %d canManage=%v", tc.u.Name, rec.Code, out.CanManage)
		}
	}
}

// TON-133: a turn token only lists and replies into conversations of its own thread (or, for
// the captain's main thread, its own captain). Another thread's token in the same workspace,
// one prompt injection away, can't speak as the bot.
func TestTurnTokensSpeakOnlyInTheirOwnConversation(t *testing.T) {
	f := newLarkReachFixture(t, "workspace")
	ctx := context.Background()
	other, err := f.store.CreateThread(ctx, protocol.Thread{WorkspaceID: db.DefaultWorkspaceID, TargetID: db.DefaultLocalTargetID,
		Title: "Unrelated " + f.suffix, Harness: protocol.HarnessClaudeCode, CreatedByUserID: f.member.ID})
	if err != nil {
		t.Fatal(err)
	}
	reply := "/api/connectors/conversations/" + f.conv.ID + "/reply"

	// Unrelated thread: hidden from the list, 404 on reply, nothing reaches Lark.
	if rec := f.do(turnP(other.ID, f.member.ID), http.MethodGet, "/api/connectors/conversations", ""); containsID(conversationIDs(t, rec), f.conv.ID) {
		t.Fatalf("unrelated turn listed the conversation: %s", rec.Body.String())
	}
	if rec := f.do(turnP(other.ID, f.member.ID), http.MethodPost, reply, `{"text":"impersonating"}`); rec.Code != http.StatusNotFound {
		t.Fatalf("unrelated turn reply: %d %s", rec.Code, rec.Body.String())
	}
	f.lark.mu.Lock()
	n := len(f.lark.replies)
	f.lark.mu.Unlock()
	if n != 0 {
		t.Fatal("an unrelated turn's reply reached Lark")
	}

	// The conversation's own integration thread, acting for a member who can't manage the
	// captain: lists it, replies, and reads its files.
	if rec := f.do(turnP(f.intTh.ID, f.member.ID), http.MethodGet, "/api/connectors/conversations", ""); !containsID(conversationIDs(t, rec), f.conv.ID) {
		t.Fatalf("integration turn should list its conversation: %s", rec.Body.String())
	}
	if rec := f.do(turnP(f.intTh.ID, f.member.ID), http.MethodPost, reply, `{"text":"on it"}`); rec.Code != http.StatusOK {
		t.Fatalf("integration turn reply: %d %s", rec.Code, rec.Body.String())
	}
	if rec := f.do(turnP(f.intTh.ID, f.member.ID), http.MethodGet, "/api/connectors/conversations/"+f.conv.ID+"/files/file_v3_x?messageId=om_last", ""); rec.Code != http.StatusOK {
		t.Fatalf("integration turn file: %d %s", rec.Code, rec.Body.String())
	}
	// The captain's main thread may reply in its own captain's conversations.
	if rec := f.do(turnP(f.captain.ID, f.owner.ID), http.MethodPost, reply, `{"text":"from main"}`); rec.Code != http.StatusOK {
		t.Fatalf("captain turn reply: %d %s", rec.Code, rec.Body.String())
	}
	if !TurnTokenMayCall(http.MethodGet, "/api/connectors/conversations/"+f.conv.ID+"/files/file_v3_x", TurnScope{ThreadID: f.intTh.ID}) {
		t.Fatal("turn allowlist should admit `galaxia connectors file`")
	}
}

// TON-133 (L8): a file download names a message logged for that conversation; a file key plus
// another chat's message id does not download through it.
func TestConversationFileNeedsAMessageOfThatConversation(t *testing.T) {
	f := newLarkReachFixture(t, "workspace")
	files := "/api/connectors/conversations/" + f.conv.ID + "/files/file_v3_x"
	if rec := f.do(userP(f.owner), http.MethodGet, files+"?messageId=om_other_chat", ""); rec.Code != http.StatusNotFound {
		t.Fatalf("foreign message id: %d %s", rec.Code, rec.Body.String())
	}
	if rec := f.do(userP(f.owner), http.MethodGet, files+"?messageId=om_last", ""); rec.Code != http.StatusOK || rec.Body.String() != "hello" {
		t.Fatalf("own message id: %d %s", rec.Code, rec.Body.String())
	}
	// No messageId: the conversation's latest message, which is logged.
	if rec := f.do(userP(f.owner), http.MethodGet, files, ""); rec.Code != http.StatusOK {
		t.Fatalf("default message: %d %s", rec.Code, rec.Body.String())
	}
}

// TON-134: a Lark-started turn acting for a member reads only what that member may read. The
// captain owner's private thread is 404 to it, and so is the owner's private thread in the
// fleet snapshot built for the member (the snapshot never lists anyone's private threads
// without a viewer).
func TestLarkTurnReachIsTheSenders(t *testing.T) {
	f := newLarkReachFixture(t, "workspace")
	ctx := context.Background()
	secret, err := f.store.CreateThread(ctx, protocol.Thread{WorkspaceID: db.DefaultWorkspaceID, TargetID: db.DefaultLocalTargetID,
		Title: "Owner secret " + f.suffix, Harness: protocol.HarnessClaudeCode, CreatedByUserID: f.owner.ID, Visibility: "private"})
	if err != nil {
		t.Fatal(err)
	}
	asMember := turnP(f.intTh.ID, f.member.ID)
	if rec := f.do(asMember, http.MethodGet, "/api/threads/"+secret.ID, ""); rec.Code != http.StatusNotFound {
		t.Fatalf("member's Lark turn read the owner's private thread: %d", rec.Code)
	}
	if rec := f.do(asMember, http.MethodGet, "/api/threads/"+f.intTh.ID, ""); rec.Code != http.StatusOK {
		t.Fatalf("a turn reads its own thread: %d %s", rec.Code, rec.Body.String())
	}
	if rec := f.do(asMember, http.MethodGet, "/api/threads?limit=500", ""); strings.Contains(rec.Body.String(), secret.ID) {
		t.Fatal("thread list for the member's Lark turn includes the owner's private thread")
	}
	// The owner's own turn still reads it.
	if rec := f.do(turnP(f.intTh.ID, f.owner.ID), http.MethodGet, "/api/threads/"+secret.ID, ""); rec.Code != http.StatusOK {
		t.Fatalf("owner's turn: %d", rec.Code)
	}

	inSnapshot := func(viewer string) bool {
		snap, err := f.srv.BuildFleetSummary(ctx, db.DefaultWorkspaceID, viewer)
		if err != nil {
			t.Fatal(err)
		}
		for _, th := range snap.Threads {
			if th.ThreadID == secret.ID {
				return true
			}
		}
		return false
	}
	if inSnapshot(f.member.ID) {
		t.Fatal("fleet snapshot for the member lists the owner's private thread")
	}
	if inSnapshot("") {
		t.Fatal("fleet snapshot without a viewer lists private threads")
	}
	if !inSnapshot(f.owner.ID) {
		t.Fatal("fleet snapshot for the owner should list their own private thread")
	}
	list, err := f.store.ListThreads(ctx, db.ThreadFilter{WorkspaceID: db.DefaultWorkspaceID, Limit: 500})
	if err != nil {
		t.Fatal(err)
	}
	for _, th := range list {
		if th.ID == secret.ID {
			t.Fatal("ListThreads without a viewer returned a private thread")
		}
	}
}
