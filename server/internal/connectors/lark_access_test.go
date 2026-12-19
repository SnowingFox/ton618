package connectors

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// TON-90: who may use a captain's Lark bot is configurable, and the server re-checks the
// group-chat switch, the account link, workspace membership and the access policy on every
// message.

func boolPtr(b bool) *bool { return &b }

func TestLarkAccessAllowsPolicyMatrix(t *testing.T) {
	dm := LarkMessage{ChatType: "p2p", ChatID: "oc_dm"}
	group := LarkMessage{ChatType: "group", ChatID: "oc_team"}
	other := LarkMessage{ChatType: "group", ChatID: "oc_other"}
	members := protocol.LarkConnectorConfig{}.EffectiveLarkAccess()
	allow := protocol.LarkAccessPolicy{Mode: protocol.LarkAccessAllowlist, People: []string{"user-ada"}, Groups: []string{"oc_team"}, GroupChats: boolPtr(true)}
	dmOnly := protocol.LarkAccessPolicy{Mode: protocol.LarkAccessMembers, GroupChats: boolPtr(false)}

	cases := []struct {
		name   string
		policy protocol.LarkAccessPolicy
		user   string
		msg    LarkMessage
		want   bool
	}{
		{"members: any member in a DM", members, "user-bob", dm, true},
		{"members: any member in a group", members, "user-bob", group, true},
		{"allowlist: listed person in a DM", allow, "user-ada", dm, true},
		{"allowlist: unlisted person in a DM", allow, "user-bob", dm, false},
		{"allowlist: unlisted person in a listed group", allow, "user-bob", group, true},
		{"allowlist: unlisted person in another group", allow, "user-bob", other, false},
		{"allowlist: listed person in another group", allow, "user-ada", other, true},
		{"allowlist: empty user never matches people", allow, "", dm, false},
		{"group chats off: group refused", dmOnly, "user-ada", group, false},
		{"group chats off: DM allowed", dmOnly, "user-ada", dm, true},
	}
	for _, tc := range cases {
		if got := LarkAccessAllows(tc.policy, tc.user, tc.msg); got != tc.want {
			t.Errorf("%s: got %v, want %v", tc.name, got, tc.want)
		}
	}
}

func TestEffectiveLarkAccessDefaults(t *testing.T) {
	p := protocol.LarkConnectorConfig{}.EffectiveLarkAccess()
	if p.Mode != protocol.LarkAccessMembers || p.GroupChats == nil || !*p.GroupChats || p.People == nil || p.Groups == nil {
		t.Fatalf("defaults: %+v", p)
	}
	p = protocol.LarkConnectorConfig{Access: &protocol.LarkAccessPolicy{Mode: "bogus"}}.EffectiveLarkAccess()
	if p.Mode != protocol.LarkAccessMembers {
		t.Fatalf("an unknown mode must fall back to members, got %q", p.Mode)
	}
}

// accessHarness links three people: ada and bob are workspace members, gone has left.
func accessHarness(t *testing.T, access *protocol.LarkAccessPolicy) (*larkHarness, protocol.Connector, *memIdentities) {
	t.Helper()
	h, c, ids, _ := bindingHarness(t, protocol.LarkConnectorConfig{AppID: "cli", AppSecret: "s", Access: access})
	ids.links["conn-lark|ou_ada"] = "user-ada"
	ids.links["conn-lark|ou_bob"] = "user-bob"
	ids.links["conn-lark|ou_gone"] = "user-gone"
	ids.members["ws-1|user-ada"] = true
	ids.members["ws-1|user-bob"] = true
	return h, c, ids
}

func TestLarkAllowlistRefusesUnlistedMemberAndDeliversListedOne(t *testing.T) {
	h, _, _ := accessHarness(t, &protocol.LarkAccessPolicy{Mode: protocol.LarkAccessAllowlist, People: []string{"user-ada"}})
	stream := h.start(t)

	stream.push(t, larkEvent("e1", "om_b", "oc_dm_b", "p2p", "ou_bob", "text", `{"text":"hi"}`, ""))
	waitFor(t, "refusal", func() bool {
		return h.api.replyCount() > 0 && strings.Contains(replyText(t, h.api.lastReply(t)), "limited to specific people")
	})
	if h.sender.count() != 0 {
		t.Fatal("an unlisted member reached the captain")
	}

	stream.push(t, larkEvent("e2", "om_a", "oc_dm_a", "p2p", "ou_ada", "text", `{"text":"status?"}`, ""))
	if got := h.sender.wait(t); got.userID != "user-ada" {
		t.Fatalf("delivered as %q", got.userID)
	}
}

func TestLarkAllowlistedGroupLetsAnyLinkedMemberIn(t *testing.T) {
	h, _, _ := accessHarness(t, &protocol.LarkAccessPolicy{Mode: protocol.LarkAccessAllowlist, Groups: []string{"oc_team"}})
	stream := h.start(t)

	stream.push(t, larkEvent("e1", "om_1", "oc_team", "group", "ou_bob", "text", `{"text":"@_user_1 deploy?"}`, botMentionJSON))
	if got := h.sender.wait(t); got.userID != "user-bob" {
		t.Fatalf("delivered as %q", got.userID)
	}
	stream.push(t, larkEvent("e2", "om_2", "oc_elsewhere", "group", "ou_bob", "text", `{"text":"@_user_1 deploy?"}`, botMentionJSON))
	waitFor(t, "refusal in an unlisted group", func() bool {
		return strings.Contains(replyText(t, h.api.lastReply(t)), "limited to specific people")
	})
	if h.sender.count() != 1 {
		t.Fatalf("an unlisted group reached the captain (%d deliveries)", h.sender.count())
	}
}

func TestLarkGroupChatsOffAnswersDirectMessagesOnly(t *testing.T) {
	h, _, ids := accessHarness(t, &protocol.LarkAccessPolicy{Mode: protocol.LarkAccessMembers, GroupChats: boolPtr(false)})
	stream := h.start(t)

	stream.push(t, larkEvent("e1", "om_g", "oc_team", "group", "ou_ada", "text", `{"text":"@_user_1 hi"}`, botMentionJSON))
	waitFor(t, "group refusal", func() bool {
		return h.api.replyCount() > 0 && strings.Contains(replyText(t, h.api.lastReply(t)), "only answer direct messages")
	})
	// Refused before linking: an unlinked person in a group gets no binding link either.
	stream.push(t, larkEvent("e2", "om_g2", "oc_team", "group", "ou_new", "text", `{"text":"@_user_1 hi"}`, botMentionJSON))
	waitFor(t, "second refusal", func() bool { return h.api.replyCount() == 2 })
	if ids.tokenCount() != 0 {
		t.Fatal("a binding link went out for a group message while group chats are off")
	}
	stream.push(t, larkEvent("e3", "om_d", "oc_dm", "p2p", "ou_ada", "text", `{"text":"hi"}`, ""))
	if got := h.sender.wait(t); got.userID != "user-ada" {
		t.Fatalf("DM delivered as %q", got.userID)
	}
	if h.sender.count() != 1 {
		t.Fatalf("expected only the DM to reach the captain, got %d", h.sender.count())
	}
}

// The policy is read from the store on every message: changing it applies to the next message
// without restarting the connection.
func TestLarkAccessChangeAppliesToTheNextMessage(t *testing.T) {
	h, c, _ := accessHarness(t, nil)
	stream := h.start(t)

	stream.push(t, larkEvent("e1", "om_1", "oc_dm_b", "p2p", "ou_bob", "text", `{"text":"one"}`, ""))
	h.sender.wait(t)

	cfg := *c.Lark
	cfg.Access = &protocol.LarkAccessPolicy{Mode: protocol.LarkAccessAllowlist, People: []string{"user-ada"}}
	c.Lark = &cfg
	h.store.mu.Lock()
	h.store.connectors[c.ID] = c
	h.store.mu.Unlock()

	stream.push(t, larkEvent("e2", "om_2", "oc_dm_b", "p2p", "ou_bob", "text", `{"text":"two"}`, ""))
	waitFor(t, "refusal after the change", func() bool {
		return h.api.replyCount() > 0 && strings.Contains(replyText(t, h.api.lastReply(t)), "limited to specific people")
	})
	time.Sleep(20 * time.Millisecond)
	if h.sender.count() != 1 {
		t.Fatalf("the second message reached the captain after access was narrowed (%d)", h.sender.count())
	}
}

// Membership is re-checked on every message: someone who left the workspace is refused even if
// the allowlist still names them.
func TestLarkAllowlistedPersonWhoLeftIsRefused(t *testing.T) {
	h, _, _ := accessHarness(t, &protocol.LarkAccessPolicy{Mode: protocol.LarkAccessAllowlist, People: []string{"user-gone"}})
	stream := h.start(t)
	stream.push(t, larkEvent("e1", "om_1", "oc_dm", "p2p", "ou_gone", "text", `{"text":"hi"}`, ""))
	waitFor(t, "refusal", func() bool {
		return h.api.replyCount() > 0 && strings.Contains(replyText(t, h.api.lastReply(t)), "no longer a member")
	})
	if h.sender.count() != 0 {
		t.Fatal("a former member reached the captain")
	}
}

// The message held while someone linked their account faces the same policy.
func TestLarkHeldMessageRespectsAccessAfterLinking(t *testing.T) {
	h, c, _ := accessHarness(t, &protocol.LarkAccessPolicy{Mode: protocol.LarkAccessAllowlist, People: []string{"user-ada"}})
	h.start(t)
	pending := LarkPending{MessageID: "om_held", ChatID: "oc_dm_b", ChatType: "p2p", SenderOpen: "ou_bob", Text: "held"}
	if err := h.m.DeliverLinkedLark(context.Background(), c.ID, pending, "user-bob"); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(replyText(t, h.api.lastReply(t)), "not on the list") {
		t.Fatalf("expected an access notice, got %q", replyText(t, h.api.lastReply(t)))
	}
	time.Sleep(20 * time.Millisecond)
	if h.sender.count() != 0 {
		t.Fatal("a held message from an unlisted member reached the captain")
	}
	if err := h.m.DeliverLinkedLark(context.Background(), c.ID, LarkPending{MessageID: "om_ok", ChatID: "oc_dm_a", ChatType: "p2p", SenderOpen: "ou_ada", Text: "ok"}, "user-ada"); err != nil {
		t.Fatal(err)
	}
	if got := h.sender.wait(t); got.userID != "user-ada" {
		t.Fatalf("held message delivered as %q", got.userID)
	}
}

// --- names (TON-90) ---

type scopeLessLark struct {
	*fakeLarkAPI
}

func (scopeLessLark) UserProfile(context.Context, string) (LarkProfile, error) {
	return LarkProfile{}, ErrLarkContactScope
}

func (scopeLessLark) ChatProfile(context.Context, string) (LarkProfile, error) {
	return LarkProfile{}, ErrLarkChatScope
}

type linkedProfiles struct {
	*memIdentities
	names map[string]string
}

func (l linkedProfiles) UserProfile(_ context.Context, userID string) (LarkProfile, error) {
	if n, ok := l.names[userID]; ok {
		return LarkProfile{Name: n, AvatarURL: "https://galaxia.example/" + userID + ".png"}, nil
	}
	return LarkProfile{}, errors.New("no such user")
}

// Without a contact scope the conversation is not named after the linked galaxia account: it
// stays unnamed (the UI shows "Feishu user" plus the linked account as a hint), the account's
// name only labels the message log and the turn, and the connector is flagged as missing scopes.
func TestLarkDMWithoutContactScopeIsNotNamedAfterTheLinkedAccount(t *testing.T) {
	ids := newMemIdentities()
	ids.links["conn-lark|ou_ada"] = "user-ada"
	ids.members["ws-1|user-ada"] = true
	api := scopeLessLark{&fakeLarkAPI{bot: LarkBot{OpenID: "ou_bot", Name: "Ton Bot"}}}
	h, c := newLarkHarnessWith(t, protocol.LarkConnectorConfig{AppID: "cli", AppSecret: "s"}, func(d *Deps) {
		d.Identities = linkedProfiles{memIdentities: ids, names: map[string]string{"user-ada": "Local Owner"}}
		d.PublicURL = "https://galaxia.example/"
		d.NewLarkAPI = func(protocol.LarkConnectorConfig) LarkAPI { return api }
	})
	stream := h.start(t)
	stream.push(t, larkEvent("e1", "om_1", "oc_dm", "p2p", "ou_ada", "text", `{"text":"hi"}`, ""))
	got := h.sender.wait(t)
	if !strings.Contains(got.message, "from Local Owner (ou_ada)") {
		t.Fatalf("the turn should still say who wrote: %q", got.message)
	}
	conv, _ := h.store.convByKey("lark:oc_dm")
	if conv.DisplayName != "" || conv.AvatarURL != "" {
		t.Fatalf("DM named after the linked account: %q %q", conv.DisplayName, conv.AvatarURL)
	}
	if conv.Meta.Sender != "ou_ada" {
		t.Fatalf("meta.sender carries the linked name: %q", conv.Meta.Sender)
	}
	if !h.m.ProfileScopesMissing(c.ID) {
		t.Fatal("missing contact scope not flagged")
	}
}

// With the scope, the Lark name and avatar win and the missing-scope flag clears.
func TestLarkDMPrefersTheLarkNameOverTheLinkedAccount(t *testing.T) {
	ids := newMemIdentities()
	ids.links["conn-lark|ou_ada"] = "user-ada"
	ids.members["ws-1|user-ada"] = true
	api := &fakeProfilerLark{
		fakeLarkAPI: &fakeLarkAPI{bot: LarkBot{OpenID: "ou_bot", Name: "Ton Bot"}},
		users:       map[string]LarkProfile{"ou_ada": {Name: "Ada Lovelace", AvatarURL: "https://lark.example/ada.png"}},
	}
	h, c := newLarkHarnessWith(t, protocol.LarkConnectorConfig{AppID: "cli", AppSecret: "s"}, func(d *Deps) {
		d.Identities = linkedProfiles{memIdentities: ids, names: map[string]string{"user-ada": "Local Owner"}}
		d.PublicURL = "https://galaxia.example/"
		d.NewLarkAPI = func(protocol.LarkConnectorConfig) LarkAPI { return api }
	})
	h.m.scopes.set(c.ID, true)
	stream := h.start(t)
	stream.push(t, larkEvent("e1", "om_1", "oc_dm", "p2p", "ou_ada", "text", `{"text":"hi"}`, ""))
	got := h.sender.wait(t)
	if !strings.Contains(got.message, "from Ada Lovelace (ou_ada)") {
		t.Fatalf("turn header: %q", got.message)
	}
	conv, _ := h.store.convByKey("lark:oc_dm")
	if conv.DisplayName != "Ada Lovelace" || conv.AvatarURL != "https://lark.example/ada.png" || conv.Meta.Sender != "Ada Lovelace (ou_ada)" {
		t.Fatalf("conversation: %q %q %q", conv.DisplayName, conv.AvatarURL, conv.Meta.Sender)
	}
	if h.m.ProfileScopesMissing(c.ID) {
		t.Fatal("missing-scope flag not cleared by a resolved name")
	}
}

func TestLarkQRScopesIncludeNamesAndGrantURL(t *testing.T) {
	for _, want := range LarkProfileScopes {
		found := false
		for _, s := range LarkQRScopes {
			found = found || s == want
		}
		if !found {
			t.Errorf("QR setup does not request %s", want)
		}
	}
	got := LarkScopeGrantURL(LarkRegionFeishu, "cli_x", LarkProfileScopes)
	want := "https://open.feishu.cn/app/cli_x/auth?q=contact:user.base:readonly,contact:user.basic_profile:readonly,im:chat:readonly&op_from=openapi&token_type=tenant"
	if got != want {
		t.Fatalf("grant URL\n got %s\nwant %s", got, want)
	}
}
