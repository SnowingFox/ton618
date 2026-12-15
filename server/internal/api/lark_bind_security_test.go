package api

import (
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

	auth2 "github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/config"
	"github.com/SnowingFox/ton618/server/internal/connectors"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/realtime"
)

// bindFixture is a Lark connector on a captain in the default workspace, two members, a member
// of another workspace, and the real router with a fake Feishu check.
type bindFixture struct {
	t       *testing.T
	store   *db.DB
	srv     *Server
	router  http.Handler
	auth    *fakeLarkUserAuth
	sender  *recordingSender
	lark    *apiFakeLark
	conn    protocol.Connector
	bot     protocol.Thread
	victim  protocol.User // a member who opens a link that isn't theirs
	owner   protocol.User // a member who already owns a link
	outside protocol.User // a member of another workspace only
	outWS   protocol.Workspace
	suffix  string
}

func newBindFixture(t *testing.T) *bindFixture {
	t.Helper()
	lowerBindVerifyInterval(t)
	store := openAPITestDB(t)
	ctx := context.Background()
	f := &bindFixture{t: t, store: store, auth: &fakeLarkUserAuth{}, sender: &recordingSender{}, lark: &apiFakeLark{}, suffix: uuid.NewString()[:8]}
	mgr := connectors.NewManager(connectors.Deps{
		Store: store, Sender: f.sender, Logger: log.New(io.Discard, "", 0),
		Identities: NewLarkIdentityStore(store),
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
	f.srv = NewServer(Dependencies{Config: config.Load(), DB: store, Connectors: mgr, RealtimeHub: realtime.NewHub(store)})
	f.srv.larkUserAuth = f.auth
	f.router = f.srv.Router()

	mk := func(name, ws string) protocol.User {
		u, err := store.CreateUser(ctx, protocol.User{WorkspaceID: ws, Name: name + " " + f.suffix, Email: strings.ToLower(name) + "-" + f.suffix + "@example.com", Role: "member"})
		if err != nil {
			t.Fatalf("create %s: %v", name, err)
		}
		return u
	}
	f.victim, f.owner = mk("Vic", ""), mk("Olga", "")
	var err error
	f.outWS, err = store.CreateWorkspace(ctx, protocol.Workspace{Name: "Elsewhere " + f.suffix, Slug: "elsewhere-" + f.suffix})
	if err != nil {
		t.Fatalf("create workspace: %v", err)
	}
	f.outside = mk("Eve", f.outWS.ID)
	_, _ = store.Pool().Exec(ctx, `DELETE FROM workspace_members WHERE workspace_id = $1 AND user_id = $2`, db.DefaultWorkspaceID, f.outside.ID)
	f.bot, err = store.CreateThread(ctx, protocol.Thread{
		WorkspaceID: db.DefaultWorkspaceID, TargetID: db.DefaultLocalTargetID, Title: "Secret Bot " + f.suffix,
		Harness: protocol.HarnessClaudeCode, IsCaptain: true,
	})
	if err != nil {
		t.Fatalf("create bot: %v", err)
	}
	f.conn, err = store.CreateConnector(ctx, protocol.Connector{
		WorkspaceID: db.DefaultWorkspaceID, Kind: protocol.ConnectorKindLark, Name: "Feishu", BotID: f.bot.ID, Enabled: true,
		Lark: &protocol.LarkConnectorConfig{AppID: "cli_bind_" + f.suffix, AppSecret: "s", Domain: "feishu"},
	})
	if err != nil {
		t.Fatalf("create connector: %v", err)
	}
	t.Cleanup(func() {
		bg := context.Background()
		_ = store.DeleteConnector(bg, f.conn.ID)
		_ = store.DeleteThread(bg, f.bot.ID)
		_, _ = store.Pool().Exec(bg, `DELETE FROM users WHERE id = ANY($1)`, []string{f.victim.ID, f.owner.ID, f.outside.ID})
		_, _ = store.Pool().Exec(bg, `DELETE FROM workspaces WHERE id = $1`, f.outWS.ID)
	})
	return f
}

func (f *bindFixture) link(sender, text string, ttl time.Duration) string {
	f.t.Helper()
	token := "tok-" + uuid.NewString()
	pending, _ := json.Marshal(connectors.LarkPending{MessageID: "om_" + sender, ChatID: "oc_" + sender, ChatType: "group", SenderOpen: sender, Text: text})
	if err := f.store.ReplaceConnectorBindToken(context.Background(), connectors.HashBindToken(token), db.ConnectorBindToken{
		ConnectorID: f.conn.ID, ExternalID: sender, Pending: pending, ExpiresAt: time.Now().Add(ttl),
	}); err != nil {
		f.t.Fatalf("create token: %v", err)
	}
	return token
}

func (f *bindFixture) do(u protocol.User, method, path string) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(method, path, nil)
	req = req.WithContext(auth2.WithPrincipal(req.Context(), auth2.Principal{Kind: auth2.PrincipalUser, UserID: u.ID, WorkspaceID: u.WorkspaceID, Role: auth2.RoleMember, Scopes: []auth2.Scope{auth2.ScopeAll}}))
	f.router.ServeHTTP(rec, req)
	return rec
}

// verifyAs runs the whole Feishu check for token as u, with Lark naming larkOpenID.
func (f *bindFixture) verifyAs(u protocol.User, token, larkOpenID string) LarkBindVerifyView {
	f.t.Helper()
	f.auth.reset()
	rec := f.do(u, http.MethodPost, "/api/connectors/lark/bind/"+token+"/verify")
	var v LarkBindVerifyView
	if err := json.Unmarshal(rec.Body.Bytes(), &v); err != nil || rec.Code != http.StatusOK {
		f.t.Fatalf("start verify: %d %s", rec.Code, rec.Body.String())
	}
	if v.Status != "pending" {
		return v
	}
	f.auth.approve(larkOpenID, "")
	rec = f.do(u, http.MethodPost, "/api/connectors/lark/bind/"+token+"/verify/"+v.ID)
	_ = json.Unmarshal(rec.Body.Bytes(), &v)
	if v.Status != "approved" {
		return v
	}
	rec = f.do(u, http.MethodPost, "/api/connectors/lark/bind/"+token+"/verify/"+v.ID+"/confirm")
	_ = json.Unmarshal(rec.Body.Bytes(), &v)
	return v
}

func (f *bindFixture) linkedTo(sender string) string {
	ci, err := f.store.GetConnectorIdentity(context.Background(), f.conn.ID, sender)
	if err != nil {
		return ""
	}
	return ci.UserID
}

// TON-131 L1(a): a stranger in Lark forwards their link to a member. The member signs in to
// Feishu as themselves; Lark names the member, not the stranger, so nothing is linked and the
// stranger's message never reaches the bot.
func TestLarkBindForwardedLinkIsRefused(t *testing.T) {
	f := newBindFixture(t)
	token := f.link("ou_attacker", "drive the captain for me", 15*time.Minute)

	v := f.verifyAs(f.victim, token, "ou_victim")
	if v.Status != "mismatch" {
		t.Fatalf("forwarded link: %+v", v)
	}
	if got := f.linkedTo("ou_attacker"); got != "" {
		t.Fatalf("ou_attacker linked to %s", got)
	}
	time.Sleep(50 * time.Millisecond)
	if f.sender.count() != 0 {
		t.Fatal("the stranger's message reached the bot")
	}
	// The link stays open for its real owner.
	if bt, err := f.store.GetConnectorBindToken(context.Background(), connectors.HashBindToken(token)); err != nil || bt.ConsumedAt != nil {
		t.Fatalf("mismatch consumed the link: %+v %v", bt, err)
	}
}

// TON-131 L1(c): an older open link never moves an existing binding to whoever confirms it.
// Before the fix the second confirm re-pointed ou_sam from Olga to Vic (ON CONFLICT DO UPDATE).
func TestLarkBindNeverRePointsAnExistingLink(t *testing.T) {
	f := newBindFixture(t)
	ctx := context.Background()
	older := "tok-old-" + uuid.NewString()
	if err := f.store.CreateConnectorBindToken(ctx, connectors.HashBindToken(older), db.ConnectorBindToken{
		ConnectorID: f.conn.ID, ExternalID: "ou_sam", Pending: json.RawMessage(`{}`), ExpiresAt: time.Now().Add(15 * time.Minute),
	}); err != nil {
		t.Fatal(err)
	}
	if err := f.store.LinkConnectorIdentity(ctx, f.conn.ID, "ou_sam", "", f.owner.ID); err != nil {
		t.Fatal(err)
	}
	// Even if Lark were to confirm ou_sam for Vic (say Sam signs in on Vic's laptop), the link
	// stays with Olga until it is removed.
	if v := f.verifyAs(f.victim, older, "ou_sam"); v.Status != "linked_elsewhere" {
		t.Fatalf("re-point: %+v", v)
	}
	if got := f.linkedTo("ou_sam"); got != f.owner.ID {
		t.Fatalf("ou_sam moved to %s", got)
	}
	// The repo refuses as well.
	if err := f.store.LinkConnectorIdentity(ctx, f.conn.ID, "ou_sam", "", f.victim.ID); err != db.ErrIdentityLinkedElsewhere {
		t.Fatalf("LinkConnectorIdentity re-pointed: %v", err)
	}
	if err := f.store.LinkConnectorIdentity(ctx, f.conn.ID, "ou_sam", "Sam", f.owner.ID); err != nil {
		t.Fatalf("relinking the same user: %v", err)
	}
}

// TON-131 L11: a new link revokes the sender's older open links, and links last 15 minutes.
func TestLarkBindNewLinkRevokesOlderOnes(t *testing.T) {
	f := newBindFixture(t)
	first := f.link("ou_kim", "one", 15*time.Minute)
	second := f.link("ou_kim", "two", 15*time.Minute)

	rec := f.do(f.victim, http.MethodGet, "/api/connectors/lark/bind/"+first)
	if !strings.Contains(rec.Body.String(), `"status":"expired"`) {
		t.Fatalf("older link still open: %s", rec.Body.String())
	}
	if bt, _ := f.store.GetConnectorBindToken(context.Background(), connectors.HashBindToken(first)); string(bt.Pending) != "{}" {
		t.Fatalf("revoked link still holds its message: %s", bt.Pending)
	}
	if v := f.verifyAs(f.victim, first, "ou_kim"); v.Status != "expired" {
		t.Fatalf("verify on a revoked link: %+v", v)
	}
	if v := f.verifyAs(f.victim, second, "ou_kim"); v.Status != "linked" {
		t.Fatalf("newest link: %+v", v)
	}
	// Using a link also ends any other open one of that sender (here one issued without the
	// revoke, as a link from before this change would be).
	used := f.link("ou_lee", "x", 15*time.Minute)
	other := "tok-other-" + uuid.NewString()
	_ = f.store.CreateConnectorBindToken(context.Background(), connectors.HashBindToken(other), db.ConnectorBindToken{
		ConnectorID: f.conn.ID, ExternalID: "ou_lee", Pending: json.RawMessage(`{"text":"y"}`), ExpiresAt: time.Now().Add(time.Hour)})
	if v := f.verifyAs(f.owner, used, "ou_lee"); v.Status != "linked" {
		t.Fatalf("used: %+v", v)
	}
	if bt, _ := f.store.GetConnectorBindToken(context.Background(), connectors.HashBindToken(other)); !bt.Expired || string(bt.Pending) != "{}" {
		t.Fatalf("other open link survived a consume: %+v", bt)
	}
}

// TON-132: a signed-in user of another workspace learns nothing from a link; a member learns
// the state but never the held message or sender, before or after linking.
func TestLarkBindInfoLeaksNothing(t *testing.T) {
	f := newBindFixture(t)
	token := f.link("ou_ceo", "Q4 layoffs list: draft the memo", 15*time.Minute)

	rec := f.do(f.outside, http.MethodGet, "/api/connectors/lark/bind/"+token)
	if rec.Code != http.StatusOK || strings.TrimSpace(rec.Body.String()) != `{"status":"pending","member":false}` {
		t.Fatalf("other tenant: %d %s", rec.Code, rec.Body.String())
	}
	secrets := []string{"Q4 layoffs", "ou_ceo", "Secret Bot", f.bot.ID, "group chat", "Default"}
	for _, u := range []protocol.User{f.outside, f.victim} {
		body := f.do(u, http.MethodGet, "/api/connectors/lark/bind/"+token).Body.String()
		for _, s := range secrets {
			if strings.Contains(body, s) {
				t.Fatalf("%s sees %q: %s", u.Name, s, body)
			}
		}
	}
	// Starting a check is members only; its answer carries nothing about the sender either.
	if rec := f.do(f.outside, http.MethodPost, "/api/connectors/lark/bind/"+token+"/verify"); rec.Code != http.StatusForbidden {
		t.Fatalf("other tenant started a check: %d", rec.Code)
	}
	f.auth.reset()
	body := f.do(f.victim, http.MethodPost, "/api/connectors/lark/bind/"+token+"/verify").Body.String()
	for _, s := range secrets {
		if strings.Contains(body, s) {
			t.Fatalf("verify answer has %q: %s", s, body)
		}
	}
	// After a mismatch the member still sees nothing more.
	if v := f.verifyAs(f.victim, token, "ou_victim"); v.Status != "mismatch" || v.BotID != "" || v.WorkspaceName != "" {
		t.Fatalf("mismatch view: %+v", v)
	}
}

// TON-131: the member sees their links and removes them; others can't remove theirs; the
// sender can /unlink from chat; and the member is told on link and unlink.
func TestLarkLinkedAccountsSelfService(t *testing.T) {
	f := newBindFixture(t)
	ctx := context.Background()
	if v := f.verifyAs(f.victim, f.link("ou_vic", "hi", 15*time.Minute), "ou_vic"); v.Status != "linked" {
		t.Fatalf("link: %+v", v)
	}
	rec := f.do(f.victim, http.MethodGet, "/api/connectors/lark/linked-accounts")
	var mine []protocol.ConnectorLinkedAccount
	_ = json.Unmarshal(rec.Body.Bytes(), &mine)
	if rec.Code != http.StatusOK || len(mine) != 1 || mine[0].ConnectorID != f.conn.ID || mine[0].Cloud != "Feishu" || mine[0].BotName != f.bot.Title {
		t.Fatalf("linked accounts: %d %s", rec.Code, rec.Body.String())
	}
	if rec := f.do(f.owner, http.MethodGet, "/api/connectors/lark/linked-accounts"); strings.TrimSpace(rec.Body.String()) != "[]" {
		t.Fatalf("someone else's links listed: %s", rec.Body.String())
	}
	if rec := f.do(f.owner, http.MethodDelete, "/api/connectors/lark/linked-accounts/"+mine[0].ID); rec.Code != http.StatusNotFound {
		t.Fatalf("removed someone else's link: %d", rec.Code)
	}
	if rec := f.do(f.owner, http.MethodDelete, "/api/connectors/"+f.conn.ID+"/identities/"+mine[0].ID); rec.Code != http.StatusForbidden {
		t.Fatalf("plain member removed someone else's link: %d", rec.Code)
	}
	// Their own, through the connector route too (the captain pane's Unlink).
	if rec := f.do(f.victim, http.MethodDelete, "/api/connectors/lark/linked-accounts/"+mine[0].ID); rec.Code != http.StatusNoContent {
		t.Fatalf("unlink own: %d %s", rec.Code, rec.Body.String())
	}
	if f.linkedTo("ou_vic") != "" {
		t.Fatal("still linked")
	}
	if err := f.store.LinkConnectorIdentity(ctx, f.conn.ID, "ou_vic", "", f.victim.ID); err != nil {
		t.Fatal(err)
	}
	ci, _ := f.store.GetConnectorIdentity(ctx, f.conn.ID, "ou_vic")
	if rec := f.do(f.victim, http.MethodDelete, "/api/connectors/"+f.conn.ID+"/identities/"+ci.ID); rec.Code != http.StatusNoContent {
		t.Fatalf("unlink own via connector route: %d %s", rec.Code, rec.Body.String())
	}
	// /unlink from chat: the identity store removes it and names the user.
	if err := f.store.LinkConnectorIdentity(ctx, f.conn.ID, "ou_vic", "", f.victim.ID); err != nil {
		t.Fatal(err)
	}
	ids := NewLarkIdentityStore(f.store).(connectors.LarkSenderUnlinker)
	if uid, err := ids.UnlinkSender(ctx, f.conn.ID, "ou_vic"); err != nil || uid != f.victim.ID {
		t.Fatalf("UnlinkSender: %q %v", uid, err)
	}
	if uid, err := ids.UnlinkSender(ctx, f.conn.ID, "ou_vic"); err != nil || uid != "" {
		t.Fatalf("UnlinkSender twice: %q %v", uid, err)
	}
}

// TON-131 L12: pruning clears the held message of expired links at once and drops old rows.
func TestLarkBindPruneClearsExpiredMessages(t *testing.T) {
	f := newBindFixture(t)
	ctx := context.Background()
	expired := f.link("ou_old", "secret plan", -time.Minute)
	fresh := f.link("ou_new", "keep me", 15*time.Minute)
	if err := f.store.PruneConnectorBindTokens(ctx, 24*time.Hour); err != nil {
		t.Fatal(err)
	}
	if bt, err := f.store.GetConnectorBindToken(ctx, connectors.HashBindToken(expired)); err != nil || string(bt.Pending) != "{}" {
		t.Fatalf("expired link still holds its message: %s %v", bt.Pending, err)
	}
	if bt, _ := f.store.GetConnectorBindToken(ctx, connectors.HashBindToken(fresh)); !strings.Contains(string(bt.Pending), "keep me") {
		t.Fatalf("open link lost its message: %s", bt.Pending)
	}
	_, _ = f.store.Pool().Exec(ctx, `UPDATE connector_bind_tokens SET expires_at = NOW() - INTERVAL '2 days' WHERE token_hash = $1`, connectors.HashBindToken(expired))
	if err := f.store.PruneConnectorBindTokens(ctx, 24*time.Hour); err != nil {
		t.Fatal(err)
	}
	if _, err := f.store.GetConnectorBindToken(ctx, connectors.HashBindToken(expired)); err == nil {
		t.Fatal("old expired link not dropped")
	}
}

// Review finding: a sender talks a member into opening the sender's own link and passing back
// the Feishu code, then approves as themselves. Lark names the sender, so the check turns
// "approved", but nothing is linked until the member, shown that Lark name next to their own
// account, confirms. Polling again never links; only the member's confirm does.
func TestLarkBindApprovalNeedsTheMembersConfirm(t *testing.T) {
	f := newBindFixture(t)
	token := f.link("ou_x", "run as me", 15*time.Minute)
	f.auth.reset()
	rec := f.do(f.victim, http.MethodPost, "/api/connectors/lark/bind/"+token+"/verify")
	var v LarkBindVerifyView
	_ = json.Unmarshal(rec.Body.Bytes(), &v)
	f.auth.approve("ou_x", "Xavier")
	for i := 0; i < 3; i++ {
		rec = f.do(f.victim, http.MethodPost, "/api/connectors/lark/bind/"+token+"/verify/"+v.ID)
	}
	var got LarkBindVerifyView
	_ = json.Unmarshal(rec.Body.Bytes(), &got)
	if got.Status != "approved" || got.LarkName != "Xavier" || got.Account != f.victim.Email || got.VerifyURL != "" || got.UserCode != "" {
		t.Fatalf("approved view: %s", rec.Body.String())
	}
	if f.linkedTo("ou_x") != "" {
		t.Fatal("linked before the member confirmed")
	}
	time.Sleep(30 * time.Millisecond)
	if f.sender.count() != 0 {
		t.Fatal("held message delivered before the member confirmed")
	}
	// The reload shows the same confirm step.
	info := f.do(f.victim, http.MethodGet, "/api/connectors/lark/bind/"+token).Body.String()
	if !strings.Contains(info, `"status":"approved"`) || !strings.Contains(info, "Xavier") {
		t.Fatalf("reload: %s", info)
	}
	// Another member can't confirm it.
	if rec := f.do(f.owner, http.MethodPost, "/api/connectors/lark/bind/"+token+"/verify/"+v.ID+"/confirm"); !strings.Contains(rec.Body.String(), `"status":"expired"`) {
		t.Fatalf("other member confirmed: %s", rec.Body.String())
	}
	if f.linkedTo("ou_x") != "" {
		t.Fatal("linked by another member")
	}
	// Confirm before approval is refused.
	other := f.link("ou_y", "", 15*time.Minute)
	f.auth.reset()
	rec = f.do(f.victim, http.MethodPost, "/api/connectors/lark/bind/"+other+"/verify")
	var pv LarkBindVerifyView
	_ = json.Unmarshal(rec.Body.Bytes(), &pv)
	if rec := f.do(f.victim, http.MethodPost, "/api/connectors/lark/bind/"+other+"/verify/"+pv.ID+"/confirm"); rec.Code != http.StatusConflict {
		t.Fatalf("confirm before approval: %d %s", rec.Code, rec.Body.String())
	}
}

// Review finding: a plain member's DELETE on a connector route only removes their own link on
// that connector.
func TestLarkUnlinkOwnIsScopedToTheConnector(t *testing.T) {
	f := newBindFixture(t)
	ctx := context.Background()
	other, err := f.store.CreateConnector(ctx, protocol.Connector{
		WorkspaceID: db.DefaultWorkspaceID, Kind: protocol.ConnectorKindLark, Name: "Other", BotID: f.bot.ID, Enabled: true,
		Lark: &protocol.LarkConnectorConfig{AppID: "cli_other_" + f.suffix, AppSecret: "s", Domain: "feishu"},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = f.store.DeleteConnector(context.Background(), other.ID) })
	if err := f.store.LinkConnectorIdentity(ctx, other.ID, "ou_vic_other", "", f.victim.ID); err != nil {
		t.Fatal(err)
	}
	ci, _ := f.store.GetConnectorIdentity(ctx, other.ID, "ou_vic_other")
	if rec := f.do(f.victim, http.MethodDelete, "/api/connectors/"+f.conn.ID+"/identities/"+ci.ID); rec.Code != http.StatusForbidden {
		t.Fatalf("unlinked through another connector: %d", rec.Code)
	}
	if _, err := f.store.GetConnectorIdentity(ctx, other.ID, "ou_vic_other"); err != nil {
		t.Fatal("link on the other connector was removed")
	}
	// The identities list shows others' open_id and email only to managers.
	if err := f.store.LinkConnectorIdentity(ctx, f.conn.ID, "ou_olga", "", f.owner.ID); err != nil {
		t.Fatal(err)
	}
	body := f.do(f.victim, http.MethodGet, "/api/connectors/"+f.conn.ID+"/identities").Body.String()
	if strings.Contains(body, "ou_olga") || strings.Contains(body, f.owner.Email) || !strings.Contains(body, f.owner.Name) {
		t.Fatalf("plain member sees others' ids: %s", body)
	}
}
