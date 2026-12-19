package connectors

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// --- fakes for binding and /issue ---

type memIdentities struct {
	mu      sync.Mutex
	links   map[string]string // connector|externalID -> userID
	members map[string]bool   // workspace|userID
	tokens  []memToken
	first   int
}

type memToken struct {
	connectorID, externalID, hash string
	pending                       json.RawMessage
	created                       time.Time
}

func newMemIdentities() *memIdentities {
	return &memIdentities{links: map[string]string{}, members: map[string]bool{}}
}

func (s *memIdentities) LinkedUser(_ context.Context, connectorID, externalID string) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.links[connectorID+"|"+externalID], nil
}

func (s *memIdentities) IsWorkspaceMember(_ context.Context, workspaceID, userID string) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.members[workspaceID+"|"+userID], nil
}

func (s *memIdentities) IssueBindToken(_ context.Context, connectorID, externalID, _ string, hash string, pending json.RawMessage, _ time.Time, since time.Time) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := len(s.tokens) - 1; i >= 0; i-- {
		t := s.tokens[i]
		if t.connectorID == connectorID && t.externalID == externalID && t.created.After(since) {
			s.tokens[i].pending = pending
			return false, nil
		}
	}
	s.tokens = append(s.tokens, memToken{connectorID, externalID, hash, pending, time.Now()})
	return true, nil
}

func (s *memIdentities) RevokeBindToken(_ context.Context, connectorID, hash string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i, t := range s.tokens {
		if t.connectorID == connectorID && t.hash == hash {
			s.tokens = append(s.tokens[:i], s.tokens[i+1:]...)
			break
		}
	}
	return nil
}

func (s *memIdentities) MarkFirstMessage(context.Context, string) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.first++
	return s.first == 1, nil
}

func (s *memIdentities) tokenCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.tokens)
}

type fakeIssues struct {
	mu    sync.Mutex
	calls []string
}

func (f *fakeIssues) CreateIssueFromChat(_ context.Context, c protocol.Connector, userID, title, desc string) (protocol.Issue, string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, userID+"|"+title+"|"+desc)
	return protocol.Issue{Code: "TON-9", Title: title}, "https://galaxia.example/bots/" + c.BotID + "?issue=TON-9", nil
}

func bindingHarness(t *testing.T, cfg protocol.LarkConnectorConfig) (*larkHarness, protocol.Connector, *memIdentities, *fakeIssues) {
	t.Helper()
	ids := newMemIdentities()
	issues := &fakeIssues{}
	h, c := newLarkHarnessWith(t, cfg, func(d *Deps) {
		d.Identities = ids
		d.Issues = issues
		d.PublicURL = "https://galaxia.example/"
	})
	return h, c, ids, issues
}

func (f *fakeLarkAPI) replyCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.replies)
}

func (f *fakeLarkAPI) lastReply(t *testing.T) larkReply {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		f.mu.Lock()
		n := len(f.replies)
		var r larkReply
		if n > 0 {
			r = f.replies[n-1]
		}
		f.mu.Unlock()
		if n > 0 {
			return r
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("no Lark reply was sent")
	return larkReply{}
}

func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", what)
}

func replyText(t *testing.T, r larkReply) string {
	t.Helper()
	var c struct {
		Text string `json:"text"`
	}
	if err := json.Unmarshal([]byte(r.content), &c); err != nil {
		t.Fatalf("reply content %q: %v", r.content, err)
	}
	return c.Text
}

// --- tests ---

func TestLarkUnlinkedSenderGetsOneBindingLinkAndNothingReachesTheBot(t *testing.T) {
	h, _, ids, _ := bindingHarness(t, protocol.LarkConnectorConfig{AppID: "cli", AppSecret: "s"})
	stream := h.start(t)

	stream.push(t, larkEvent("e1", "om_1", "oc_dm", "p2p", "ou_new", "text", `{"text":"hello"}`, ""))
	r := h.api.lastReply(t)
	text := replyText(t, r)
	if r.messageID != "om_1" || !strings.Contains(text, "https://galaxia.example/lark/bind?token=") {
		t.Fatalf("expected a binding link reply, got %+v (%q)", r, text)
	}
	// A second message within the resend window refreshes the held message, no second link.
	stream.push(t, larkEvent("e2", "om_2", "oc_dm", "p2p", "ou_new", "text", `{"text":"are you there?"}`, ""))
	waitFor(t, "held message refresh", func() bool {
		ids.mu.Lock()
		defer ids.mu.Unlock()
		return len(ids.tokens) == 1 && strings.Contains(string(ids.tokens[0].pending), "are you there?")
	})
	time.Sleep(30 * time.Millisecond)
	if h.api.replyCount() != 1 || ids.tokenCount() != 1 {
		t.Fatalf("expected one link, got %d replies / %d tokens", h.api.replyCount(), ids.tokenCount())
	}
	if h.sender.count() != 0 {
		t.Fatalf("an unlinked sender reached the bot")
	}
	// The stored hash matches the token in the link, and the raw token is not stored.
	link := text[strings.Index(text, "token=")+len("token="):]
	link = strings.Fields(link)[0]
	ids.mu.Lock()
	hash := ids.tokens[0].hash
	ids.mu.Unlock()
	if HashBindToken(link) != hash || strings.Contains(hash, link) {
		t.Fatalf("token hash mismatch")
	}
}

func TestLarkGroupBindingLinkGoesToADirectMessage(t *testing.T) {
	h, _, _, _ := bindingHarness(t, protocol.LarkConnectorConfig{AppID: "cli", AppSecret: "s"})
	stream := h.start(t)
	mention := `[{"key":"@_user_1","id":{"open_id":"ou_bot"},"name":"Ton Bot"}]`
	stream.push(t, larkEvent("e1", "om_g", "oc_grp", "group", "ou_new", "text", `{"text":"@_user_1 help"}`, mention))
	r := h.api.lastReply(t)
	if strings.Contains(r.content, "lark/bind") {
		t.Fatalf("binding link leaked into the group: %q", r.content)
	}
	h.api.mu.Lock()
	sends := append([]larkReply(nil), h.api.sends...)
	h.api.mu.Unlock()
	if len(sends) != 1 || sends[0].messageID != "open_id:ou_new" || !strings.Contains(sends[0].content, "lark/bind?token=") {
		t.Fatalf("expected the link as a DM to ou_new, got %+v", sends)
	}
}

func TestLarkLinkedMemberIsDeliveredAsThemselvesAndNonMemberIsRefused(t *testing.T) {
	h, c, ids, _ := bindingHarness(t, protocol.LarkConnectorConfig{AppID: "cli", AppSecret: "s"})
	ids.links["conn-lark|ou_ada"] = "user-ada"
	ids.members["ws-1|user-ada"] = true
	ids.links["conn-lark|ou_gone"] = "user-gone"
	stream := h.start(t)

	stream.push(t, larkEvent("e1", "om_1", "oc_dm", "p2p", "ou_ada", "text", `{"text":"deploy status?"}`, ""))
	got := h.sender.wait(t)
	if got.userID != "user-ada" || got.threadID != c.BotID {
		t.Fatalf("delivered as %q to %q", got.userID, got.threadID)
	}
	if !strings.Contains(got.message, "[lark ids: chat_id=oc_dm chat_type=p2p message_id=om_1 sender_open_id=ou_ada]") {
		t.Fatalf("missing lark ids in %q", got.message)
	}
	if !strings.HasSuffix(got.message, "deploy status?") {
		t.Fatalf("message text not last: %q", got.message)
	}
	conv, _ := h.store.convByKey("lark:oc_dm")
	if conv.Meta.LastMessageText != "deploy status?" || conv.Meta.SenderOpenID != "ou_ada" {
		t.Fatalf("conversation meta %+v", conv.Meta)
	}
	if ids.first != 1 {
		t.Fatalf("first message not recorded (%d)", ids.first)
	}

	stream.push(t, larkEvent("e2", "om_2", "oc_dm2", "p2p", "ou_gone", "text", `{"text":"hi"}`, ""))
	r := h.api.lastReply(t)
	waitFor(t, "refusal", func() bool { return strings.Contains(h.api.lastReply(t).content, "no longer a member") })
	_ = r
	if h.sender.count() != 1 {
		t.Fatalf("non-member reached the bot")
	}
}

// TON-133 L6: the legacy "allowed without linking" list no longer lets anyone in. A sender
// listed in a stored config but never linked gets a one-time link like everyone else, and
// nothing reaches the captain as its owner.
func TestLarkLegacyAllowListNoLongerBypassesLinking(t *testing.T) {
	ids := newMemIdentities()
	h, _ := newLarkHarnessWith(t, protocol.LarkConnectorConfig{AppID: "cli", AppSecret: "s"}, func(d *Deps) {
		d.Identities = ids
		d.PublicURL = "https://galaxia.example/"
	})
	// A connector saved before TON-133 still carries the old list.
	c := h.store.connectors["conn-lark"]
	legacy := *c.Lark
	legacy.AllowedUsers = []string{"ou_stranger", "stranger@example.com"}
	c.Lark = &legacy
	h.store.connectors["conn-lark"] = c
	stream := h.start(t)
	stream.push(t, larkEvent("e1", "om_1", "oc_dm", "p2p", "ou_stranger", "text", `{"text":"hi"}`, ""))
	reply := h.api.lastReply(t)
	if !strings.Contains(reply.content, "/lark/bind?token=") {
		t.Fatalf("a legacy allow-listed sender should get a link, got %q", reply.content)
	}
	time.Sleep(50 * time.Millisecond)
	if h.sender.count() != 0 {
		t.Fatal("a legacy allow-listed, unlinked sender reached the bot")
	}
	if ids.tokenCount() != 1 {
		t.Fatalf("want one held message, got %d", ids.tokenCount())
	}
}

func TestLarkIssueAndHelpCommandsAreAnsweredByTheConnector(t *testing.T) {
	h, _, ids, issues := bindingHarness(t, protocol.LarkConnectorConfig{AppID: "cli", AppSecret: "s"})
	ids.links["conn-lark|ou_ada"] = "user-ada"
	ids.members["ws-1|user-ada"] = true
	stream := h.start(t)

	stream.push(t, larkEvent("e1", "om_1", "oc_dm", "p2p", "ou_ada", "text", `{"text":"/issue Fix the login redirect\nSafari stays on /signin."}`, ""))
	waitFor(t, "issue reply", func() bool { return h.api.replyCount() == 1 })
	if txt := replyText(t, h.api.lastReply(t)); !strings.Contains(txt, "Created TON-9: Fix the login redirect") || !strings.Contains(txt, "?issue=TON-9") {
		t.Fatalf("issue reply %q", txt)
	}
	if len(issues.calls) != 1 || issues.calls[0] != "user-ada|Fix the login redirect|Safari stays on /signin." {
		t.Fatalf("issue calls %v", issues.calls)
	}

	stream.push(t, larkEvent("e2", "om_2", "oc_dm", "p2p", "ou_ada", "text", `{"text":"/issue"}`, ""))
	waitFor(t, "usage reply", func() bool { return h.api.replyCount() == 2 })
	if txt := replyText(t, h.api.lastReply(t)); !strings.HasPrefix(txt, "Usage: /issue <title>") {
		t.Fatalf("usage reply %q", txt)
	}
	stream.push(t, larkEvent("e3", "om_3", "oc_dm", "p2p", "ou_ada", "text", `{"text":"/help"}`, ""))
	waitFor(t, "help reply", func() bool { return h.api.replyCount() == 3 })
	if txt := replyText(t, h.api.lastReply(t)); !strings.Contains(txt, "/issue <title>") {
		t.Fatalf("help reply %q", txt)
	}
	time.Sleep(30 * time.Millisecond)
	if len(issues.calls) != 1 || h.sender.count() != 0 {
		t.Fatalf("commands must not reach the bot (%d sends, %d issues)", h.sender.count(), len(issues.calls))
	}
}

func TestLarkGroupMentionCarriesRecentContextAndThreadID(t *testing.T) {
	h, _, ids, _ := bindingHarness(t, protocol.LarkConnectorConfig{AppID: "cli", AppSecret: "s"})
	ids.links["conn-lark|ou_ada"] = "user-ada"
	ids.members["ws-1|user-ada"] = true
	now := time.Now().UTC()
	h.api.history = []LarkHistoryMessage{ // newest first, as Lark returns them
		{MessageID: "om_now", SenderID: "ou_ada", SenderType: "user", MsgType: "text", Content: `{"text":"@_user_1 why is CI red?"}`, CreateTime: now},
		{MessageID: "om_b", SenderID: "ou_bob", SenderType: "user", MsgType: "text", Content: `{"text":"the lint job fails"}`, CreateTime: now.Add(-time.Minute)},
		{MessageID: "om_a", SenderID: "ou_cat", SenderType: "user", MsgType: "text", Content: `{"text":"main is broken"}`, CreateTime: now.Add(-2 * time.Minute)},
		{MessageID: "om_old", SenderID: "ou_cat", SenderType: "user", MsgType: "text", Content: `{"text":"ancient"}`, CreateTime: now.Add(-5 * time.Hour)},
	}
	stream := h.start(t)
	mention := `[{"key":"@_user_1","id":{"open_id":"ou_bot"},"name":"Ton Bot"}]`
	ev := larkEvent("e1", "om_now", "oc_grp", "group", "ou_ada", "text", `{"text":"@_user_1 why is CI red?"}`, mention)
	ev = strings.Replace(ev, `"message_id": "om_now",`, `"message_id": "om_now", "thread_id": "omt_1",`, 1)
	stream.push(t, ev)
	got := h.sender.wait(t)
	ctxStart := strings.Index(got.message, "[recent group messages")
	if ctxStart < 0 {
		t.Fatalf("no group context in %q", got.message)
	}
	a, b := strings.Index(got.message, "ou_cat: main is broken"), strings.Index(got.message, "ou_bob: the lint job fails")
	if a < 0 || b < 0 || a > b {
		t.Fatalf("context should list older messages first: %q", got.message)
	}
	if strings.Contains(got.message, "ancient") || strings.Count(got.message, "why is CI red?") != 1 {
		t.Fatalf("context should skip old and current messages: %q", got.message)
	}
	if !strings.Contains(got.message, "thread_id=omt_1") {
		t.Fatalf("thread_id missing: %q", got.message)
	}
}

func TestLarkImagesAndFilesInboundAndTypingReaction(t *testing.T) {
	h, _, ids, _ := bindingHarness(t, protocol.LarkConnectorConfig{AppID: "cli", AppSecret: "s"})
	ids.links["conn-lark|ou_ada"] = "user-ada"
	ids.members["ws-1|user-ada"] = true
	png := append([]byte("\x89PNG\r\n\x1a\n"), make([]byte, 32)...)
	h.api.resources = map[string]LarkResource{"img_1": {Data: png, FileName: ""}}
	stream := h.start(t)

	post := `{"title":"","content":[[{"tag":"text","text":"see this"},{"tag":"img","image_key":"img_1"}]]}`
	stream.push(t, larkEvent("e1", "om_1", "oc_dm", "p2p", "ou_ada", "post", post, ""))
	got := h.sender.wait(t)
	if len(got.attachments) != 1 || got.attachments[0].Kind != "image" || got.attachments[0].MimeType != "image/png" ||
		!strings.HasPrefix(got.attachments[0].DataURL, "data:image/png;base64,"+base64.StdEncoding.EncodeToString(png)[:8]) {
		t.Fatalf("image attachment %+v", got.attachments)
	}
	if h.api.liveReactions() != 1 {
		t.Fatalf("expected a typing reaction while the bot works")
	}

	stream.push(t, larkEvent("e2", "om_2", "oc_dm", "p2p", "ou_ada", "file", `{"file_key":"file_v3_x","file_name":"spec.pdf"}`, ""))
	got = h.sender.wait(t)
	conv, _ := h.store.convByKey("lark:oc_dm")
	want := fmt.Sprintf("`galaxia connectors file %s file_v3_x --message om_2`", conv.ID) // the file stays fetchable after later messages
	if !strings.Contains(got.message, `[file "spec.pdf" key=file_v3_x`) || !strings.Contains(got.message, want) {
		t.Fatalf("file line missing in %q (want %s)", got.message, want)
	}

	// Replying clears the typing reaction on the latest message.
	if _, err := h.m.Reply(context.Background(), conv.ID, "Got it."); err != nil {
		t.Fatalf("reply: %v", err)
	}
	if n := h.api.liveReactions(); n != 0 {
		t.Fatalf("typing reactions left after the reply: %d live", n)
	}
}

func TestLarkReplyWithImagesAndFilesUsesACard(t *testing.T) {
	h, _, _, _ := bindingHarness(t, protocol.LarkConnectorConfig{AppID: "cli", AppSecret: "s", AllowedUsers: []string{"ou_me"}})
	stream := h.start(t)
	stream.push(t, larkEvent("e1", "om_1", "oc_dm", "p2p", "ou_me", "text", `{"text":"chart please"}`, ""))
	h.sender.wait(t)
	conv, _ := h.store.convByKey("lark:oc_dm")
	png := append([]byte("\x89PNG\r\n\x1a\n"), make([]byte, 32)...)
	res, err := h.m.ReplyWith(context.Background(), conv.ID, ReplyInput{
		Text:  "Here is the **chart**.",
		Files: []ReplyFile{{Name: "chart.png", Data: png}, {Name: "data.csv", Data: []byte("a,b\n1,2\n")}},
	})
	if err != nil {
		t.Fatalf("reply: %v", err)
	}
	if len(res.ExternalIDs) != 2 {
		t.Fatalf("expected a card and a file message, got %v", res.ExternalIDs)
	}
	h.api.mu.Lock()
	replies := append([]larkReply(nil), h.api.replies...)
	uploads := append([]string(nil), h.api.uploads...)
	h.api.mu.Unlock()
	if strings.Join(uploads, ",") != "image,file:data.csv" {
		t.Fatalf("uploads %v", uploads)
	}
	card, file := replies[len(replies)-2], replies[len(replies)-1]
	if card.msgType != "interactive" || !strings.Contains(card.content, `"img_key":"img_up_1"`) || !strings.Contains(card.content, `"schema":"2.0"`) {
		t.Fatalf("card %+v", card)
	}
	if file.msgType != "file" || !strings.Contains(file.content, "file_up_2") {
		t.Fatalf("file %+v", file)
	}
	// Image-only replies go out as an image message.
	if p := LarkReplyPayloads("", "img_k"); len(p) != 1 || p[0].MsgType != "image" {
		t.Fatalf("image-only payloads %+v", p)
	}
}

func TestParseLarkCommand(t *testing.T) {
	cases := []struct{ in, name, args string }{
		{"/issue Fix login", "issue", "Fix login"},
		{"  /ISSUE  Fix login \nmore\ndetail ", "issue", "Fix login\nmore\ndetail"},
		{"/issue\nonly body", "issue", "\nonly body"},
		{"/help", "help", ""},
	}
	for _, c := range cases {
		name, args, ok := ParseLarkCommand(c.in)
		if !ok || name != c.name || args != c.args {
			t.Fatalf("%q → %q %q %v", c.in, name, args, ok)
		}
	}
	if _, _, ok := ParseLarkCommand("hello /issue"); ok {
		t.Fatal("non-command parsed as a command")
	}
}
