package connectors

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	lark "github.com/larksuite/oapi-sdk-go/v3"
	larkcore "github.com/larksuite/oapi-sdk-go/v3/core"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

type fakeGroupListerLark struct {
	*fakeLarkAPI
	groups []ChatGroup
	err    error
}

func (f *fakeGroupListerLark) ListChats(context.Context) ([]ChatGroup, error) {
	if f.err != nil {
		return nil, f.err
	}
	return append([]ChatGroup(nil), f.groups...), nil
}

func TestLarkProviderRegisteredAndListGroups(t *testing.T) {
	api := &fakeGroupListerLark{
		fakeLarkAPI: &fakeLarkAPI{bot: LarkBot{OpenID: "ou_bot", Name: "Ton Bot"}},
		groups: []ChatGroup{
			{ChatID: "oc_team_1", Name: "Payments Workstream", AvatarURL: "https://lark.example/g1.png"},
			{ChatID: "oc_team_2", Name: "Infra Ops"},
		},
	}
	h, c := newLarkHarnessWith(t, protocol.LarkConnectorConfig{AppID: "cli_1", AppSecret: "sec", Domain: "lark"}, func(d *Deps) {
		d.NewLarkAPI = func(protocol.LarkConnectorConfig) LarkAPI { return api }
	})

	p, ok := h.m.Provider(protocol.ConnectorKindLark)
	if !ok {
		t.Fatal("built-in lark provider not registered")
	}
	if p.Kind() != protocol.ConnectorKindLark || p.Label(c) != "Lark" {
		t.Fatalf("provider kind=%q label=%q", p.Kind(), p.Label(c))
	}
	caps := p.Capabilities()
	if !caps.SupportsMediaIn || !caps.SupportsMediaOut || !caps.SupportsTyping || !caps.SupportsIntegrationThreads {
		t.Fatalf("unexpected lark capabilities: %+v", caps)
	}

	groups, err := h.m.ListGroups(context.Background(), c.ID)
	if err != nil {
		t.Fatalf("ListGroups: %v", err)
	}
	if len(groups) != 2 || groups[0].ChatID != "oc_team_1" || groups[0].Name != "Payments Workstream" {
		t.Fatalf("groups = %+v", groups)
	}
	if h.m.ProfileScopesMissing(c.ID) {
		t.Fatal("ProfileScopesMissing should be false after successful ListGroups")
	}

	// Missing im:chat:readonly scope flags ProfileScopesMissing so UI can show the grant link.
	api.err = ErrLarkChatScope
	if _, err := h.m.ListGroups(context.Background(), c.ID); !errors.Is(err, ErrLarkChatScope) {
		t.Fatalf("expected ErrLarkChatScope, got %v", err)
	}
	if !h.m.ProfileScopesMissing(c.ID) {
		t.Fatal("ProfileScopesMissing not flagged after ErrLarkChatScope")
	}
}

func TestSDKLarkAPIListChatsPaginationAndScopeError(t *testing.T) {
	scopeErr := false
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/open-apis/auth/v3/tenant_access_token/internal":
			_, _ = w.Write([]byte(`{"code":0,"tenant_access_token":"t-tok","expire":7200}`))
		case "/open-apis/im/v1/chats":
			if scopeErr {
				_, _ = w.Write([]byte(`{"code":99991672,"msg":"Access denied. One of the following scopes is required: [im:chat:readonly]"}`))
				return
			}
			pt := r.URL.Query().Get("page_token")
			if pt == "" {
				_ = json.NewEncoder(w).Encode(map[string]any{
					"code": 0,
					"data": map[string]any{
						"items":      []map[string]any{{"chat_id": "oc_1", "name": "Alpha", "avatar": "https://img/1.png", "description": "Team Alpha"}},
						"has_more":   true,
						"page_token": "p2",
					},
				})
				return
			}
			if pt == "p2" {
				_ = json.NewEncoder(w).Encode(map[string]any{
					"code": 0,
					"data": map[string]any{
						"items":    []map[string]any{{"chat_id": "oc_2", "name": "Beta"}},
						"has_more": false,
					},
				})
				return
			}
			http.Error(w, "unexpected page token", http.StatusBadRequest)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	api := &sdkLarkAPI{client: lark.NewClient("cli_x", "sec_x",
		lark.WithOpenBaseUrl(srv.URL),
		lark.WithLogLevel(larkcore.LogLevelError),
		lark.WithLogger(quietLarkLogger{}),
	)}

	groups, err := api.ListChats(context.Background())
	if err != nil {
		t.Fatalf("ListChats: %v", err)
	}
	if len(groups) != 2 || groups[0].ChatID != "oc_1" || groups[0].Name != "Alpha" || groups[0].Description != "Team Alpha" || groups[1].ChatID != "oc_2" {
		t.Fatalf("groups = %+v", groups)
	}

	scopeErr = true
	if _, err := api.ListChats(context.Background()); !errors.Is(err, ErrLarkChatScope) {
		t.Fatalf("expected ErrLarkChatScope, got %v", err)
	}
}

func TestLarkProviderMentionDetectionAndReplyToChatWithoutReplyMessage(t *testing.T) {
	h, c := newLarkHarnessWith(t, protocol.LarkConnectorConfig{AppID: "cli_1", AppSecret: "sec"}, nil)
	p, _ := h.m.Provider(protocol.ConnectorKindLark)

	// MentionDetected checks both MentionsBot flag and Mentions slice against bot identity.
	bot := ChatBotIdentity{ExternalID: "ou_bot", Name: "Ton Bot"}
	if !p.MentionDetected(ChatMessage{Mentions: []ChatMention{{ExternalID: "ou_bot"}}}, bot) {
		t.Fatal("expected mention matched by bot ExternalID")
	}
	if p.MentionDetected(ChatMessage{Mentions: []ChatMention{{ExternalID: "ou_someone_else"}}}, bot) {
		t.Fatal("non-bot mention falsely detected as bot mention")
	}

	// A reply with ChatID only (no ReplyToMessageID) sends directly to the group via Send("chat_id", ...).
	msgs, err := p.PlanReply(context.Background(), c, ChatReplyRequest{
		Target: ChatReplyTarget{ChatID: "oc_workstream", ChatKind: ChatKindGroup, ChatType: "group"},
		Text:   "Update posted to group.",
	})
	if err != nil || len(msgs) != 1 {
		t.Fatalf("reply without target message: %q %v", msgs, err)
	}
	if _, err := p.PostMessage(context.Background(), c, msgs[0], "key"); err != nil {
		t.Fatal(err)
	}
	h.api.mu.Lock()
	sends := append([]larkReply(nil), h.api.sends...)
	h.api.mu.Unlock()
	if len(sends) != 1 || sends[0].messageID != "chat_id:oc_workstream" || !strings.Contains(sends[0].content, "Update posted to group.") {
		t.Fatalf("expected Send to chat_id:oc_workstream, got %+v", sends)
	}
}
