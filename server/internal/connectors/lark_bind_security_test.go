package connectors

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// unlinkingIdentities adds /unlink and pruning to memIdentities.
type unlinkingIdentities struct {
	*memIdentities
	pruneMu sync.Mutex
	prunes  int
}

func (s *unlinkingIdentities) UnlinkSender(_ context.Context, connectorID, externalID string) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	key := connectorID + "|" + externalID
	uid := s.links[key]
	delete(s.links, key)
	return uid, nil
}

func (s *unlinkingIdentities) PruneBindTokens(context.Context, time.Duration) error {
	s.pruneMu.Lock()
	s.prunes++
	s.pruneMu.Unlock()
	return nil
}

// TON-131: a linked sender sends /unlink; the link is removed (even when they were removed from
// the workspace), they are told in the chat, the linked galaxia user gets a notice for them only,
// and nothing reaches the bot.
func TestLarkUnlinkCommandRemovesTheLinkAndTellsTheMember(t *testing.T) {
	ids := &unlinkingIdentities{memIdentities: newMemIdentities()}
	ids.links["conn-lark|ou_ada"] = "user-ada" // not a member any more: /unlink still works
	h, _ := newLarkHarnessWith(t, protocol.LarkConnectorConfig{AppID: "cli", AppSecret: "s", BotName: "Atlas"}, func(d *Deps) {
		d.Identities = ids
		d.PublicURL = "https://galaxia.example/"
	})
	stream := h.start(t)

	stream.push(t, larkEvent("e1", "om_1", "oc_dm", "p2p", "ou_ada", "text", `{"text":"/unlink"}`, ""))
	if text := replyText(t, h.api.lastReply(t)); !strings.HasPrefix(text, "Unlinked.") {
		t.Fatalf("reply %q", text)
	}
	if uid, _ := ids.LinkedUser(context.Background(), "conn-lark", "ou_ada"); uid != "" {
		t.Fatalf("still linked to %q", uid)
	}
	waitFor(t, "unlink notice", func() bool { return h.bc.count(protocol.ConnectorAccountUnlinkedEvent) == 1 })
	h.bc.mu.Lock()
	var ev protocol.WorkspaceEvent
	for _, e := range h.bc.events {
		if e.Type == protocol.ConnectorAccountUnlinkedEvent {
			ev = e
		}
	}
	h.bc.mu.Unlock()
	if ev.OnlyUserID != "user-ada" || ev.WorkspaceID != "ws-1" || ev.Linked == nil || ev.Linked.Via != "chat" || ev.Linked.ConnectorName != "Atlas" {
		t.Fatalf("notice %+v linked %+v", ev, ev.Linked)
	}
	if h.sender.count() != 0 {
		t.Fatal("/unlink reached the bot")
	}

	// Not linked: a plain answer, no notice.
	stream.push(t, larkEvent("e2", "om_2", "oc_dm", "p2p", "ou_ada", "text", `{"text":"/unlink"}`, ""))
	waitFor(t, "second reply", func() bool { return h.api.replyCount() == 2 })
	if text := replyText(t, h.api.lastReply(t)); !strings.Contains(text, "isn't linked") {
		t.Fatalf("reply %q", text)
	}
	if h.bc.count(protocol.ConnectorAccountUnlinkedEvent) != 1 {
		t.Fatal("notice for an unlinked sender")
	}
}

// TON-131 L11: the link message says 15 minutes and that the link is only for the sender.
func TestLarkBindLinkCopy(t *testing.T) {
	h, _, ids, _ := bindingHarness(t, protocol.LarkConnectorConfig{AppID: "cli", AppSecret: "s"})
	stream := h.start(t)
	stream.push(t, larkEvent("e1", "om_1", "oc_dm", "p2p", "ou_new", "text", `{"text":"hello"}`, ""))
	text := replyText(t, h.api.lastReply(t))
	if !strings.Contains(text, "expires in 15 minutes") || !strings.Contains(text, "only for you") || strings.Contains(text, "30 minutes") {
		t.Fatalf("link copy %q", text)
	}
	if ids.tokenCount() != 1 {
		t.Fatalf("tokens %d", ids.tokenCount())
	}
	if larkBindTTL != 15*time.Minute {
		t.Fatalf("larkBindTTL = %v", larkBindTTL)
	}
}

// TON-131 L12: bind tokens are pruned on a timer, not only at start.
func TestLarkBindTokensArePrunedOnATimer(t *testing.T) {
	ids := &unlinkingIdentities{memIdentities: newMemIdentities()}
	h, _ := newLarkHarnessWith(t, protocol.LarkConnectorConfig{AppID: "cli", AppSecret: "s"}, func(d *Deps) { d.Identities = ids })
	go h.m.pruneBindTokensLoop(ids, 5*time.Millisecond)
	waitFor(t, "periodic prune", func() bool {
		ids.pruneMu.Lock()
		defer ids.pruneMu.Unlock()
		return ids.prunes >= 3
	})
}

// The device-flow client against a fake Feishu: begin with the app's credentials, pending, then
// the approving user's open_id from user_info.
func TestLarkUserAuthClientDeviceFlow(t *testing.T) {
	var mu sync.Mutex
	polls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case larkDeviceAuthorizationPath:
			user, pass, ok := r.BasicAuth()
			_ = r.ParseForm()
			if !ok || user != "cli_x" || pass != "sec" || r.Form.Get("client_id") != "cli_x" {
				w.WriteHeader(http.StatusUnauthorized)
				_, _ = w.Write([]byte(`{"error":"invalid_client"}`))
				return
			}
			_, _ = w.Write([]byte(`{"device_code":"dc1","user_code":"AB-CD","verification_uri":"https://accounts.feishu.cn/v","verification_uri_complete":"https://accounts.feishu.cn/v?user_code=AB-CD","expires_in":600,"interval":5}`))
		case larkOAuthTokenPath:
			_ = r.ParseForm()
			if r.Form.Get("grant_type") != larkDeviceCodeGrant || r.Form.Get("device_code") != "dc1" || r.Form.Get("client_secret") != "sec" {
				w.WriteHeader(http.StatusBadRequest)
				_, _ = w.Write([]byte(`{"error":"invalid_grant"}`))
				return
			}
			mu.Lock()
			polls++
			n := polls
			mu.Unlock()
			if n == 1 {
				w.WriteHeader(http.StatusBadRequest)
				_, _ = w.Write([]byte(`{"error":"authorization_pending","code":20094}`))
				return
			}
			_, _ = w.Write([]byte(`{"access_token":"u-tok","token_type":"Bearer","expires_in":7200}`))
		case larkUserInfoPath:
			if r.Header.Get("Authorization") != "Bearer u-tok" {
				_, _ = w.Write([]byte(`{"code":20005,"msg":"invalid access token"}`))
				return
			}
			_, _ = w.Write([]byte(`{"code":0,"data":{"open_id":"ou_ada","name":"Ada"}}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	c := NewLarkUserAuthClient(LarkUserAuthConfig{FeishuAccounts: srv.URL, FeishuOpen: srv.URL, TimeUnit: time.Millisecond})
	cfg := protocol.LarkConnectorConfig{AppID: "cli_x", AppSecret: "sec", Domain: "feishu"}
	ctx := context.Background()

	b, err := c.Begin(ctx, cfg)
	if err != nil || b.DeviceCode != "dc1" || b.UserCode != "AB-CD" || !strings.Contains(b.VerifyURL, "user_code=AB-CD") || b.Interval != 5*time.Millisecond {
		t.Fatalf("begin %+v %v", b, err)
	}
	if p, err := c.Poll(ctx, cfg, "dc1"); err != nil || !p.Pending {
		t.Fatalf("first poll %+v %v", p, err)
	}
	if p, err := c.Poll(ctx, cfg, "dc1"); err != nil || p.OpenID != "ou_ada" || p.Name != "Ada" {
		t.Fatalf("second poll %+v %v", p, err)
	}
	// A spent device code reads as expired; no secret means no call at all.
	if p, err := c.Poll(ctx, cfg, "other"); err != nil || p.Err == nil || p.Err.Code != "expired_token" {
		t.Fatalf("bad code %+v %v", p, err)
	}
	if _, err := c.Begin(ctx, protocol.LarkConnectorConfig{AppID: "cli_x"}); err == nil {
		t.Fatal("begin without a secret")
	}
	raw, _ := json.Marshal(b)
	if !strings.Contains(string(raw), "dc1") {
		t.Fatal("sanity: begin carries the device code (the API keeps it server-side)")
	}
}
