package connectors

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/turn"
)

type fakeAttachmentSaver struct {
	mu     sync.Mutex
	saved  map[string]protocol.UploadedAttachment
	data   map[string][]byte
	bound  map[string]string // blobID -> threadID
	nextID int
}

func newFakeAttachmentSaver() *fakeAttachmentSaver {
	return &fakeAttachmentSaver{
		saved: map[string]protocol.UploadedAttachment{},
		data:  map[string][]byte{},
		bound: map[string]string{},
	}
}

func (s *fakeAttachmentSaver) SaveAttachment(_ context.Context, workspaceID, userID, filename, mimeType string, data []byte) (protocol.UploadedAttachment, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.nextID++
	id := fmt.Sprintf("att-%d", s.nextID)
	rec := protocol.UploadedAttachment{
		ID:          id,
		WorkspaceID: workspaceID,
		UserID:      userID,
		BlobKey:     "attachments/" + workspaceID + "/" + id,
		Filename:    filename,
		MimeType:    mimeType,
		SizeBytes:   int64(len(data)),
	}
	s.saved[id] = rec
	s.data[id] = append([]byte(nil), data...)
	return rec, nil
}

func (s *fakeAttachmentSaver) BindAttachmentToThread(_ context.Context, blobID, threadID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.bound[blobID] = threadID
	return nil
}

type sourceCaptureSender struct {
	mu      sync.Mutex
	inputs  []capturedSend
	ch      chan capturedSend
	turnSeq int
}

type capturedSend struct {
	threadID string
	input    turn.StartTurnInput
}

func newSourceCaptureSender() *sourceCaptureSender {
	return &sourceCaptureSender{ch: make(chan capturedSend, 16)}
}

func (s *sourceCaptureSender) SendOrSteer(_ context.Context, threadID string, in turn.StartTurnInput) (turn.SendResult, error) {
	s.mu.Lock()
	s.turnSeq++
	tid := fmt.Sprintf("turn-%d", s.turnSeq)
	item := capturedSend{threadID: threadID, input: in}
	s.inputs = append(s.inputs, item)
	s.mu.Unlock()
	s.ch <- item
	return turn.SendResult{Turn: &protocol.TurnRecord{ID: tid, ThreadID: threadID, Source: in.Source}}, nil
}

func (s *sourceCaptureSender) count() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.inputs)
}

func (s *sourceCaptureSender) wait(t *testing.T) capturedSend {
	t.Helper()
	select {
	case got := <-s.ch:
		return got
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for captured send")
		return capturedSend{}
	}
}

func TestBoundLarkGroupRoutesDirectlyToMainThreadWithMediaAndOrigin(t *testing.T) {
	sender := newSourceCaptureSender()
	saver := newFakeAttachmentSaver()
	var is *integrationStore
	ids := newMemIdentities()
	ids.links["conn-lark|ou_ada"] = "user-ada"
	ids.members["ws-1|user-ada"] = true

	api := &fakeProfilerLark{
		fakeLarkAPI: &fakeLarkAPI{
			bot:       LarkBot{OpenID: "ou_bot", Name: "Workstream Bot"},
			resources: map[string]LarkResource{},
		},
		users: map[string]LarkProfile{"ou_ada": {Name: "Ada Lovelace", AvatarURL: "https://lark.example/ada.png"}},
		chats: map[string]LarkProfile{"oc_bound": {Name: "Payments Workstream"}},
	}
	png := append([]byte("\x89PNG\r\n\x1a\n"), make([]byte, 32)...)
	api.resources["img_shot"] = LarkResource{Data: png, FileName: "shot.png", MimeType: "image/png"}
	api.resources["file_spec"] = LarkResource{Data: []byte("%PDF-1.7 spec"), FileName: "spec.pdf", MimeType: "application/pdf"}

	h, c := newLarkHarnessWith(t, protocol.LarkConnectorConfig{
		AppID:          "cli_ws",
		AppSecret:      "sec_ws",
		Domain:         "lark",
		BoundGroupID:   "oc_bound",
		BoundGroupName: "Payments Workstream",
	}, func(d *Deps) {
		ts := &threadStore{memStore: d.Store.(*memStore), threads: map[string]protocol.Thread{}}
		is = &integrationStore{threadStore: ts}
		d.Store = is
		d.Sender = sender
		d.Identities = ids
		d.Attachments = saver
		d.PublicURL = "https://ton.example"
		d.NewLarkAPI = func(protocol.LarkConnectorConfig) LarkAPI { return api }
	})
	h.api = api.fakeLarkAPI
	is.setThread(protocol.Thread{ID: c.BotID, IsCaptain: true, Title: "Payments", WorkspaceID: "ws-1"})

	stream := h.start(t)

	// 1. DM is refused (does not wake workstream or send bind link).
	stream.push(t, larkEvent("ev-dm", "om_dm", "oc_dm", "p2p", "ou_stranger", "text", `{"text":"hello"}`, ""))
	waitFor(t, "DM refusal", func() bool { return api.replyCount() == 1 })
	if !strings.Contains(replyText(t, api.lastReply(t)), "bound to a single group") {
		t.Fatalf("unexpected DM reply: %q", replyText(t, api.lastReply(t)))
	}
	if ids.tokenCount() != 0 {
		t.Fatal("DM to bound-group bot must not issue a bind link")
	}

	// 2. @-mention in another group is refused.
	stream.push(t, larkEvent("ev-other", "om_other", "oc_other", "group", "ou_ada", "text", `{"text":"@_user_1 hi"}`, botMentionJSON))
	waitFor(t, "other group refusal", func() bool { return api.replyCount() == 2 })
	if !strings.Contains(replyText(t, api.lastReply(t)), "bound to a different group") {
		t.Fatalf("unexpected other-group reply: %q", replyText(t, api.lastReply(t)))
	}

	// 3. Unmentioned message in bound group is ignored silently.
	stream.push(t, larkEvent("ev-nomention", "om_nomention", "oc_bound", "group", "ou_ada", "text", `{"text":"chatter"}`, ""))
	time.Sleep(40 * time.Millisecond)
	if sender.count() != 0 || api.replyCount() != 2 {
		t.Fatalf("unmentioned bound-group message should be ignored (sends=%d replies=%d)", sender.count(), api.replyCount())
	}

	// 4. @-mentioned message with image in bound group routes directly to c.BotID (no integration thread).
	post := `{"title":"","content":[[{"tag":"at","user_id":"@_user_1"},{"tag":"text","text":" check this"},{"tag":"img","image_key":"img_shot"}]]}`
	stream.push(t, larkEvent("ev-img", "om_img", "oc_bound", "group", "ou_ada", "post", post, botMentionJSON))
	got := sender.wait(t)
	if got.threadID != c.BotID {
		t.Fatalf("bound group must route directly to workstream thread %q, got %q", c.BotID, got.threadID)
	}
	if got.input.UserID != "user-ada" {
		t.Fatalf("sender userID = %q, want user-ada", got.input.UserID)
	}
	if want := (protocol.Cause{By: "user-ada", Via: protocol.SignInChat, Directly: true}); got.input.Cause() != want { // TON-528
		t.Fatalf("cause = %+v, want %+v", got.input.Cause(), want)
	}
	if got.input.Source == nil || got.input.Source.Kind != protocol.MessageSourceConnector || got.input.Source.Via != "lark" ||
		got.input.Source.Author != "Ada Lovelace" || got.input.Source.Title != "Payments Workstream" || got.input.Source.ConversationID == "" {
		t.Fatalf("unexpected MessageSource: %+v", got.input.Source)
	}
	if len(got.input.Attachments) != 1 || got.input.Attachments[0].Kind != "image" || got.input.Attachments[0].BlobID != "att-1" ||
		got.input.Attachments[0].DataURL != "/api/attachments/att-1" {
		t.Fatalf("unexpected image attachment: %+v", got.input.Attachments)
	}
	if saver.bound["att-1"] != c.BotID {
		t.Fatalf("image blob not bound to workstream thread %q (got %q)", c.BotID, saver.bound["att-1"])
	}

	// 5. @-mentioned file message is downloaded into blobstore and attached as a real file attachment.
	// Send via a post/file event: simulate a file message with bot mention.
	stream.push(t, larkEvent("ev-file", "om_file", "oc_bound", "group", "ou_ada", "file", `{"file_key":"file_spec","file_name":"spec.pdf"}`, botMentionJSON))
	gotFile := sender.wait(t)
	if gotFile.threadID != c.BotID {
		t.Fatalf("file message routed to %q, want %q", gotFile.threadID, c.BotID)
	}
	if len(gotFile.input.Attachments) != 1 || gotFile.input.Attachments[0].Kind != "file" ||
		gotFile.input.Attachments[0].BlobID != "att-2" || gotFile.input.Attachments[0].Name != "spec.pdf" {
		t.Fatalf("unexpected file attachment: %+v", gotFile.input.Attachments)
	}
	if saver.bound["att-2"] != c.BotID || string(saver.data["att-2"]) != "%PDF-1.7 spec" {
		t.Fatalf("file blob not saved/bound properly: bound=%q data=%q", saver.bound["att-2"], string(saver.data["att-2"]))
	}
}

func TestBoundLarkGroupAutoMirrorsRepliesWithoutDoublePosting(t *testing.T) {
	sender := newSourceCaptureSender()
	var is *integrationStore
	ids := newMemIdentities()
	ids.links["conn-lark|ou_ada"] = "user-ada"
	ids.members["ws-1|user-ada"] = true

	h, c := newLarkHarnessWith(t, protocol.LarkConnectorConfig{
		AppID:          "cli_ws",
		AppSecret:      "sec_ws",
		Domain:         "lark",
		BoundGroupID:   "oc_bound",
		BoundGroupName: "Payments Workstream",
	}, func(d *Deps) {
		ts := &threadStore{memStore: d.Store.(*memStore), threads: map[string]protocol.Thread{}}
		is = &integrationStore{threadStore: ts}
		d.Store = is
		d.Sender = sender
		d.Identities = ids
		d.PublicURL = "https://ton.example"
	})
	wsThread := protocol.Thread{ID: c.BotID, IsCaptain: true, Title: "Payments", WorkspaceID: "ws-1"}
	is.setThread(wsThread)

	stream := h.start(t)

	// Case 1: Captain finishes without calling `ton connectors reply` -> final text mirrors back to Lark.
	stream.push(t, larkEvent("ev-1", "om_1", "oc_bound", "group", "ou_ada", "text", `{"text":"@_user_1 status?"}`, botMentionJSON))
	got1 := sender.wait(t)
	if h.api.liveReactions() != 1 {
		t.Fatalf("expected typing reaction, got %d", h.api.liveReactions())
	}
	h.m.turnEnded(wsThread, protocol.TurnRecord{
		ID: "turn-1", ThreadID: wsThread.ID, Source: got1.input.Source, StartedAt: time.Now().UTC().Format(time.RFC3339Nano),
	}, protocol.TurnStatusCompleted, "All payments checks are green.")

	if h.api.replyCount() != 1 || !strings.Contains(h.api.lastReply(t).content, "All payments checks are green.") {
		t.Fatalf("expected auto-mirrored reply, got count=%d content=%q", h.api.replyCount(), h.api.lastReply(t).content)
	}
	if h.api.liveReactions() != 0 {
		t.Fatalf("typing reaction should be cleared after auto-mirror, got %d", h.api.liveReactions())
	}

	// Case 2: Captain explicitly calls ReplyWith (e.g. with a file) -> the end of the turn does NOT double-post.
	stream.push(t, larkEvent("ev-2", "om_2", "oc_bound", "group", "ou_ada", "text", `{"text":"@_user_1 send report"}`, botMentionJSON))
	got2 := sender.wait(t)
	convID := got2.input.Source.ConversationID
	if _, err := h.m.ReplyWith(context.Background(), convID, ReplyInput{
		Text:             "Attached the CSV.",
		Files:            []ReplyFile{{Name: "report.csv", Data: []byte("a,b\n1,2\n")}},
		TurnID:           "turn-2",
		ReplyToMessageID: got2.input.Source.ExternalMessageID,
	}); err != nil {
		t.Fatalf("explicit ReplyWith: %v", err)
	}
	countAfterExplicit := h.api.replyCount()
	h.m.turnEnded(wsThread, protocol.TurnRecord{
		ID: "turn-2", ThreadID: wsThread.ID, Source: got2.input.Source, StartedAt: time.Now().UTC().Format(time.RFC3339Nano),
	}, protocol.TurnStatusCompleted, "I sent report.csv to the Lark group.")
	if h.api.replyCount() != countAfterExplicit {
		t.Fatalf("the end of the turn double-posted after explicit ReplyWith (%d -> %d)", countAfterExplicit, h.api.replyCount())
	}

	// Case 3: In-app workstream turn (Source == nil) never posts to Lark.
	h.m.turnEnded(wsThread, protocol.TurnRecord{
		ID: "turn-inapp", ThreadID: wsThread.ID, Source: nil,
	}, protocol.TurnStatusCompleted, "Internal note for app users.")
	if h.api.replyCount() != countAfterExplicit {
		t.Fatalf("in-app turn posted to Lark (%d -> %d)", countAfterExplicit, h.api.replyCount())
	}

	// Case 4: Launch failure on bound-group workstream thread sends generic error notice & clears typing.
	stream.push(t, larkEvent("ev-3", "om_3", "oc_bound", "group", "ou_ada", "text", `{"text":"@_user_1 run job"}`, botMentionJSON))
	got3 := sender.wait(t)
	beforeFail := h.api.replyCount()
	h.m.turnNotStarted(wsThread, protocol.TurnRecord{
		ID: "turn-3", ThreadID: wsThread.ID, Source: got3.input.Source,
	}, "sandbox_start_failed", errors.New("internal sandbox error"))
	waitFor(t, "workstream launch failure notice", func() bool { return h.api.replyCount() == beforeFail+1 })
	if txt := replyText(t, h.api.lastReply(t)); txt != chatTurnFailedText || strings.Contains(txt, "sandbox") {
		t.Fatalf("unexpected launch failure chat text: %q", txt)
	}
	if h.api.liveReactions() != 0 {
		t.Fatalf("typing reaction not cleared on launch failure (%d)", h.api.liveReactions())
	}
}

func TestBoundLarkGroupQueuedConcurrentSendersReplyToExactMessages(t *testing.T) {
	sender := newSourceCaptureSender()
	var is *integrationStore
	ids := newMemIdentities()
	ids.links["conn-lark|ou_ada"] = "user-ada"
	ids.links["conn-lark|ou_bob"] = "user-bob"
	ids.members["ws-1|user-ada"] = true
	ids.members["ws-1|user-bob"] = true

	h, c := newLarkHarnessWith(t, protocol.LarkConnectorConfig{
		AppID:          "cli_ws",
		AppSecret:      "sec_ws",
		Domain:         "lark",
		BoundGroupID:   "oc_bound",
		BoundGroupName: "Payments Workstream",
	}, func(d *Deps) {
		ts := &threadStore{memStore: d.Store.(*memStore), threads: map[string]protocol.Thread{}}
		is = &integrationStore{threadStore: ts}
		d.Store = is
		d.Sender = sender
		d.Identities = ids
		d.PublicURL = "https://ton.example"
	})
	wsThread := protocol.Thread{ID: c.BotID, IsCaptain: true, Title: "Payments", WorkspaceID: "ws-1"}
	is.setThread(wsThread)

	stream := h.start(t)

	// Alice and Bob both @mention the bot before Alice's turn finishes (Bob is queued).
	stream.push(t, larkEvent("ev-a", "om_alice", "oc_bound", "group", "ou_ada", "text", `{"text":"@_user_1 check staging"}`, botMentionJSON))
	gotA := sender.wait(t)
	stream.push(t, larkEvent("ev-b", "om_bob", "oc_bound", "group", "ou_bob", "text", `{"text":"@_user_1 check prod"}`, botMentionJSON))
	gotB := sender.wait(t)

	if gotA.input.Source.ExternalMessageID != "om_alice" || gotB.input.Source.ExternalMessageID != "om_bob" {
		t.Fatalf("expected ExternalMessageIDs om_alice/om_bob, got %+v / %+v", gotA.input.Source, gotB.input.Source)
	}
	if h.api.liveReactions() != 2 {
		t.Fatalf("expected 2 live typing reactions (Alice + Bob), got %d", h.api.liveReactions())
	}

	// Alice's turn completes first -> must reply to om_alice and leave Bob's typing reaction alive.
	h.m.turnEnded(wsThread, protocol.TurnRecord{
		ID: "turn-a", ThreadID: wsThread.ID, Source: gotA.input.Source,
	}, protocol.TurnStatusCompleted, "Staging is healthy.")

	if h.api.replyCount() != 1 {
		t.Fatalf("expected 1 reply after Alice's turn, got %d", h.api.replyCount())
	}
	rA := h.api.lastReply(t)
	if rA.messageID != "om_alice" || !strings.Contains(rA.content, "Staging is healthy.") {
		t.Fatalf("Alice reply targeted wrong message: %+v", rA)
	}
	if h.api.liveReactions() != 1 {
		t.Fatalf("expected Bob's typing reaction to remain live (1), got %d", h.api.liveReactions())
	}

	// Bob's queued turn completes next -> must reply to om_bob and clear Bob's typing reaction.
	h.m.turnEnded(wsThread, protocol.TurnRecord{
		ID: "turn-b", ThreadID: wsThread.ID, Source: gotB.input.Source,
	}, protocol.TurnStatusCompleted, "Prod is healthy too.")

	if h.api.replyCount() != 2 {
		t.Fatalf("expected 2 replies after Bob's turn, got %d", h.api.replyCount())
	}
	rB := h.api.lastReply(t)
	if rB.messageID != "om_bob" || !strings.Contains(rB.content, "Prod is healthy too.") {
		t.Fatalf("Bob reply targeted wrong message: %+v", rB)
	}
	if h.api.liveReactions() != 0 {
		t.Fatalf("expected 0 live typing reactions after both finished, got %d", h.api.liveReactions())
	}
}

func TestBoundLarkGroupSteerOwnerReplyRebindAndIssueCommand(t *testing.T) {
	sender := newSourceCaptureSender()
	var is *integrationStore
	ids := newMemIdentities()
	ids.links["conn-lark|ou_ada"] = "user-ada"
	ids.members["ws-1|user-ada"] = true
	issues := &fakeIssues{}

	h, c := newLarkHarnessWith(t, protocol.LarkConnectorConfig{
		AppID:          "cli_ws",
		AppSecret:      "sec_ws",
		Domain:         "lark",
		BoundGroupID:   "oc_bound",
		BoundGroupName: "Payments Workstream",
	}, func(d *Deps) {
		ts := &threadStore{memStore: d.Store.(*memStore), threads: map[string]protocol.Thread{}}
		is = &integrationStore{threadStore: ts}
		d.Store = is
		d.Sender = sender
		d.Identities = ids
		d.Issues = issues
		d.PublicURL = "https://ton.example"
	})
	wsThread := protocol.Thread{ID: c.BotID, IsCaptain: true, Title: "Payments", WorkspaceID: "ws-1"}
	is.setThread(wsThread)

	stream := h.start(t)

	// Finding #4: /issue before any chat message keeps conv.ThreadID == c.BotID (no integration thread).
	stream.push(t, larkEvent("ev-iss", "om_iss", "oc_bound", "group", "ou_ada", "text", `{"text":"@_user_1 /issue Fix settlement"}`, botMentionJSON))
	waitFor(t, "issue created", func() bool {
		issues.mu.Lock()
		defer issues.mu.Unlock()
		return len(issues.calls) == 1
	})
	conv, ok := h.store.convByKey("lark:oc_bound")
	if !ok || conv.ThreadID != c.BotID {
		t.Fatalf("/issue conversation should stay bound to workstream thread %q, got %+v", c.BotID, conv)
	}
	h.m.MigrateLegacyConversations(context.Background(), c)
	if fresh, _ := h.store.convByKey("lark:oc_bound"); fresh.ThreadID != c.BotID {
		t.Fatalf("MigrateLegacyConversations detached bound group conversation: %+v", fresh)
	}

	// Finding #5: FromOwner manual message during a turn must NOT suppress the answer at its end.
	stream.push(t, larkEvent("ev-1", "om_1", "oc_bound", "group", "ou_ada", "text", `{"text":"@_user_1 check balance"}`, botMentionJSON))
	got1 := sender.wait(t)
	if _, err := h.m.ReplyWith(context.Background(), got1.input.Source.ConversationID, ReplyInput{
		Text: "Looking into it", FromOwner: true, SenderName: "Owner",
	}); err != nil {
		t.Fatalf("owner reply: %v", err)
	}
	beforeMirror := h.api.replyCount()
	h.m.turnEnded(wsThread, protocol.TurnRecord{
		ID: "turn-1", ThreadID: wsThread.ID, Source: got1.input.Source,
	}, protocol.TurnStatusCompleted, "Balance is reconciled.")
	if h.api.replyCount() != beforeMirror+1 || !strings.Contains(h.api.lastReply(t).content, "Balance is reconciled.") {
		t.Fatalf("FromOwner reply suppressed bot mirror: count=%d last=%+v", h.api.replyCount(), h.api.lastReply(t))
	}

	// Finding #2: web-started turn (Source == nil) steered from Lark mirrors reply and clears typing.
	stream.push(t, larkEvent("ev-steer", "om_steer", "oc_bound", "group", "ou_ada", "text", `{"text":"@_user_1 also check Europe"}`, botMentionJSON))
	gotSteer := sender.wait(t)
	beforeSteer := h.api.replyCount()
	h.m.turnEnded(wsThread, protocol.TurnRecord{
		ID: "turn-web", ThreadID: wsThread.ID, Source: nil,
	}, protocol.TurnStatusCompleted, "Europe looks clean.", gotSteer.input.Source)
	if h.api.replyCount() != beforeSteer+1 || h.api.lastReply(t).messageID != "om_steer" {
		t.Fatalf("steered Lark message was not mirrored: %+v", h.api.lastReply(t))
	}
	if h.api.liveReactions() != 0 {
		t.Fatalf("steered typing reaction stuck: %d", h.api.liveReactions())
	}

	// Finding #6: rebinding to oc_new mid-turn prevents reply or launch failure leaking to oc_bound.
	stream.push(t, larkEvent("ev-old", "om_old", "oc_bound", "group", "ou_ada", "text", `{"text":"@_user_1 run migration"}`, botMentionJSON))
	gotOld := sender.wait(t)
	rebound := c
	larkCfg := *c.Lark
	larkCfg.BoundGroupID = "oc_new"
	larkCfg.BoundGroupName = "New Group"
	rebound.Lark = &larkCfg
	h.store.mu.Lock()
	h.store.connectors[c.ID] = rebound
	h.store.mu.Unlock()

	beforeRebind := h.api.replyCount()
	h.m.turnEnded(wsThread, protocol.TurnRecord{
		ID: "turn-old", ThreadID: wsThread.ID, Source: gotOld.input.Source,
	}, protocol.TurnStatusCompleted, "Secret output for old group")
	h.m.turnNotStarted(wsThread, protocol.TurnRecord{
		ID: "turn-old", ThreadID: wsThread.ID, Source: gotOld.input.Source,
	}, "err", errors.New("boom"))
	if h.api.replyCount() != beforeRebind {
		t.Fatalf("rebound connector leaked %d reply(ies) into previously bound group", h.api.replyCount()-beforeRebind)
	}
	if h.api.liveReactions() != 0 {
		t.Fatalf("expected old typing reaction cleared on rebind skip, got %d", h.api.liveReactions())
	}
}

func TestDeliverLinkedChatEnforcesGroupChatsSwitch(t *testing.T) {
	h, c, _ := accessHarness(t, &protocol.LarkAccessPolicy{Mode: protocol.LarkAccessMembers, GroupChats: boolPtr(false)})
	h.start(t)
	held := ChatMessage{
		Provider: protocol.ConnectorKindLark, MessageID: "om_g_held", ChatID: "oc_team",
		ChatKind: ChatKindGroup, ChatType: "group", SenderID: "ou_ada", Text: "hi", MentionsBot: true,
	}
	if err := h.m.DeliverLinkedChat(context.Background(), c.ID, held, "user-ada"); err != nil {
		t.Fatalf("DeliverLinkedChat: %v", err)
	}
	if h.sender.count() != 0 {
		t.Fatal("held group message bypassed disabled GroupChats switch")
	}
	if !strings.Contains(replyText(t, h.api.lastReply(t)), "direct messages") {
		t.Fatalf("expected DM-only notice, got %q", replyText(t, h.api.lastReply(t)))
	}
}
